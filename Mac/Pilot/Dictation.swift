import AVFoundation
import AppKit
import CoreAudio
import Speech

enum PilotAudioRoute {
  static func read(_ id: AudioObjectID, _ selector: AudioObjectPropertySelector) -> UInt32? {
    var key = AudioObjectPropertyAddress(
      mSelector: selector, mScope: kAudioObjectPropertyScopeGlobal,
      mElement: kAudioObjectPropertyElementMain)
    var value: UInt32 = 0
    var size = UInt32(MemoryLayout<UInt32>.size)
    guard AudioObjectGetPropertyData(id, &key, 0, nil, &size, &value) == noErr else { return nil }
    return value
  }
  static func allowed(_ transport: UInt32) -> Bool {
    transport != kAudioDeviceTransportTypeVirtual && transport != kAudioDeviceTransportTypeAggregate
  }
  static func microphone() throws -> AudioDeviceID {
    guard
      let id = read(
        AudioObjectID(kAudioObjectSystemObject), kAudioHardwarePropertyDefaultInputDevice),
      id != kAudioObjectUnknown, let transport = read(id, kAudioDevicePropertyTransportType)
    else { throw LabError("没有找到麦克风，请检查系统声音输入。") }
    guard allowed(transport) else {
      throw LabError("当前输入是虚拟或聚合设备，请在系统声音设置中选择麦克风。")
    }
    return id
  }
}

