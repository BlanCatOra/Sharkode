import AppKit

// A single non-activating, click-through panel, independent of the real pointer.
@MainActor final class VirtualCursor {
  private let panel = NSPanel(
    contentRect: NSRect(x: 0, y: 0, width: 120, height: 100),
    styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
  private let activity = CAShapeLayer()
  private let ripple = CAShapeLayer()
  private let glow = CALayer()
  private let tail = CAShapeLayer()
  private var hide: Task<Void, Never>?
  private var last: CGPoint?
  private var sustained = false
  private let tip = CGPoint(x: 36, y: 64)
  private var reduce: Bool { NSWorkspace.shared.accessibilityDisplayShouldReduceMotion }
  var visible: Bool { panel.isVisible }

  init() {
    panel.isOpaque = false
    panel.backgroundColor = .clear
    panel.ignoresMouseEvents = true
    panel.level = .statusBar
    panel.hidesOnDeactivate = false
    panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient, .ignoresCycle]
    panel.hasShadow = false
    let view = NSView(frame: NSRect(x: 0, y: 0, width: 120, height: 100))
    view.wantsLayer = true
    panel.contentView = view
    guard let base = view.layer else { return }
    let violet = NSColor(srgbRed: 0.51, green: 0.32, blue: 1, alpha: 1).cgColor
    let aqua = NSColor(srgbRed: 0.26, green: 0.93, blue: 1, alpha: 1).cgColor
    tail.lineCap = .round
    tail.lineWidth = 3
    tail.strokeColor = aqua
    tail.fillColor = nil
    tail.opacity = 0.52
    base.addSublayer(tail)
    activity.bounds = CGRect(x: 0, y: 0, width: 40, height: 40)
    activity.position = tip
    activity.path = CGPath(ellipseIn: activity.bounds, transform: nil)
    activity.fillColor = nil
    activity.lineWidth = 2.2
    activity.lineCap = .round
    activity.strokeColor = aqua
    activity.strokeEnd = 0.32
    activity.shadowColor = violet
    activity.shadowOpacity = 0.85
    activity.shadowRadius = 3
    activity.shadowOffset = .zero
    activity.isHidden = true
    base.addSublayer(activity)
    ripple.bounds = CGRect(x: 0, y: 0, width: 54, height: 54)
    ripple.position = tip
    ripple.path = CGPath(ellipseIn: ripple.bounds, transform: nil)
    ripple.strokeColor = aqua
    ripple.fillColor = NSColor.systemIndigo.withAlphaComponent(0.15).cgColor
    ripple.lineWidth = 2.5
    ripple.opacity = 0
    base.addSublayer(ripple)
    glow.frame = CGRect(x: 33, y: 43, width: 22, height: 22)
    glow.backgroundColor = violet
    glow.cornerRadius = 11
    glow.shadowColor = violet
    glow.shadowRadius = 10
    glow.shadowOffset = .zero
    glow.shadowOpacity = 1
    glow.opacity = 0.45
    base.addSublayer(glow)
    let arrow = CAShapeLayer()
    let path = CGMutablePath()
    path.move(to: tip)
    for p in [CGPoint(x: 41, y: 38), CGPoint(x: 47, y: 48), CGPoint(x: 59, y: 50)] {
      path.addLine(to: p)
    }
    path.closeSubpath()
    arrow.path = path
    arrow.fillColor = violet
    arrow.strokeColor = NSColor.white.cgColor
    arrow.lineJoin = .round
    arrow.lineWidth = 1.7
    base.addSublayer(arrow)
    let tag = NSTextField(labelWithString: "Pilot")
    tag.font = .systemFont(ofSize: 12, weight: .semibold)
    tag.textColor = .white
    tag.alignment = .center
    tag.wantsLayer = true
    tag.layer?.backgroundColor =
      NSColor(srgbRed: 0.20, green: 0.12, blue: 0.45, alpha: 0.95).cgColor
    tag.layer?.cornerRadius = 9
    tag.layer?.borderWidth = 1
    tag.layer?.borderColor = NSColor.white.withAlphaComponent(0.42).cgColor
    tag.frame = NSRect(x: 53, y: 23, width: 47, height: 19)
    view.addSubview(tag)
  }
  private func place(_ point: CGPoint) {
    panel.setFrameOrigin(CGPoint(x: point.x - tip.x, y: point.y - tip.y))
    last = point
    guard !panel.isVisible else { return }
    panel.orderFrontRegardless()
    if !reduce {
      let breath = CABasicAnimation(keyPath: "opacity")
      breath.fromValue = 0.24
      breath.toValue = 0.68
      breath.duration = 1.1
      breath.autoreverses = true
      breath.repeatCount = .infinity
      glow.add(breath, forKey: "breath")
    }
  }
  // Session lifetime is independent of any one push-to-talk utterance.
  func begin(on screen: NSScreen? = nil) {
    hide?.cancel()
    sustained = true
    var origin = last ?? NSEvent.mouseLocation
    if let frame = screen?.visibleFrame, !frame.contains(origin) {
      origin = CGPoint(x: frame.midX, y: frame.midY)
    }
    if !visible || last != origin { place(origin) }
  }
  var working: Bool { !activity.isHidden }
  func work(_ enabled: Bool) {
    guard enabled != working else { return }
    activity.isHidden = !enabled
    activity.removeAllAnimations()
    guard enabled, !reduce else { return }
    let orbit = CABasicAnimation(keyPath: "transform.rotation.z")
    orbit.fromValue = 0
    orbit.toValue = -2 * Double.pi
    orbit.duration = 1.05
    orbit.repeatCount = .infinity
    activity.add(orbit, forKey: "planning")
  }
  func finish() {
    work(false)
    sustained = false
    hide?.cancel()
    guard visible else { return }
    hide = Task { [weak self] in
      do { try await Task.sleep(for: .milliseconds(1450)) } catch { return }
      guard let self, !self.sustained, !Task.isCancelled else { return }
      self.stop()
    }
  }
  func clicked() {
    guard visible else { return }
    let pulse = CAAnimationGroup()
    let fade = CABasicAnimation(keyPath: "opacity")
    fade.fromValue = 1
    fade.toValue = 0
    let expand = CABasicAnimation(keyPath: "transform.scale")
    expand.fromValue = 0.25
    expand.toValue = 1
    pulse.animations = reduce ? [fade] : [fade, expand]
    pulse.duration = 0.39
    pulse.timingFunction = CAMediaTimingFunction(name: .easeOut)
    ripple.add(pulse, forKey: "press")
  }
  func move(_ point: CGPoint) async throws {
    try Task.checkCancellation()
    hide?.cancel()
    let start = last ?? NSEvent.mouseLocation
    let distance = hypot(start.x - point.x, start.y - point.y)
    // Smoothstep distributes motion across visible frames even on a 30 Hz stream.
    let steps = reduce || distance < 2 ? 1 : min(15, max(7, Int(distance / 84) + 7))
    defer {
      CATransaction.begin()
      CATransaction.setDisableActions(true)
      tail.path = nil
      CATransaction.commit()
    }
    for i in 1...steps {
      try Task.checkCancellation()
      let u = Double(i) / Double(steps)
      let t = u * u * (3 - 2 * u)
      let p = CGPoint(x: start.x + (point.x - start.x) * t, y: start.y + (point.y - start.y) * t)
      if !reduce, let last {
        let path = CGMutablePath()
        let f = min(1, 30 / max(1, hypot(last.x - p.x, last.y - p.y)))
        path.move(to: tip)
        path.addLine(to: CGPoint(x: tip.x + (last.x - p.x) * f, y: tip.y + (last.y - p.y) * f))
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        tail.path = path
        CATransaction.commit()
      }
      place(p)
      if i < steps { try await Task.sleep(for: .milliseconds(10)) }
    }
    if !sustained { finish() }
  }
  func stop() {
    hide?.cancel()
    hide = nil
    last = nil
    sustained = false
    work(false)
    glow.removeAllAnimations()
    ripple.removeAllAnimations()
    panel.orderOut(nil)
  }
}

