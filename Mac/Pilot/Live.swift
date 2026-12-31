import SwiftUI

// The app can be in the background while its sheet mounts. A key window
// lookup then returns nil, or a different panel. Bind to the actual host.
private struct PilotSheetAnchor: NSViewRepresentable {
  let live: LiveControl
  final class Anchor: NSView {
    weak var controller: LiveControl?
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      if let window { controller?.panel = window }
    }
  }
  func makeNSView(context: Context) -> Anchor {
    let anchor = Anchor()
    anchor.controller = live
    return anchor
  }
  func updateNSView(_ anchor: Anchor, context: Context) {
    anchor.controller = live
    if let window = anchor.window { live.panel = window }
  }
}

struct LivePanel: View {
  @ObservedObject var live: LiveControl
  @Binding var speechSettings: Bool
  let showBadge: Bool
  @State private var inFront = true
  private var floatingStatus: PilotBadge? {
    live.badge(inFront: inFront, enabled: showBadge)
  }
  @Environment(\.colorScheme) var scheme
  @Environment(\.accessibilityReduceMotion) var reduce
  private var purple: Color {
    scheme == .dark
      ? Color(red: 0.66, green: 0.59, blue: 1) : Color(red: 0.39, green: 0.28, blue: 0.89)
  }
  private var busy: Bool { live.active || live.demo || live.requesting }
  private var recording: Bool { live.listening || live.requesting }
  private var actionsLocked: Bool { busy || recording }
  var body: some View {
    VStack(alignment: .leading, spacing: 16) {
      HStack {
        Label(live.modeTitle, systemImage: "viewfinder")
          .lineLimit(1).truncationMode(.middle).foregroundStyle(purple).help(live.modeTitle)
        Spacer()
        Button {
          live.compactPanel()
        } label: {
          Label("悬浮", systemImage: "rectangle.compress.vertical")
        }.help("收起主窗口，只保留可拖动的语音控制条").disabled(live.demo)
        Button {
          live.changeCaption(CaptionChange(visible: !live.captionsOn))
        } label: {
          Label("字幕", systemImage: live.captionsOn ? "captions.bubble.fill" : "captions.bubble")
        }
        .help("可以说「字幕调成黄色」「字号放大一点」")
        Button {
          live.stop()
          live.writing = true
        } label: {
          Label("写作", systemImage: "square.and.pencil")
        }
        .disabled(busy)
      }.controlSize(.large)
      HStack(spacing: 12) {
        Button {
          live.toggleMic()
        } label: {
          ZStack {
            Circle().fill((recording ? Color.red : purple).opacity(0.13)).frame(
              width: 75, height: 75
            )
            .scaleEffect(reduce ? 1 : 1 + live.volume * 0.18)
            Circle().fill(recording ? Color.red : purple).frame(width: 59, height: 59)
            Image(systemName: recording ? "stop.fill" : "mic.fill").font(
              .system(size: 23, weight: .medium)
            ).foregroundStyle(.white)
          }
        }.buttonStyle(.plain).accessibilityLabel(recording ? "停止聆听" : "开始聆听").disabled(
          live.demo || (!recording && live.active))
        VStack(alignment: .leading, spacing: 6) {
          Text(
            live.demo
              ? "模拟语音演示"
              : live.requesting
                ? (live.usingLive ? "连接 Live…" : "正在连接麦克风")
                : live.listening
                  ? (live.waitingForSpeech ? "等你说完" : (live.revising ? "正在听补充" : live.hearingPhase))
                  : "点麦克风，直接说"
          ).font(.system(size: 19, weight: .semibold))
          if live.listening {
            HStack(spacing: 3) {
              ForEach(0..<18, id: \.self) { i in
                Capsule().fill(purple.opacity(0.78)).frame(
                  width: 4, height: 4 + (reduce ? 0 : live.volume * 20 * abs(sin(Double(i) * 1.7))))
              }
            }.frame(height: 21)
          } else {
            Text(live.demo ? "使用预设片段，不录音" : (live.usingLive ? "发送语音和目标窗口画面" : "也可以打字，按回车执行"))
              .foregroundStyle(.secondary)
          }
        }
        Spacer()
        if !live.usingLive && !actionsLocked {
          Button {
            speechSettings = true
          } label: {
            Label(
              live.cloudListening ? "阿里云" : "本机听写",
              systemImage: live.cloudListening ? "cloud.fill" : "waveform")
          }.help("切换语音识别来源").disabled(actionsLocked).fixedSize()
        }
        if live.listening && !live.usingLive
          && (live.active || live.waitingForSpeech || live.hasPendingSpeech)
        {
          Button("停下任务") { live.interruptTask() }
            .controlSize(.large).help("只停下这次任务，麦克风继续听")
        }
        if busy || recording {
          Button {
            live.stop()
          } label: {
            Label(recording ? "结束聆听" : "停止", systemImage: "stop.circle.fill")
          }.tint(.red).buttonStyle(.bordered).controlSize(.large)
            .help(live.hotkey ? "全局停止 " + live.hotkeyText : "此窗口内按 Esc 停止")
        }
      }.padding(.horizontal, 14).padding(.vertical, 12)
        .background(purple.opacity(0.075), in: RoundedRectangle(cornerRadius: 18))
      HStack {
        TextField(live.usingLive ? "文字指令使用普通模型" : "输入指令", text: $live.input).textFieldStyle(
          .roundedBorder
        ).controlSize(.large)
          .onSubmit { if !live.demo { live.send() } }.disabled(
            actionsLocked || !live.continuous)
        Button("执行") { live.send() }.buttonStyle(.borderedProminent).controlSize(.large)
          .disabled(live.input.isEmpty || actionsLocked || !live.continuous)
      }
      HStack {
        Menu("示例指令") {
          ForEach(
            [
              "帮我打开一个应用", "把它最小化", "把它切到最前面", "能产生字幕吗？",
              "把字幕调成黄色", "字号再大一点", "向下滚动", "打开备忘录，写一份明天的工作计划",
              "打开计算器", "移动到设置", "打开默认浏览器", "帮我找一个听歌的软件",
            ],
            id: \.self
          ) { s in Button(s) { live.input = s } }
          Divider()
          Menu("白板练习") {
            ForEach(["打开白板，输入你好，Sharkode", "点击星标", "点击换行"], id: \.self) { phrase in
              Button(phrase) {
                live.chooseWindow(nil)
                live.input = phrase
              }
            }
          }
        }.fixedSize().disabled(actionsLocked)
        Button("本机演示") { live.play() }.disabled(actionsLocked)
          .help("用白板演示输入和点击，不使用麦克风或模型。")
        Spacer()
        Button(live.usingLive ? "测试连接" : "测试识图") { live.checkModel() }
          .disabled(actionsLocked)
          .help(live.usingLive ? "只建立会话，不发送音视频。" : "发送生成的数字图和提示词，不发送桌面，可能计费。")
      }
      Divider()
      HStack {
        Image(systemName: "cursorarrow.rays").foregroundStyle(purple)
        Text("控制窗口").fontWeight(.medium)
        Menu {
          if live.usingLive || (live.interpret && live.vision) {
            Button("自动跟随前台窗口") { live.followFront() }
          }
          if !live.usingLive { Button("Pilot 白板") { live.chooseWindow(nil) } }
          Divider()
          ForEach(live.windows) { w in
            Button(w.label) {
              live.chooseWindow(w)
            }
          }
          Divider()
          Button("刷新窗口列表") { live.refresh() }
        } label: {
          Text(
            live.usingLive && recording
              ? (live.liveWindow.isEmpty ? "暂无窗口" : live.liveWindow) : live.targetLabel
          ).lineLimit(1)
        }
        Button {
          Launch.reload()
          live.refresh()
        } label: {
          Image(systemName: "arrow.clockwise")
        }.help("刷新窗口列表").accessibilityLabel("刷新窗口列表")
      }.controlSize(.large).disabled(actionsLocked)
      VStack(alignment: .leading, spacing: 10) {
        let phase = live.signal
        let working = phase.working || live.requesting || live.demo
        let waiting = live.waitingForSpeech && !live.active
        HStack(spacing: 12) {
          Image(
            systemName: live.error && !waiting
              ? "exclamationmark.circle.fill"
              : (working || waiting
                ? phase.symbol : (live.performedSteps > 0 ? "flag.fill" : "waveform"))
          )
          .font(.system(size: 21, weight: .medium))
          .foregroundStyle(live.error && !waiting ? Color.orange : purple)
          .symbolEffect(.pulse, options: .repeating, isActive: working && !reduce)
          .frame(width: 30, height: 30)
          VStack(alignment: .leading, spacing: 5) {
            Text(
              verbatim: waiting
                ? "请接着说，后半句还没执行。"
                : (phase == .preparing
                  ? "正在准备 " + live.preparingName : (phase.working ? phase.title : live.status))
            )
            .font(.headline).lineLimit(3)
            if !waiting && (live.active || live.performedSteps > 0) {
              HStack(spacing: 10) {
                if live.performedSteps > 0 { Text("已操作 \(live.performedSteps) 步") }
                if live.active, let start = live.startedAt { PilotElapsed(start: start) }
              }.font(.callout).foregroundStyle(.secondary)
            }
          }
        }.frame(maxWidth: .infinity, alignment: .leading)
        if let question = live.question, !question.options.isEmpty {
          HStack {
            ForEach(Array(question.options.enumerated()), id: \.offset) { i, app in
              Button(app.rawValue) { live.chooseApp(i) }.lineLimit(1).help(
                app.path ?? app.rawValue)
            }
          }
        }
      }.padding(15).frame(
        maxWidth: .infinity, minHeight: 92, maxHeight: .infinity, alignment: .leading
      )
      .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 14))
      HStack {
        if live.usingLive {
          Label("实时音视频", systemImage: "waveform")
        } else {
          Label("说「等一下」停下任务，「停止操作」结束聆听", systemImage: "mic")
        }
        Spacer()
        Text(live.hotkey ? "全局停止  " + live.hotkeyText : "窗口内按 Esc 停止").foregroundStyle(.secondary)
      }.font(.callout)
    }.padding(22)
      .background(PilotSheetAnchor(live: live).frame(width: 0, height: 0))
      .tint(purple)
      .onAppear {
        inFront = NSApp.isActive
        live.setup()
      }
      .onReceive(
        NotificationCenter.default.publisher(for: NSApplication.didResignActiveNotification)
      ) { _ in
        inFront = false
      }
      .onReceive(
        NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)
      ) { _ in
        inFront = true
      }
      .onChange(of: floatingStatus, initial: true) { _, value in
        live.badgePanel.show(value)
      }
      .onDisappear { live.suspendControls() }
      .onReceive(
        NSWorkspace.shared.notificationCenter.publisher(
          for: NSWorkspace.didActivateApplicationNotification)
      ) { _ in
        if (live.usingLive || (live.vision && live.interpret)) && !live.active { live.refresh() }
      }
      .sheet(isPresented: $live.writing) {
        VStack(spacing: 0) {
          HStack {
            Spacer()
            Button("返回控制") { live.writing = false }
          }.padding([.horizontal, .top], 16)
          TaskPanel(lab: live.writer, embedded: true)
        }.interactiveDismissDisabled()
      }
  }
}

