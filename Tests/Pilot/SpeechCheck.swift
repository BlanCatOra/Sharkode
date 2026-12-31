import AVFoundation
import CoreAudio

@MainActor enum SpeechCheck {
  static func run(_ base: String) async throws {
    let server = URL(string: base)!
    precondition(!PilotAudioRoute.allowed(kAudioDeviceTransportTypeVirtual))
    precondition(!PilotAudioRoute.allowed(kAudioDeviceTransportTypeAggregate))
    precondition(PilotAudioRoute.allowed(kAudioDeviceTransportTypeBuiltIn))
    var committed = SpokenOnce()
    let now = ContinuousClock.now
    precondition(committed.accept("点击添加。", at: now))
    precondition(!committed.accept("点击添加", at: now.advanced(by: .milliseconds(400))))
    precondition(committed.accept("点击添加", at: now.advanced(by: .seconds(2))))
    precondition(committed.accept("再点一次", at: now.advanced(by: .seconds(3))))
    let (stream, sink) = AsyncThrowingStream<Data, Error>.makeStream()
    let stereo = AVAudioFormat(standardFormatWithSampleRate: 48000, channels: 2)!
    let converter = try SpeechPCM(format: stereo, pipe: sink)
    let reference = AVAudioPCMBuffer(pcmFormat: stereo, frameCapacity: 960)!
    reference.frameLength = 960
    for index in 0..<960 {
      reference.floatChannelData![0][index] = 0
      reference.floatChannelData![1][index] = 0.8
    }
    converter.push(reference)
    sink.finish()
    var read = 0
    for try await bytes in stream {
      read += bytes.count
      precondition(
        bytes.withUnsafeBytes { raw in
          raw.bindMemory(to: Int16.self).allSatisfy { abs(Int($0)) <= 2 }
        })
    }
    precondition(read > 0)
    print("PASS: virtual route guard, isolated primary mic channel and duplicate speech window")

    var quiet = SpeechBoundary()
    for _ in 0..<200 { precondition(quiet.accept(Data(count: 640)) == nil) }
    precondition((try? SpeechGateway.validate(URL(string: "https://unrelated.invalid")!)) == nil)
    var transcript = SpeechTranscript()
    let one = try transcript.consume("打开白板。", sentenceEnd: true, done: false)
    let repeated = try transcript.consume("打开白板。", sentenceEnd: true, done: false)
    let tail = try transcript.consume("打开白板。第二句。", sentenceEnd: false, done: true)
    precondition(one == "打开白板。" && repeated == one && tail == "打开白板。第二句。")
    precondition((try? transcript.consume("错位", sentenceEnd: true, done: false)) == nil)
    var noisy = SpeechBoundary()
    for _ in 0..<12 { _ = noisy.accept(Data(repeating: 40, count: 640)) }
    var ended = false
    for _ in 0..<23 { ended = noisy.accept(Data(repeating: 2, count: 640))?.end == true }
    precondition(ended)
    var long = SpeechBoundary()
    for _ in 0..<4250 {
      let packet = long.accept(Data(repeating: 48, count: 640))
      precondition(packet?.end != true)
    }
    precondition(long.tooLong)
    let cloud = CloudSpeech()
    defer { cloud.stop() }
    let format = AVAudioFormat(standardFormatWithSampleRate: 48000, channels: 2)!
    var errors = [String]()
    var partials = [String]()
    var finals = [String]()
    let pcm = try cloud.start(
      format: format, server: server,
      words: { text, final in
        if final { finals.append(text) } else { partials.append(text) }
      }, failed: { errors.append($0) })
    for n in 1...2 {
      for i in 0..<56 {
        let input = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: 960)!
        input.frameLength = 960
        for j in 0..<960 {
          let x: Float = i < 15 ? 0.34 * sin(Float(j) * 0.125) : 0
          for k in 0..<2 { input.floatChannelData![k][j] = x }
        }
        pcm.push(input)
      }
      for _ in 0..<130 where finals.count < n && errors.isEmpty {
        try await Task.sleep(for: .milliseconds(20))
      }
      guard finals.count == n, errors.isEmpty else {
        print("FAIL cloud ASR", errors, partials, finals)
        exit(1)
      }
    }
    try await Task.sleep(for: .milliseconds(180))
    cloud.stop()
    let previews = ["点击", "点击星标。", "点击星标。打开", "点击星标。打开字幕。"]
    precondition(partials == previews + previews)
    precondition(finals == ["点击星标。打开字幕。", "点击星标。打开字幕。"])
    let id = Data(repeating: 9, count: 16)
    var press = PilotPress(id: id)
    func packet(_ type: UInt8, _ index: UInt32) -> Data {
      Data([type]) + id + withUnsafeBytes(of: index.bigEndian) { Data($0) }
    }
    precondition(!press.complete(packet(23, 0)))
    let mono = AVAudioFormat(
      commonFormat: .pcmFormatInt16, sampleRate: 16000, channels: 1, interleaved: false)!
    _ = try cloud.start(
      format: mono, pushToTalk: true, server: server,
      words: { text, final in if final { finals.append(text) } else { partials.append(text) } },
      failed: { errors.append($0) })
    for index in 0..<38 {
      let bytes = Data(repeating: index < 15 ? 40 : 0, count: 640)
      let frame = packet(28, UInt32(index)) + bytes
      precondition(press.append(frame) == bytes && press.append(frame) == nil)
      precondition(cloud.pushPacket(bytes))
    }
    precondition(press.append(packet(28, 39) + Data(count: 640)) == nil)
    precondition(!press.complete(packet(23, 39)) && !press.complete(packet(3, 38)))
    for _ in 0..<100 where partials.count < 12 { try await Task.sleep(for: .milliseconds(20)) }
    precondition(partials.count == 12 && finals.count == 2 && press.complete(packet(23, 38)))
    precondition(cloud.pushPacket(Data()))
    for _ in 0..<100 where finals.count < 3 { try await Task.sleep(for: .milliseconds(20)) }
    precondition(errors.isEmpty && finals.count == 3 && finals.last == "点击星标。打开字幕。")
    cloud.stop()
    print("PASS: phone PCM sequence, missing frame, cancellation, explicit release and one final")
    try await mobileRoundTrip(server)
    var turn = SpokenTurn()
    turn.update("我想让你把", final: true, at: now)
    precondition(turn.deadline(lastAudio: now, cloud: true) > now.advanced(by: .seconds(1)))
    turn.beginClip()
    turn.update("左边", final: false)
    turn.update("右边的图移到上面", final: true)
    precondition(turn.text == "我想让你把右边的图移到上面" && !turn.awaitingClip)
    var restart = SpokenTurn()
    restart.update("帮我打开", final: false)
    restart.holdForContinuation()
    restart.update("帮我打开白板", final: true)
    precondition(restart.text == "帮我打开白板")
    for (start, end, expected) in [
      ("把左边的图片", "把左边的图片移到右边", "把左边的图片移到右边"),
      ("帮我把右侧列表", "右侧列表往下滚", "帮我把右侧列表往下滚"),
      ("输入蓝色星球", "蓝色星球很好看", "输入蓝色星球蓝色星球很好看"),
      ("把它放在左边", "不对，放到右边", "把它放在左边不对，放到右边"),
    ] {
      var phrase = SpokenTurn()
      phrase.update(start, final: true)
      phrase.beginClip()
      phrase.update(end, final: true)
      precondition(phrase.text == expected)
    }
    print("PASS: cumulative and overlapping clips, dictation literals and corrections")
    var local = SpokenTurn()
    local.update("打开", final: false)
    local.update("打开白板", final: true, at: now)
    precondition(local.text == "打开白板")
    let resumed = now.advanced(by: .milliseconds(650))
    precondition(local.deadline(lastAudio: resumed, cloud: false) > now.advanced(by: .seconds(1)))
    let live = LiveControl()
    defer { live.teardown() }
    let scope = "dev." + UUID().uuidString + ".nonce"
    let binding = CloudAccount(
      host: "gateway.example.invalid", port: 443, username: "test",
      token: "test:9999999999:" + scope + ":synthetic")
    live.syncSpeechBinding(binding)
    precondition(live.speechBound)
    live.syncSpeechBinding(nil)
    precondition(!live.speechBound)
    let foreign = CloudAccount(
      host: "invalid.example", port: 443, username: "test", token: binding.token)
    precondition(SpeechGateway.deviceToken(foreign) == nil)
    let user = CloudAccount(
      host: "gateway.example.invalid", port: 443, username: "test", token: "test:9999999999:user:synthetic")
    precondition(SpeechGateway.deviceToken(user) == nil)
    live.setCloudListening(true)
    live.listening = true
    live.mic.onClipStarted?()
    live.mic.onWords?("打开。", true)
    try await Task.sleep(for: .milliseconds(560))
    precondition(!live.active && !live.pad.window.isVisible && live.input == "打开")
    live.mic.onClipStarted?()
    try await Task.sleep(for: .milliseconds(750))
    live.mic.onWords?("黑板", false)
    precondition(live.input == "打开黑板" && !live.active)
    live.mic.onWords?("白板", true)
    precondition(live.input == "打开白板" && !live.active)
    live.mic.onWords?("停止操作", false)
    try await Task.sleep(for: .milliseconds(430))
    precondition(!live.listening && !live.pad.window.isVisible)
    live.listening = true
    live.mic.onClipStarted?()
    live.mic.onWords?("打开", true)
    try await Task.sleep(for: .milliseconds(580))
    live.mic.onClipStarted?()
    live.mic.onWords?("白板", false)
    try await Task.sleep(for: .milliseconds(720))
    precondition(!live.pad.window.isVisible && !live.active && live.input == "打开白板")
    let clipEnd = ContinuousClock.now
    live.mic.onWords?("白板。", true)
    for _ in 0..<60 where !live.pad.window.isVisible {
      try await Task.sleep(for: .milliseconds(20))
    }
    precondition(live.pad.window.isVisible && live.listening)
    print(
      "PASS: multi-clip turn, corrected preview, immediate stop, synthetic final to board",
      clipEnd.duration(to: .now))
    live.pad.window.orderOut(nil)
    live.mic.onWords?("打开白板", true)
    try await Task.sleep(for: .milliseconds(180))
    precondition(!live.pad.window.isVisible)
    live.mic.onWords?("停止操作", false)
    precondition(!live.listening)
    live.mic.onWords?("打开白板", true)
    precondition(!live.active && !live.pad.window.isVisible)
    for text in ["帮我打开", "打开画板然后", "我想让你把", "请打开"] {
      var draft = SpokenTurn()
      draft.update(text, final: true)
      precondition(draft.needsContinuation)
    }
    for text in ["打开画板", "把页面往下滑", "我找到了", "切换到上一页", "帮我打开最近的"] {
      var complete = SpokenTurn()
      complete.update(text, final: true)
      precondition(!complete.needsContinuation)
    }
    live.listening = true
    live.mic.onClipStarted?()
    live.mic.onWords?("帮我打开", true)
    for _ in 0..<120 where !live.waitingForSpeech {
      try await Task.sleep(for: .milliseconds(25))
    }
    precondition(live.waitingForSpeech && !live.active && !live.pad.window.isVisible)
    live.mic.onClipStarted?()
    live.mic.onWords?("白板", true)
    precondition(live.input == "帮我打开白板" && !live.waitingForSpeech)
    live.mic.onClipStarted?()
    live.mic.onWords?("等一下", false)
    live.mic.onWords?("打开白板", true)
    try await Task.sleep(for: .milliseconds(450))
    precondition(live.listening && !live.active && !live.pad.window.isVisible && live.input.isEmpty)
    live.mic.onClipStarted?()
    live.mic.onWords?("等一下", false)
    live.mic.onWords?("等一下，换成右边那个", true)
    precondition(live.input == "换成右边那个" && live.revising && !live.active && live.listening)
    live.interruptTask()
    print(
      "PASS: soft-stop prefix followed by correction is preserved, unrelated late result discarded")
    live.mic.onClipStarted?()
    live.mic.onWords?("打开白板然后", true)
    for _ in 0..<120 where !live.waitingForSpeech {
      try await Task.sleep(for: .milliseconds(25))
    }
    precondition(live.waitingForSpeech && !live.active && !live.pad.window.isVisible)
    for _ in 0..<320 where live.waitingForSpeech {
      try await Task.sleep(for: .milliseconds(25))
    }
    precondition(
      live.listening && !live.waitingForSpeech && live.input.isEmpty && !live.pad.window.isVisible)
    live.mic.onClipStarted?()
    live.mic.onWords?("打开白板", true)
    for _ in 0..<60 where !live.pad.window.isVisible {
      try await Task.sleep(for: .milliseconds(20))
    }
    precondition(live.pad.window.isVisible && live.listening)
    live.mic.onClipStarted?()
    live.mic.onWords?("等一下", false)
    live.mic.onWords?("等一下，停止操作", false)
    precondition(!live.listening && !live.active)
    live.pad.window.orderOut(nil)
    print(
      "PASS: long pause, continuation, expiry without dispatch, soft stop, discarded stale final and fresh command"
    )
    live.setCloudListening(false)
    precondition(!live.cloudListening)
    print(
      "PASS: silent input, 48 kHz stereo to 16 kHz mono, two credential-free speech sockets, provisional text, stop and late results"
    )
  }

  static func mobileRoundTrip(_ server: URL) async throws {
    let key = "pilot-remote-test-" + UUID().uuidString
    let defaults = UserDefaults(suiteName: key)!
    defaults.set(true, forKey: PilotStore.cloudKey)
    var results = [String]()
    var remoteControl: LiveControl?
    var access = true
    let remote = RemotePilot(
      defaults: defaults, modelKey: key, endpoint: server, systemAccess: { access }
    ) { control, text in
      remoteControl = control
      results.append(text)
    }
    defer {
      remote.close()
      defaults.removePersistentDomain(forName: key)
      try? SecureStore.remove(key)
    }
    let channel = UUID()
    let other = UUID()
    let mode = Data(repeating: 1, count: 16)
    let turn = Data(repeating: 2, count: 16)
    var valid = true
    func request(_ code: UInt8, _ data: Data, _ peer: UUID? = nil) -> UInt8? {
      remote.handle(
        Data([code]) + data, channel: peer ?? channel, credential: nil, permission: { valid })?
        .first
    }
    precondition(remote.allowed && request(20, mode) == 26)
    remote.allow(false)
    precondition(!RemotePilot(defaults: defaults).allowed && request(20, mode) == 25)
    remote.allow(true)
    precondition(RemotePilot(defaults: defaults).allowed)
    access = false
    precondition(request(20, mode) == 25 && remote.owner == nil)
    access = true
    for bits in 0..<64 {
      let state = PilotSetupState(
        model: bits & 1 != 0, screen: bits & 2 != 0, input: bits & 4 != 0, paired: bits & 8 != 0,
        connected: bits & 16 != 0, audio: bits & 32 != 0)
      precondition(state.remaining == 6 - bits.nonzeroBitCount && state.ready == (bits == 63))
    }
    precondition(PilotSetupState.audioAuthorized(all: false, remembered: turn, current: turn))
    precondition(!PilotSetupState.audioAuthorized(all: true, remembered: turn, current: mode))
    precondition(!PilotSetupState.audioAuthorized(all: false, remembered: nil, current: mode))
    print(
      "PASS: Pilot defaults on, respects opt-out, requires system access, all prerequisites and remembered phone scope"
    )
    valid = false
    precondition(request(20, mode) == 4)
    valid = true
    precondition(request(20, mode) == 26)
    try SecureStore.save(
      PilotProfile(
        address: "http://127.0.0.1:1", model: "fixture-remote", key: "test", wire: .responses,
        stream: true), key)
    precondition(
      request(20, mode) == 21 && request(20, mode) == 21 && request(20, mode, other) == 27)
    _ = request(24, mode, other)
    precondition(remote.owner == channel && request(31, mode) == 32)
    precondition(remote.phase == "手机已连接")
    precondition(request(22, turn + mode) == 2)
    precondition(remote.phase == "正在听")
    print("PASS: phone wake shows connected badge before first hold, then listening")
    _ = request(3, turn)
    precondition(request(22, turn + mode) == 29 && request(31, mode) == 32)
    let second = Data(repeating: 3, count: 16)
    precondition(request(22, second + mode) == 2)
    for i in 0..<38 {
      let frame = second + Data([0, 0, 0, UInt8(i)]) + Data(repeating: i < 15 ? 40 : 0, count: 640)
      let ack = request(28, frame)
      precondition(ack == (i % 4 == 0 ? 9 : nil))
    }
    precondition(request(31, mode) == 33 && results.isEmpty)
    for _ in 0..<3 { _ = request(23, second + Data([0, 0, 0, 38])) }
    for _ in 0..<100 where results.isEmpty { try await Task.sleep(for: .milliseconds(20)) }
    precondition(results == ["点击星标。打开字幕。"])
    guard let control = remoteControl else { preconditionFailure() }
    precondition(control.cursor.visible)
    control.receive("打开字幕", final: true)
    precondition(control.cursor.working)
    try await Task.sleep(for: .milliseconds(1650))
    precondition(!control.active && control.cursor.visible && !control.cursor.working)
    control.pauseForRemoteSpeech()
    precondition(control.cursor.visible)
    _ = request(24, mode)
    precondition(!control.cursor.visible)
    print("PASS: remote cursor persists after speech and command completion, closes on disconnect")
    precondition(remote.owner == nil && request(31, mode) == 30)
    precondition(request(20, mode) == 21)
    access = false
    precondition(request(22, turn + mode) == 25 && remote.owner == nil)
    access = true
    precondition(request(20, mode) == 21)
    remote.allow(false)
    precondition(remote.owner == nil && request(20, mode) == 25)
    remote.allow(true)
    precondition(request(20, mode) == 21)
    valid = false
    remote.poll(channel)
    precondition(remote.owner == nil)
    print(
      "PASS: Pilot authorization, owner isolation, cancellation, repeated release, dispatch, exit and revoked permission"
    )
  }
}