// Switch recognition requests without closing the microphone between utterances.
private final class SpeechFeed: @unchecked Sendable {
  private let lock = NSLock()
  private var current: SFSpeechAudioBufferRecognitionRequest?
  func use(_ request: SFSpeechAudioBufferRecognitionRequest?) {
    lock.lock()
    defer { lock.unlock() }
    current = request
  }
  func push(_ buffer: AVAudioPCMBuffer) {
    lock.lock()
    defer { lock.unlock() }
    current?.append(buffer)
  }
}
@MainActor final class Dictation {
  private let feed = SpeechFeed()
  private let cloud = CloudSpeech()
  private var useCloud = false
  private var recordingID = UUID()
  private let engine = AVAudioEngine()
  private var routeMonitor: Task<Void, Never>?
  private var source: AudioDeviceID?
  private func prepareInput() throws {
    source = try PilotAudioRoute.microphone()
    let node = engine.inputNode
    if !node.isVoiceProcessingEnabled {
      do { try node.setVoiceProcessingEnabled(true) } catch {
        throw LabError("当前麦克风无法启用回声消除，请换用内置麦克风或耳机。")
      }
    }
    node.isVoiceProcessingAGCEnabled = false
    node.voiceProcessingOtherAudioDuckingConfiguration =
      .init(enableAdvancedDucking: false, duckingLevel: .min)
  }
  private func monitorRoute() {
    guard let source else { return }
    routeMonitor?.cancel()
    routeMonitor = Task { [weak self] in
      while !Task.isCancelled {
        do { try await Task.sleep(for: .milliseconds(250)) } catch { return }
        guard let self, self.listening else { return }
        guard (try? PilotAudioRoute.microphone()) == source, self.engine.isRunning else {
          self.fail("声音输入已变化，已停止聆听。请检查麦克风后重新开始。")
          return
        }
      }
    }
  }
  private let recognizer = SFSpeechRecognizer(locale: Locale(identifier: "zh-CN"))
  private var request: SFSpeechAudioBufferRecognitionRequest?
  private var recognition: SFSpeechRecognitionTask?
  private var tap = false
  private var token = UUID()
  var onClipStarted: (() -> Void)?
  var onCommitted: ((String) -> Void)?
  var onWords: ((String, Bool) -> Void)?
  var onError: ((String) -> Void)?
  var onLevel: ((Double) -> Void)?
  var onPhase: ((String) -> Void)?
  var onReady: (() -> Void)?
  var listening = false
  private var rotation: Task<Void, Never>?
  private var failures = 0
  var available: Bool { recognizer?.supportsOnDeviceRecognition == true }
  func start(cloud enabled: Bool = false, deviceToken: String? = nil) async {
    stop()
    listening = true
    let id = token
    guard enabled || available else {
      fail("本机中文识别不可用，请先使用文字指令。")
      return
    }
    let mic = await AVCaptureDevice.requestAccess(for: .audio)
    guard listening, token == id else { return }
    guard mic else {
      fail("请在系统设置中允许 Pilot 使用麦克风。")
      return
    }
    do { try prepareInput() } catch {
      fail(error.localizedDescription)
      return
    }
    if enabled {
      let format = engine.inputNode.outputFormat(forBus: 0)
      guard format.sampleRate > 0, format.channelCount > 0 else {
        fail("没有可用的音频输入。")
        return
      }
      useCloud = true
      do {
        let pcm = try cloud.start(
          format: format, deviceToken: deviceToken,
          began: { [weak self] in
            if let self, self.token == id, self.listening { self.onClipStarted?() }
          },
          phase: { [weak self] phase in
            if let self, self.token == id, self.listening { self.onPhase?(phase) }
          },
          committed: { [weak self] text in
            guard let self, self.token == id, self.listening else { return }
            self.onCommitted?(text)
          },
          words: { [weak self] text, final in
            guard let self, self.token == id, self.listening else { return }
            self.onWords?(text, final)
          },
          failed: { [weak self] error in
            if self?.token == id { self?.fail(error) }
          })
        startTap(format, pcm: pcm)
      } catch { fail(error.localizedDescription) }
      return
    }
    let auth = await withCheckedContinuation { c in
      SFSpeechRecognizer.requestAuthorization { c.resume(returning: $0) }
    }
    guard listening, token == id else { return }
    guard auth == .authorized else {
      fail("请在系统设置中允许 Pilot 使用语音识别。")
      return
    }
    begin()
  }
  private func begin() {
    guard listening, let recognizer, recognizer.supportsOnDeviceRecognition else {
      fail("本机识别服务不可用。")
      return
    }
    let req = SFSpeechAudioBufferRecognitionRequest()
    req.requiresOnDeviceRecognition = true
    req.shouldReportPartialResults = true
    req.taskHint = .dictation
    req.contextualStrings = Launch.hints
    let input = engine.inputNode
    let format = input.outputFormat(forBus: 0)
    guard format.sampleRate > 0, format.channelCount > 0 else {
      fail("没有可用的音频输入。")
      return
    }
    let id = token
    request = req
    feed.use(req)
    recognition = recognizer.recognitionTask(with: req) { [weak self] result, error in
      let text = result?.bestTranscription.formattedString
      let final = result?.isFinal == true
      let failed = error != nil
      Task { @MainActor in
        guard let self, self.token == id, self.listening else { return }
        if let text, !text.isEmpty {
          self.failures = 0
          self.onWords?(text, final)
        }
        if self.token == id && (failed || final) {
          if failed { self.failures += 1 }
          if self.failures >= 3 { self.fail("识别中断，请检查中文听写资源或麦克风。") } else { self.renew() }
        }
      }
    }
    startTap(format)
    guard listening else { return }
    rotation = Task {
      try? await Task.sleep(for: .seconds(52))
      if self.token == id && self.listening { self.renew() }
    }
  }
  func startLive(_ pipe: AsyncThrowingStream<Data, Error>.Continuation) throws {
    stop()
    guard AVCaptureDevice.authorizationStatus(for: .audio) == .authorized else {
      throw LabError("请允许麦克风权限。")
    }
    try prepareInput()
    let format = engine.inputNode.outputFormat(forBus: 0)
    guard format.sampleRate > 0, format.channelCount > 0 else { throw LabError("没有可用的麦克风。") }
    let pcm = try SpeechPCM(format: format, pipe: pipe)
    useCloud = true
    listening = true
    startTap(format, pcm: pcm)
  }
  private func startTap(_ format: AVAudioFormat, pcm: SpeechPCM? = nil) {
    let input = engine.inputNode
    if !tap {
      let capture = recordingID
      let feed = self.feed
      let consume: @Sendable (AVAudioPCMBuffer) -> Void = { [weak self] buffer in
        if let pcm { pcm.push(buffer) } else { feed.push(buffer) }
        if let ptr = buffer.floatChannelData?[0], buffer.frameLength > 0 {
          let n = Int(buffer.frameLength)
          var power: Float = 0
          for i in stride(from: 0, to: n, by: 4) { power += ptr[i] * ptr[i] }
          let level = min(1, sqrt(Double(power) * 4 / Double(n)) * 13)
          Task { @MainActor in
            if let self, self.recordingID == capture && self.listening { self.onLevel?(level) }
          }
        }
      }
      if #available(macOS 27, *) {
        do {
          try input.installAudioTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            consume(AVAudioPCMBuffer(copying: buffer))
          }
        } catch {
          fail("无法接入当前麦克风，请检查设备。")
          return
        }
      } else {
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in consume(buffer)
        }
      }
      tap = true
      do {
        engine.prepare()
        try engine.start()
        monitorRoute()
        onReady?()
      } catch {
        fail("麦克风未能启动，请检查输入设备。")
        return
      }
    }
  }
  func renew() {
    guard listening, !useCloud else { return }
    finishRequest()
    begin()
  }
  func stop() {
    listening = false
    cloud.stop()
    useCloud = false
    failures = 0
    clear()
  }
  private func fail(_ message: String) {
    stop()
    onError?(message)
  }
  private func finishRequest() {
    token = UUID()
    rotation?.cancel()
    rotation = nil
    feed.use(nil)
    request?.endAudio()
    request = nil
    recognition?.cancel()
    recognition = nil
  }
  private func clear() {
    routeMonitor?.cancel()
    routeMonitor = nil
    let usedInput = source != nil
    source = nil
    recordingID = UUID()
    finishRequest()
    if tap {
      engine.inputNode.removeTap(onBus: 0)
      tap = false
    }
    engine.stop()
    if usedInput && engine.inputNode.isVoiceProcessingEnabled {
      try? engine.inputNode.setVoiceProcessingEnabled(false)
    }
  }
}