// The floating panel receives only fixed labels, counts and timestamps. It must
// never echo the user's request, window title, document content or model reply.
enum PilotSignal: Equatable {
  case connected, listening, transcribing, continuing, preparing, revising, thinking, waitingModel, acting, checking,
    exploring, needsInput, ended, unverified, failed
  var title: String {
    switch self {
    case .connected: return "手机已连接"
    case .listening: return "正在听"
    case .transcribing: return "正在听写"
    case .continuing: return "等你说完"
    case .preparing: return "正在准备"
    case .revising: return "正在听补充"
    case .exploring: return "正在找入口"
    case .thinking: return "正在思考"
    case .waitingModel: return "正在等模型响应"
    case .acting: return "正在操作"
    case .checking: return "正在核对结果"
    case .needsInput: return "等你补充"
    case .ended: return "本轮结束"
    case .unverified: return "已操作，待核对"
    case .failed: return "未完成"
    }
  }
  var symbol: String {
    switch self {
    case .connected: return "iphone.radiowaves.left.and.right"
    case .listening, .transcribing: return "waveform"
    case .exploring: return "magnifyingglass"
    case .preparing: return "viewfinder"
    case .continuing, .revising, .needsInput: return "ellipsis.bubble"
    case .thinking: return "sparkles"
    case .waitingModel: return "hourglass"
    case .acting: return "cursorarrow.click.2"
    case .checking: return "doc.text.magnifyingglass"
    case .ended: return "flag.fill"
    case .unverified: return "questionmark.circle"
    case .failed: return "exclamationmark.circle.fill"
    }
  }
  var working: Bool {
    self == .thinking || self == .waitingModel || self == .acting || self == .checking || self == .exploring
  }
}

