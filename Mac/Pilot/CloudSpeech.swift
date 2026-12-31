import AVFoundation
import Foundation

// Pilot uses a separate, metered route without account or model credentials.
enum SpeechGateway {
  static let server = URL(string: "https://gateway.example.invalid")!
  static let client: URLSession = {
    let config = URLSessionConfiguration.ephemeral
    config.httpCookieStorage = nil
    config.urlCredentialStorage = nil
    config.urlCache = nil
    return URLSession(configuration: config, delegate: NoRedirects(), delegateQueue: nil)
  }()
  static func deviceToken(_ account: CloudAccount?) -> String? {
    guard let account, account.serviceHost == server.host, account.port == 443,
      account.token.rangeOfCharacter(from: .whitespacesAndNewlines.union(.controlCharacters)) == nil
    else { return nil }
    let parts = account.token.split(separator: ":", omittingEmptySubsequences: false)
    guard parts.count == 4, parts[0] == account.username, !parts[3].isEmpty else { return nil }
    let scope = parts[2].split(separator: ".", omittingEmptySubsequences: false)
    guard scope.count == 3, scope[0] == "dev", UUID(uuidString: String(scope[1])) != nil,
      !scope[2].isEmpty
    else { return nil }
    return account.token
  }
  static func validate(_ url: URL) throws {
    if url == server { return }
    #if PILOT_TEST
      if url.host == "127.0.0.1" && url.scheme == "http" { return }
    #endif
    throw LabError("语音服务地址无效。")
  }
}

final class SpeechPCM: @unchecked Sendable {
  private let converter: AVAudioConverter
  private let output: AVAudioFormat
  private let pipe: AsyncThrowingStream<Data, Error>.Continuation
  init(format: AVAudioFormat, pipe: AsyncThrowingStream<Data, Error>.Continuation) throws {
    guard
      let output = AVAudioFormat(
        commonFormat: .pcmFormatInt16, sampleRate: 16000, channels: 1, interleaved: false),
      let converter = AVAudioConverter(from: format, to: output)
    else { throw LabError("不能转换当前麦克风格式。") }
    // Voice processing puts the processed mic first. Never downmix additional
    // reference / raw channels into the recognizer.
    if format.channelCount > 1 { converter.channelMap = [0] }
    self.output = output
    self.converter = converter
    self.pipe = pipe
  }
  // Called only by the serial audio tap. No networking on the audio thread.
  func push(_ input: AVAudioPCMBuffer) {
    let n =
      AVAudioFrameCount(ceil(Double(input.frameLength) * 16000 / input.format.sampleRate)) + 64
    guard let out = AVAudioPCMBuffer(pcmFormat: output, frameCapacity: n) else { return }
    var fed = false
    var err: NSError?
    let status = converter.convert(to: out, error: &err) { _, flag in
      if fed {
        flag.pointee = .noDataNow
        return nil
      }
      fed = true
      flag.pointee = .haveData
      return input
    }
    guard status != .error, let pcm = out.int16ChannelData?.pointee else {
      pipe.finish(throwing: LabError("麦克风音频转换失败。"))
      return
    }
    guard out.frameLength > 0 else { return }
    if case .dropped = pipe.yield(Data(bytes: pcm, count: Int(out.frameLength) * 2)) {
      pipe.finish(throwing: LabError("语音发送积压，已停止。请检查网络。"))
    }
  }
}

