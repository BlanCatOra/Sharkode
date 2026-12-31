import AppKit

// Optional interactive test. No production window or credentials. Only the
// rendered bitmap crosses the boundary. The evaluator is not given hit regions.
@MainActor final class VisualTrial: DesktopSurface {
  let name = "Canvas " + UUID().uuidString.prefix(6)
  private var page = 0
  private var selected = ""
  private var options = [String]()
  private var boxes = [CGRect]()
  private var target = ["Amber", "Cobalt", "Lime", "Plum", "Coral", "Onyx"].randomElement()!
  private let code = String(Int.random(in: 1000...9999))
  private var last: Data?
  private var hint = ""
  func read() async throws -> PilotFrame {
    if let last { return PilotFrame(items: [], image: last) }
    let size = NSSize(width: 800, height: 440)
    let image = NSImage(size: size)
    image.lockFocus()
    NSColor.white.setFill()
    NSRect(origin: .zero, size: size).fill()
    func write(_ text: String, _ x: CGFloat, _ y: CGFloat, _ pt: CGFloat) {
      (text as NSString).draw(
        at: CGPoint(x: x, y: y),
        withAttributes: [
          .font: NSFont.systemFont(ofSize: pt, weight: .medium), .foregroundColor: NSColor.black,
        ])
    }
    write(name, 34, 375, 26)
    var headline = ""
    switch page {
    case 0:
      headline = "Workspace"
      options = ["Overview", "Assets", "Appearance", "Logs"]
    case 1:
      headline = "Appearance"
      options = ["Spacing", "Palette", "Typography", "Grid"]
    case 2:
      headline = "Palette"
      options = ["Amber", "Cobalt", "Lime", "Plum", "Coral", "Onyx"]
    case 3:
      headline = "Preview: " + selected
      options = ["Back", "Apply", "Reset"]
    default:
      headline = "Active: " + selected
      options = []
    }
    write(headline, 34, 314, 28)
    write(hint, 34, 282, 17)
    boxes.removeAll()
    options.shuffle()
    for (i, label) in options.enumerated() {
      let box = CGRect(x: 34 + (i % 3) * 245, y: 168 - (i / 3) * 106, width: 220, height: 78)
      NSColor(calibratedRed: 0.79, green: 0.9, blue: 0.98, alpha: 1).setFill()
      NSBezierPath(roundedRect: box, xRadius: 12, yRadius: 12).fill()
      write(label, box.minX + 15, box.minY + 23, 23)
      boxes.append(box)
    }
    if page == 4 { write("Receipt " + code, 34, 175, 42) }
    image.unlockFocus()
    let data = NSBitmapImageRep(data: image.tiffRepresentation!)!.representation(
      using: .png, properties: [:])!
    last = data
    return PilotFrame(items: [], image: data)
  }
  func perform(_ step: DesktopStep, in frame: PilotFrame) async throws {
    guard case .point(let x, let y) = step, frame.image == last else {
      throw LabError("expected visual target")
    }
    let p = CGPoint(x: Double(x) * 0.8, y: Double(1000 - y) * 0.44)
    guard let i = boxes.firstIndex(where: { $0.contains(p) }) else {
      throw Reobserve(reason: "未命中")
    }
    hint = ""
    last = nil
    switch (page, options[i]) {
    case (0, "Appearance"), (1, "Palette"): page += 1
    case (2, let label):
      selected = label
      page = 3
    case (3, "Apply"): page = 4
    case (3, "Back"): page = 2
    default: hint = "No change. Choose another option."
    }
  }
  func run(_ base: String) async throws {
    let svc = try Service(address: base, model: "visual-trial", key: "", wire: .chat, stream: false)
    let result = try await DesktopLoop.run(
      goal: "将配色改为 " + target + " 并应用，最后用画面上的完整回执文字确认。", surface: self, service: svc,
      progress: { _ in })
    guard page == 4, selected == target, result.contains(code) else {
      throw LabError("visual trial incomplete")
    }
    print("PASS: randomized pixel-only navigation", result)
  }
}