private struct PilotElapsed: View {
  let start: Date
  var body: some View {
    TimelineView(.periodic(from: start, by: 1)) { tick in
      Text("\(max(0, Int(tick.date.timeIntervalSince(start)))) 秒").monospacedDigit()
    }
  }
}

struct PilotBadge: Equatable {
  let signal: PilotSignal
  let count: Int
  let started: Date?
}

private struct PilotBadgeView: View {
  let badge: PilotBadge
  @Environment(\.accessibilityReduceMotion) var reduce
  var body: some View {
    HStack(spacing: 9) {
      Image(systemName: badge.signal.symbol)
        .foregroundStyle(
          badge.signal == .failed ? Color.orange : Color(red: 0.76, green: 0.70, blue: 1)
        )
        .symbolEffect(.pulse, options: .repeating, isActive: badge.signal.working && !reduce)
        .frame(width: 19)
      Text("Pilot").fontWeight(.bold)
      Text(badge.signal.title).fontWeight(.medium)
      if badge.count > 0 { Text("已操作 \(badge.count) 步").foregroundStyle(.secondary) }
      if let start = badge.started {
        PilotElapsed(start: start).frame(minWidth: 42).foregroundStyle(.secondary)
      }
    }
    .font(.system(size: 13, design: .rounded))
    .foregroundStyle(.white)
    .padding(.horizontal, 17).frame(height: 40)
    .background(.black.opacity(0.84), in: Capsule())
    .overlay(Capsule().stroke(.white.opacity(0.2)))
    .environment(\.colorScheme, .dark)
    .fixedSize()
  }
}

