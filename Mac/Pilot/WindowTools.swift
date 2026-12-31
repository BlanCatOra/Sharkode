import AppKit

// Window geometry is expressed in thousandths of the current display's usable
// rectangle. The model supplies a rectangle, not a product or command name.
struct WindowLayout: Equatable {
  let x: Int, y: Int, w: Int, h: Int
  init?(_ value: String) {
    let parts = value.split(separator: ",", omittingEmptySubsequences: false)
    let n = parts.compactMap { Int($0.trimmingCharacters(in: .whitespaces)) }
    guard n.count == 4, parts.count == 4, n.allSatisfy({ (0...1000).contains($0) }), n[2] >= 100,
      n[3] >= 100, n[0] + n[2] <= 1000, n[1] + n[3] <= 1000
    else { return nil }
    (x, y, w, h) = (n[0], n[1], n[2], n[3])
  }
  func frame(visible: CGRect) -> CGRect {
    CGRect(
      x: visible.minX + visible.width * CGFloat(x) / 1000,
      y: visible.minY + visible.height * CGFloat(y) / 1000,
      width: visible.width * CGFloat(w) / 1000, height: visible.height * CGFloat(h) / 1000
    ).integral.intersection(visible)
  }
  func matches(_ actual: CGRect, in visible: CGRect) -> Bool {
    let target = frame(visible: visible)
    return abs(target.minX - actual.minX) <= 2 && abs(target.minY - actual.minY) <= 2
      && abs(target.width - actual.width) <= 2 && abs(target.height - actual.height) <= 2
  }
  static func describe(_ r: CGRect, in screen: CGRect) -> String {
    let fields = [
      (r.minX - screen.minX) / screen.width, (r.minY - screen.minY) / screen.height,
      r.width / screen.width, r.height / screen.height,
    ]
    return fields.map { String(Int(($0 * 1000).rounded())) }.joined(separator: ",")
  }
}

extension WindowDriver {
  var visibleDisplay: CGRect {
    let boxes = NSScreen.screens.map { screen -> CGRect in
      let f = screen.visibleFrame
      return CGRect(
        x: f.minX, y: CGDisplayBounds(CGMainDisplayID()).maxY - f.maxY, width: f.width,
        height: f.height)
    }
    func area(_ frame: CGRect) -> CGFloat {
      let r = frame.intersection(ref.box)
      return r.width * r.height
    }
    return boxes.max(by: { area($0) < area($1) }) ?? ref.box
  }
  func arrange(_ layout: WindowLayout) async throws -> WindowRef {
    guard valid() else { throw LabError("窗口焦点已变化。") }
    let screen = visibleDisplay
    let target = layout.frame(visible: screen)
    guard target.width >= 220, target.height >= 120 else { throw LabError("窗口尺寸过小。") }
    if Self.attr(window, "AXFullScreen") as? Bool == true {
      guard
        AXUIElementSetAttributeValue(window, "AXFullScreen" as CFString, kCFBooleanFalse)
          == .success
      else { throw LabError("无法退出全屏。") }
      try await Task.sleep(for: .milliseconds(720))
    }
    func check() throws {
      try Task.checkCancellation()
      guard app.isActive, !app.isTerminated,
        Self.element(root, kAXFocusedWindowAttribute).map({ CFEqual($0, window) }) == true,
        Self.attr(window, "AXFullScreen") as? Bool != true
      else { throw LabError("窗口焦点或全屏状态已变化。") }
    }
    try check()
    var size = target.size
    guard let v = AXValueCreate(.cgSize, &size),
      AXUIElementSetAttributeValue(window, kAXSizeAttribute as CFString, v) == .success
    else { throw LabError("该窗口不允许修改大小。") }
    try await Task.sleep(for: .milliseconds(120))
    try check()
    let resized = try PilotAX.frame(window, limit: 32768)
    var point = CGPoint(
      x: max(screen.minX, min(target.minX, screen.maxX - resized.width)),
      y: max(screen.minY, min(target.minY, screen.maxY - resized.height)))
    guard let pos = AXValueCreate(.cgPoint, &point),
      AXUIElementSetAttributeValue(window, kAXPositionAttribute as CFString, pos) == .success
    else { throw LabError("该窗口没有接受移动操作。") }
    for _ in 0..<12 {
      try await Task.sleep(for: .milliseconds(65))
      try check()
      let actual = try PilotAX.frame(window, limit: 32768)
      if let found = WindowRef.list().first(where: {
        $0.pid == ref.pid && $0.id == ref.id && $0.box == actual
      }) {
        return found
      }
    }
    throw LabError("未能确认调整后的窗口位置。")
  }

  func navigationKey(_ name: String) throws {
    let keys: [String: CGKeyCode] = [
      "tab": 48, "escape": 53, "left": 123, "right": 124, "down": 125, "up": 126, "return": 36,
      "space": 49, "pageup": 116, "pagedown": 121,
    ]
    guard let code = keys[name], valid(),
      let down = CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: true),
      let up = CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: false)
    else { throw LabError("无法发送按键。") }
    for e in [down, up] {
      e.flags = []
      e.postToPid(ref.pid)
    }
  }
}
