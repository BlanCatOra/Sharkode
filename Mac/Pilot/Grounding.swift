import AppKit

// An immutable, per-turn vocabulary. Only the numeric reference crosses the
// model boundary on return. Absolute paths and window/document titles stay local.
struct AppScene {
  let apps: [Launch]
  let description: String
  init(entries: [Launch.Entry], windows: [WindowRef], running: [pid_t: String], recent: Launch?) {
    struct Item: Encodable {
      let id: String
      let name: String
      let category: String?
      let state: String?
      let recent: Bool?
    }
    var items = [Item]()
    var targets = [Launch]()
    let runningPaths = Set(running.values)
    let visible = windows.compactMap { running[$0.pid] }
    let active = visible.first
    let priority = entries.filter { $0.app == recent || runningPaths.contains($0.app.path ?? "") }
    let rest = entries.filter { $0.app != recent && !runningPaths.contains($0.app.path ?? "") }
    for entry in (priority + rest).prefix(180) {
      guard let path = entry.app.path else { continue }
      targets.append(entry.app)
      let state =
        active == path
        ? "front"
        : visible.contains(path) ? "visible" : runningPaths.contains(path) ? "running" : nil
      items.append(
        Item(
          id: "#\(targets.count)", name: entry.app.rawValue,
          category: entry.category.isEmpty ? nil : entry.category, state: state,
          recent: entry.app == recent ? true : nil))
    }
    apps = targets
    description = (try? String(decoding: JSONEncoder().encode(items), as: UTF8.self)) ?? "[]"
  }
  @MainActor static func current(recent: Launch?) -> Self {
    var running = [pid_t: String]()
    for app in NSWorkspace.shared.runningApplications where !app.isTerminated {
      running[app.processIdentifier] = app.bundleURL?.path
    }
    return Self(
      entries: Launch.catalog.entries, windows: WindowRef.list(), running: running, recent: recent)
  }
  func app(_ id: String) -> Launch? {
    guard id.first == "#", let i = Int(id.dropFirst()), i > 0, i <= apps.count, id == "#\(i)" else {
      return nil
    }
    return apps[i - 1]
  }
}

struct AppQuestion {
  let at: ContinuousClock.Instant
  let options: [Launch]
  init(_ options: [Launch] = [], at: ContinuousClock.Instant = .now) {
    self.at = at
    self.options = Array(options.prefix(4))
  }
  var prompt: String {
    if options.isEmpty { return "想打开哪个应用？" }
    let names = options.enumerated().map { index, app in
      "\(index+1). " + app.rawValue
    }.joined(separator: "，")
    return "要打开哪一个？" + names
  }
  func answer(_ text: String, now: ContinuousClock.Instant = .now) -> Launch? {
    guard at.duration(to: now) < .seconds(25), !Spoken.negated(text) else { return nil }
    let name = Spoken.strip(Spoken.clean(text), ["就选", "选择", "选", "就是", "是", "那个", "叫"])
    let matches = Launch.openingMatches(name)
    if matches.count == 1, let app = matches.first { return app }
    let ordinals = ["一", "二", "三", "四"]
    for (i, app) in options.enumerated() {
      if ["第" + ordinals[i] + "个", "第" + ordinals[i], "第\(i+1)个", String(i + 1), ordinals[i]]
        .contains(name)
        || (options.count == 1 && ["是的", "好", "好的", "对", "是", "就这个"].contains(Command.trim(text)))
      {
        return app
      }
    }
    return nil
  }
}

extension Launch {
  static func request(_ text: String) -> String? {
    let s = Spoken.clean(text)
    if ["打开", "打开一下", "启动", "打开应用", "打开软件", "打开一个应用", "打开那个软件", "打开一个软件", "打开一个"].contains(s) {
      return ""
    }
    return Spoken.launchName(s)
  }
  // A scoped control request is not an open command until the inner action
  // has been parsed and validated independently.
  static func scoped(_ raw: String) -> Command? {
    let text = Spoken.clean(raw)
    guard text.hasPrefix("在"), !Spoken.negated(raw) else { return nil }
    let s = String(text.dropFirst())
    for i in s.indices.dropFirst() {
      let rest = String(s[i...])
      guard
        ["点击", "点按", "点一下", "移动到", "移到", "向上", "向下", "输入", "键入"].contains(where: rest.hasPrefix)
      else { continue }
      var name = Command.trim(String(s[..<i]))
      for suffix in ["里面", "窗口中", "里", "中", "上"] where name.hasSuffix(suffix) {
        name = Command.trim(String(name.dropLast(suffix.count)))
        break
      }
      guard let app = resolve(name) else { continue }
      let action = Command.parse(rest)
      switch action {
      case .move, .click, .scroll, .type: return .targeted(app, action)
      default: return nil
      }
    }
    return nil
  }
}