@MainActor final class PilotBadgePanel {
  private(set) var panel: NSPanel?
  func show(_ badge: PilotBadge?) {
    guard let badge, let screen = NSScreen.main ?? NSScreen.screens.first else {
      panel?.orderOut(nil)
      panel = nil
      return
    }
    let window =
      panel
      ?? NSPanel(
        contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel],
        backing: .buffered, defer: false)
    if panel == nil {
      window.title = "Pilot 状态"
      window.isOpaque = false
      window.backgroundColor = .clear
      window.hidesOnDeactivate = false
      window.ignoresMouseEvents = true
      window.level = .floating
      window.collectionBehavior = [
        .canJoinAllSpaces, .fullScreenAuxiliary, .transient, .ignoresCycle,
      ]
      window.sharingType = .none
      panel = window
    }
    let view = NSHostingView(rootView: PilotBadgeView(badge: badge))
    window.contentView = view
    let size = view.fittingSize
    let area = screen.visibleFrame
    window.setFrame(
      NSRect(
        x: area.midX - size.width / 2, y: area.maxY - size.height - 14,
        width: size.width, height: size.height
      ).integral, display: true)
    window.orderFrontRegardless()
  }
}

// An interactive, deliberately entered compact mode, separate from the passive
// click-through indicator. Controls must not activate Host over the target app.
private final class VoicePanel: NSPanel {
  override var canBecomeKey: Bool { false }
  override var canBecomeMain: Bool { false }
}
private final class VoiceHost: NSHostingView<VoicePill> {
  override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}