@MainActor final class PadText: NSTextView {
  private var injecting = false
  override func keyDown(with event: NSEvent) {
    if injecting, let s = event.characters {
      insertText(s, replacementRange: selectedRange())
    } else {
      super.keyDown(with: event)
    }
  }
  func typeCharacter(_ c: Character) throws {
    guard let window,
      let event = NSEvent.keyEvent(
        with: .keyDown, location: .zero, modifierFlags: [],
        timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
        context: nil,
        characters: String(c), charactersIgnoringModifiers: String(c), isARepeat: false, keyCode: 0)
    else { throw LabError("无法生成键盘事件。") }
    injecting = true
    defer { injecting = false }
    keyDown(with: event)
  }
}
@MainActor final class Pad: NSObject {
  let window = NSWindow(
    contentRect: NSRect(x: 0, y: 0, width: 390, height: 358),
    styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
  let text = PadText(frame: NSRect(x: 0, y: 0, width: 354, height: 268))
  let scroll = NSScrollView(frame: NSRect(x: 16, y: 16, width: 358, height: 280))
  let star = DigitButton(title: "加星标", target: nil, action: nil)
  let line = DigitButton(title: "换行", target: nil, action: nil)
  private(set) var count = 0
  override init() {
    super.init()
    window.title = "Pilot · 白板"
    window.isReleasedWhenClosed = false
    window.minSize = NSSize(width: 320, height: 240)
    scroll.autoresizingMask = [.width, .height]
    scroll.hasVerticalScroller = true
    text.isRichText = false
    text.isVerticallyResizable = true
    text.isHorizontallyResizable = false
    text.textContainer?.widthTracksTextView = true
    text.autoresizingMask = [.width]
    text.maxSize = NSSize(width: 1e6, height: 1e6)
    text.font = .systemFont(ofSize: 19)
    text.textContainerInset = NSSize(width: 12, height: 14)
    text.allowsUndo = true
    scroll.documentView = text
    scroll.wantsLayer = true
    scroll.layer?.cornerRadius = 12
    window.contentView?.addSubview(scroll)
    for (i, button) in [star, line].enumerated() {
      button.bezelStyle = .rounded
      button.target = self
      button.action = #selector(tapped(_:))
      button.frame = NSRect(x: 10 + i * 103, y: 306, width: 98, height: 34)
      button.autoresizingMask = [.minYMargin]
      window.contentView?.addSubview(button)
    }
    let hint = NSTextField(labelWithString: "仅保留到退出")
    hint.frame = NSRect(x: 270, y: 314, width: 108, height: 19)
    hint.textColor = .secondaryLabelColor
    hint.autoresizingMask = [.minYMargin, .minXMargin]
    window.contentView?.addSubview(hint)
  }
  @objc func tapped(_ sender: NSButton) {
    count += 1
    append(sender === star ? "★ " : "\n")
  }
  private func append(_ s: String) {
    text.insertText(
      s, replacementRange: NSRange(location: (text.string as NSString).length, length: 0))
    text.scrollToEndOfDocument(nil)
  }
  func show(near panel: NSWindow?) {
    if !window.isVisible {
      if let panel, let area = panel.screen?.visibleFrame,
        area.width > window.frame.width + panel.frame.width + 25
      {
        var r = panel.frame
        r.origin.x = area.midX - (panel.frame.width + window.frame.width + 16) / 2
        panel.setFrame(r, display: true)
        window.setFrameTopLeftPoint(CGPoint(x: r.maxX + 16, y: r.maxY))
      } else {
        window.center()
      }
    }
    window.orderFront(nil)
  }
  func position(_ action: Command) throws -> (NSView, CGPoint) {
    let target: NSView
    switch action {
    case .move(let name), .click(let name):
      if ["星星", "星标", "加星标", "小星星"].contains(name) {
        target = star
      } else if name == "换行" {
        target = line
      } else if ["输入框", "正文", "白板"].contains(name) {
        target = text
      } else {
        throw LabError("白板中可以点击「星标」「换行」或「输入框」。")
      }
    default: target = text
    }
    let area = target === text ? target.visibleRect : target.bounds
    let p = CGPoint(x: area.midX, y: area.midY)
    return (target, window.convertPoint(toScreen: target.convert(p, to: nil)))
  }
  func execute(_ action: Command, cursor: VirtualCursor) async throws -> String {
    let (v, point) = try position(action)
    let before = window.frame
    let original = text.string
    try await cursor.move(point)
    try Task.checkCancellation()
    guard window.isVisible, window.frame == before, text.string == original else {
      throw LabError("白板已变化，已停止。")
    }
    switch action {
    case .move: return "指针已就位"
    case .click(let name):
      cursor.clicked()
      if v === text {
        window.makeFirstResponder(text)
        return "已定位输入框"
      }
      let p = window.convertPoint(fromScreen: point)
      guard let button = v as? DigitButton, button.bounds.contains(button.convert(p, from: nil)),
        let hit = window.contentView?.hitTest(p), hit === button || hit.isDescendant(of: button)
      else { throw LabError("白板按键已移开。") }
      let n = count
      for kind in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
        guard
          let e = NSEvent.mouseEvent(
            with: kind, location: p, modifierFlags: [],
            timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1,
            pressure: kind == .leftMouseDown ? 1 : 0)
        else { throw LabError("无法生成点击。") }
        if kind == .leftMouseDown { button.mouseDown(with: e) } else { button.mouseUp(with: e) }
      }
      guard count == n + 1 else { throw LabError("白板没有收到点击。") }
      return "已点击" + name
    case .type(let value):
      guard Command.allowedTyping(value) else { throw LabError("目前支持 500 个字符以内的单行文字。") }
      var expected = original
      text.setSelectedRange(NSRange(location: (expected as NSString).length, length: 0))
      for ch in value {
        try Task.checkCancellation()
        guard window.isVisible, window.frame == before, text.string == expected,
          text.selectedRange() == NSRange(location: (expected as NSString).length, length: 0)
        else { throw LabError("检测到白板变化，停止输入。") }
        try text.typeCharacter(ch)
        expected.append(ch)
        try await Task.sleep(for: .milliseconds(value.count > 45 ? 8 : 38))
      }
      guard text.string == expected else { throw LabError("输入内容核对失败。") }
      return "已输入并核对 \(value.count) 个字"
    case .scroll(let delta):
      var p = scroll.contentView.bounds.origin
      p.y -= CGFloat(delta)
      scroll.contentView.scroll(to: p)
      scroll.reflectScrolledClipView(scroll.contentView)
      return "白板已滚动"
    default: throw LabError("不支持这条白板指令。")
    }
  }
}