// 20 ms chunks. Keep a short lead-in so the first consonant is not clipped.
// Each phrase uses a distinct socket. The gateway text is cumulative within it.
struct SpeechBoundary {
  private var lead = Data()
  private var loud = 0, quiet = 0, total = 0
  private var noise = 48.0
  private var peak = 0.0
  var tooLong: Bool { total >= 85 * 32000 }
  mutating func accept(_ piece: Data) -> (pcm: Data, end: Bool)? {
    let level = piece.withUnsafeBytes { bytes -> Double in
      var power = 0.0
      for i in stride(from: 0, to: bytes.count, by: 2) {
        let sample = Double(bytes.loadUnaligned(fromByteOffset: i, as: Int16.self))
        power += sample * sample
      }
      return sqrt(power / Double(bytes.count / 2))
    }
    // A fan or speaker can keep the room above the start threshold even
    // after speech stops. Measure the drop relative to the recent voice.
    peak = max(peak * 0.99, level)
    let floor = min(900, max(95, noise * 2.5))
    let speech = level > (total == 0 ? floor : max(floor, min(1200, peak * 0.12)))
    var chunk = piece
    if total == 0 {
      lead.append(piece)
      if lead.count > 10240 { lead.removeFirst(lead.count - 10240) }
      loud = speech ? loud + 1 : 0
      if !speech { noise = noise * 0.95 + level * 0.05 }
      guard loud >= 3 else { return nil }
      chunk = lead
      lead = Data()
    }
    total += chunk.count
    quiet = speech ? 0 : quiet + 1
    return (chunk, quiet >= 23)
  }
}

// The gateway sends cumulative text. Sentence endpoints freeze a prefix,
// not a user turn. Only the terminal frame can finalize the whole clip.
struct SpeechTranscript {
  private var committed = ""
  mutating func consume(_ text: String, sentenceEnd: Bool, done: Bool) throws -> String {
    guard text.hasPrefix(committed) else { throw LabError("听写结果已变化，请重新说这句话。") }
    let tail = Command.trim(String(text.dropFirst(committed.count)))
    if sentenceEnd || done { committed = text }
    return Command.stopPhrase(tail) ? tail : text
  }
}