private struct VoiceGrip: NSViewRepresentable {
  final class Handle: NSView {
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func mouseDown(with event: NSEvent) { window?.performDrag(with: event) }
    override func resetCursorRects() { addCursorRect(bounds, cursor: .openHand) }
  }
  func makeNSView(context: Context) -> Handle { Handle() }
  func updateNSView(_ view: Handle, context: Context) {}
}

private struct VoicePill: View {
  @ObservedObject var live: LiveControl
  @Environment(\.accessibilityReduceMotion) var reduce
  private var recording: Bool { live.requesting || live.listening }
  private var busy: Bool { live.active || live.signal.working }
  private var color: Color {
    live.error ? .orange : Color(red: 0.75, green: 0.68, blue: 1.0)
  }
  private var title: String {
    if live.requesting { return "正在连接" }
    if live.error && !live.active {
      return live.performedSteps > 0 ? PilotSignal.unverified.title : "需要查看"
    }
    if !recording && !busy && !live.hasResult { return "Pilot" }
    return live.signal.title
  }
  private var hint: String {
    if live.error || live.signal == .needsInput { return "展开查看详情" }
    if live.requesting { return "准备麦克风" }
    if busy { return live.performedSteps == 0 ? "可随时打断" : "已操作 \(live.performedSteps) 步" }
    if live.waitingForSpeech { return "可以接着说" }
    return recording ? "麦克风已开启" : "点麦克风开始"
  }
  var body: some View {
    HStack(spacing: 11) {
      Button {
        live.toggleMic()
      } label: {
        ZStack {
          Circle().fill(recording ? Color(red: 0.97, green: 0.31, blue: 0.36) : color)
          if live.listening {
            HStack(spacing: 2.5) {
              ForEach(0..<5, id: \.self) { i in
                Capsule().fill(.white).frame(
                  width: 2.5,
                  height: [6, 11, 16, 10, 5][i] + (reduce ? 0 : live.volume * (i == 2 ? 9 : 5)))
              }
            }
          } else {
            Image(systemName: recording ? "stop.fill" : "mic.fill")
              .font(.system(size: 17, weight: .semibold)).foregroundStyle(
                recording ? .white : .black)
          }
        }.frame(width: 40, height: 40).contentShape(Circle())
      }.buttonStyle(.plain)
        .help(recording ? "停止任务并关闭麦克风" : "开始聆听")
        .accessibilityLabel(recording ? "结束聆听" : "开始聆听")
        .disabled(!recording && busy)
      VStack(alignment: .leading, spacing: 3) {
        HStack(spacing: 5) {
          Image(systemName: recording || busy ? live.signal.symbol : "sparkles")
            .foregroundStyle(color).font(.system(size: 12, weight: .medium))
            .symbolEffect(.pulse, options: .repeating, isActive: busy && !reduce)
          Text(title).font(.system(size: 14, weight: .semibold, design: .rounded))
        }
        HStack(spacing: 6) {
          Text(hint)
          if let start = live.startedAt, live.active { PilotElapsed(start: start) }
        }.font(.system(size: 11)).foregroundStyle(.white.opacity(0.66))
      }.frame(width: 127, alignment: .leading).lineLimit(1)
        .overlay(VoiceGrip().help("拖动调整位置"))
      let canStop = busy || live.waitingForSpeech || live.hasPendingSpeech
      Button {
        if canStop {
          live.interruptTask()
        } else {
          live.changeCaption(CaptionChange(visible: !live.captionsOn))
        }
      } label: {
        Image(
          systemName: canStop
            ? "stop.fill" : (live.captionsOn ? "captions.bubble.fill" : "captions.bubble")
        )
        .font(.system(size: canStop ? 12 : 15, weight: .medium))
        .foregroundStyle(!canStop && live.captionsOn ? color : .white)
        .frame(width: 29, height: 29).background(.white.opacity(0.12), in: Circle())
      }.buttonStyle(.plain).help(canStop ? "停下当前任务" : "切换字幕")
        .accessibilityLabel(canStop ? "停下当前任务" : "切换字幕")
      Rectangle().fill(.white.opacity(0.16)).frame(width: 1, height: 21)
      Button {
        live.expandPanel()
      } label: {
        Image(systemName: "arrow.up.left.and.arrow.down.right")
          .font(.system(size: 13, weight: .semibold)).frame(width: 26, height: 34)
          .contentShape(Rectangle())
      }.buttonStyle(.plain).help("展开 Pilot").accessibilityLabel("展开 Pilot")
    }
    .padding(.leading, 8).padding(.trailing, 13).frame(height: 56)
    .foregroundStyle(.white)
    .background(
      LinearGradient(
        colors: [
          Color(red: 0.15, green: 0.14, blue: 0.20),
          Color(red: 0.075, green: 0.072, blue: 0.105),
        ], startPoint: .topLeading, endPoint: .bottomTrailing
      ).opacity(0.96), in: Capsule()
    )
    .overlay(Capsule().strokeBorder(.white.opacity(0.20), lineWidth: 1))
    .environment(\.colorScheme, .dark)
    .fixedSize()
    .frame(width: 298, height: 60)
  }
}

