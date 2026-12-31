import AppKit

// A disposable, unrecognized application with its own real WindowServer ID.
// No commands, network, input events or user documents. Exits on its own.
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let win = NSWindow(
  contentRect: NSRect(x: 60, y: 75, width: 320, height: 130), styleMask: [.titled, .closable],
  backing: .buffered, defer: false)
win.title = "Pilot · 窗口路由测试"
win.makeKeyAndOrderFront(nil)
app.activate()
DispatchQueue.main.asyncAfter(deadline: .now() + 3) { app.terminate(nil) }
app.run()