@MainActor final class CloudSpeech {
  private var worker: Task<Void, Never>?
  private var socket: URLSessionWebSocketTask?
  private var pipe: AsyncThrowingStream<Data, Error>.Continuation?
  private var generation = UUID()
  func stop() {
    generation = UUID()
    pipe?.finish()
    pipe = nil
    worker?.cancel()
    worker = nil
    socket?.cancel(with: .goingAway, reason: nil)
    socket = nil
  }
  // Already mono, 16 kHz, signed little-endian PCM. Releasing the phone
  // button explicitly flushes exactly one turn. A disconnect calls stop().
  func pushPacket(_ data: Data) -> Bool {
    guard let pipe, data.count == 640 || data.isEmpty else { return false }
    if case .enqueued = pipe.yield(data) { return true }
    return false
  }
  func start(
    format: AVAudioFormat, pushToTalk: Bool = false, deviceToken: String? = nil,
    server: URL = SpeechGateway.server,
    began: @escaping () -> Void = {}, phase: @escaping (String) -> Void = { _ in },
    committed: @escaping (String) -> Void = { _ in },
    words: @escaping (String, Bool) -> Void, failed: @escaping (String) -> Void
  ) throws -> SpeechPCM {
    stop()
    let id = generation
    try SpeechGateway.validate(server)
    guard var url = URLComponents(url: server, resolvingAgainstBaseURL: false)
    else { throw LabError("语音地址无效。") }
    url.scheme = url.scheme == "https" ? "wss" : "ws"
    url.path = "/v1/pilot/speech/live"
    guard let endpoint = url.url else { throw LabError("语音地址无效。") }
    var request = URLRequest(url: endpoint, timeoutInterval: 12)
    if let deviceToken {
      guard server == SpeechGateway.server else { throw LabError("语音地址无效。") }
      request.setValue("Bearer " + deviceToken, forHTTPHeaderField: "Authorization")
    }
    let (audio, sink) = AsyncThrowingStream<Data, Error>.makeStream(
      bufferingPolicy: .bufferingOldest(180))
    let pcm = try SpeechPCM(format: format, pipe: sink)
    pipe = sink
    worker = Task { [weak self] in
      guard let self else { return }
      defer { if self.generation == id { self.stop() } }
      var input = audio.makeAsyncIterator()
      var queued = Data()
      do {
        while !Task.isCancelled && self.generation == id {
          var boundary = SpeechBoundary()
          var idleFrames = 0
          var released = false
          var output = Data()
          var receive: Task<String, Error>?
          defer { receive?.cancel() }
          while true {
            try Task.checkCancellation()
            if queued.count < 640 {
              guard let piece = try await input.next() else { return }
              if pushToTalk && piece.isEmpty {
                guard socket != nil else {
                  failed("没听清，请重新按住说话")
                  return
                }
                released = true
              } else {
                queued.append(piece)
                continue
              }
            }
            let packet = Data(queued.prefix(640))
            queued.removeFirst(packet.count)
            let payload = pushToTalk ? (pcm: packet, end: released) : boundary.accept(packet)
            guard let piece = payload else {
              idleFrames += 1
              if idleFrames == 250 { phase("未检测到说话声") }
              continue
            }
            if boundary.tooLong {
              throw LabError("这段声音持续过长，已停止。请在安静环境分句重试。")
            }
            if socket == nil {
              let ws = SpeechGateway.client.webSocketTask(with: request)
              ws.maximumMessageSize = 128 * 1024
              socket = ws
              began()
              phase("正在实时转写")
              ws.resume()
              receive = Task {
                struct Update: Decodable {
                  let text: String
                  let done: Bool
                  let sentenceEnd: Bool?
                  let error: String?
                }
                var transcript = SpeechTranscript()
                do {
                  while true {
                    let m = try await ws.receive()
                    try Task.checkCancellation()
                    guard self.generation == id, self.socket === ws, case .string(let raw) = m
                    else { throw CancellationError() }
                    let update = try JSONDecoder().decode(Update.self, from: Data(raw.utf8))
                    if let error = update.error, !error.isEmpty {
                      failed(error)
                      throw CancellationError()
                    }
                    let confirmed = update.sentenceEnd == true
                    let next = try transcript.consume(
                      update.text, sentenceEnd: confirmed, done: update.done)
                    if update.done { return next }
                    guard !Command.trim(next).isEmpty else { continue }
                    words(next, false)
                    if confirmed { committed(next) }
                  }
                } catch {
                  ws.cancel(with: .goingAway, reason: nil)
                  if self.generation == id && !Task.isCancelled {
                    self.pipe?.finish(throwing: error)
                  }
                  throw error
                }
              }
            }
            guard let ws = socket, generation == id else { return }
            output.append(piece.pcm)
            // Send 40 ms at a time; do not wait for the user to pause.
            while output.count >= 1280 {
              try await ws.send(.data(Data(output.prefix(1280))))
              output.removeFirst(1280)
            }
            if piece.end {
              if !output.isEmpty { try await ws.send(.data(output)) }
              phase("正在合并语音")
              try await ws.send(.string("finish"))
              break
            }
          }
          guard let ws = socket, let receiver = receive else { return }
          let deadline = Task {
            try await Task.sleep(for: .seconds(9))
            ws.cancel(with: .goingAway, reason: nil)
          }
          defer { deadline.cancel() }
          let text = try await receiver.value
          guard generation == id, !Task.isCancelled else { return }
          ws.cancel(with: .normalClosure, reason: nil)
          socket = nil
          let hasTail = !Command.trim(text).isEmpty
          phase(hasTail ? "正在听" : "没听清，请再说一次")
          words(text, true)
          if pushToTalk { return }
        }
      } catch {
        guard generation == id, !Task.isCancelled else { return }
        let status = (socket?.response as? HTTPURLResponse)?.statusCode
        let message: String
        switch status {
        case 429: message = "云端听写使用较多，请稍后再试或切换到本机听写。"
        case 401, 403: message = "手机绑定已失效，请检查绑定状态或切换到本机听写。"
        case 404, 503: message = "免登录听写暂不可用，请切换到本机听写。"
        default: message = "云端语音中断，请检查网络或切换到本机听写。"
        }
        failed((error as? LabError)?.message ?? message)
      }
    }
    return pcm
  }
}