@MainActor final class CompactPilot {
  private(set) var window: NSPanel?
  private weak var root: NSWindow?
  private var lastPosition: CGPoint?
  func present(_ live: LiveControl, sheet: NSWindow) {
    guard window == nil, let screen = sheet.screen ?? NSScreen.main else { return }
    let host = VoiceHost(rootView: VoicePill(live: live))
    // Reserve space for the interruption button so the microphone and expand
    // controls do not move as the task changes phase.
    let size = CGSize(width: 298, height: 60)
    let panel = VoicePanel(
      contentRect: NSRect(origin: .zero, size: size),
      styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    panel.title = "Pilot 语音控制"
    panel.isOpaque = false
    panel.backgroundColor = .clear
    panel.hidesOnDeactivate = false
    panel.isReleasedWhenClosed = false
    panel.level = .floating
    panel.worksWhenModal = true
    panel.sharingType = .none
    panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient, .ignoresCycle]
    host.sizingOptions = []
    panel.contentView = host
    let area = screen.visibleFrame
    let fallback = CGPoint(x: area.midX - size.width / 2, y: area.maxY - size.height - 18)
    let point =
      lastPosition.flatMap { p in
        NSScreen.screens.contains(where: { $0.visibleFrame.contains(NSRect(origin: p, size: size)) }
        ) ? p : nil
      } ?? fallback
    panel.setFrameOrigin(point)
    window = panel
    root = sheet.sheetParent ?? sheet
    root?.orderOut(nil)
    panel.orderFrontRegardless()
  }
  func close(restore: Bool) {
    guard let panel = window else { return }
    lastPosition = panel.frame.origin
    window = nil
    panel.orderOut(nil)
    panel.contentView = nil
    if restore { root?.makeKeyAndOrderFront(nil) }
    root = nil
  }
}
