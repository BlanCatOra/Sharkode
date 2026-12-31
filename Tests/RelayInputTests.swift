import XCTest
@MainActor
final class RelayInputTests: XCTestCase {
    func testRelayInputDeadline() async throws {
        for receipt in [true, false] {
            var closes = 0
            let q = RelayInputQueue { closes += 1 }
            let start = ContinuousClock.now
            do {
                try await q.send(UUID(), awaitReceipt: receipt, timeout: .milliseconds(80)) {
                    try await Task.sleep(for: .seconds(5))
                }
                XCTFail("stalled send succeeded")
            } catch { XCTAssertTrue(error is LinkError) }
            XCTAssertLessThan(start.duration(to: .now), .seconds(2))
            XCTAssertEqual(closes, 1)
        }
    }

    func testRelayInputFailureAndCancel() async throws {
        var closes = 0
        let q = RelayInputQueue { closes += 1 }
        let id = UUID()
        var sent = false
        let first = Task { try await q.send(id, awaitReceipt: true) { sent = true } }
        while !sent { await Task.yield() }
        do {
            try await q.send(UUID(), awaitReceipt: true) { throw URLError(.networkConnectionLost) }
            XCTFail("accepted a failed write")
        } catch { XCTAssertTrue(error is URLError) }
        do { try await first.value; XCTFail("orphan receipt") }
        catch { XCTAssertTrue(error is URLError) }
        q.finish(id)
        XCTAssertEqual(closes, 1)

        let second = RelayInputQueue { closes += 1 }
        sent = false
        let cancelled = Task { try await second.send(id, awaitReceipt: true) { sent = true } }
        while !sent { await Task.yield() }
        cancelled.cancel()
        do { try await cancelled.value; XCTFail("ignored cancellation") }
        catch { XCTAssertTrue(error is CancellationError) }
        second.finish(id)
        let next = UUID()
        try await second.send(next, awaitReceipt: true) { second.finish(next) }
        try await second.send(UUID(), awaitReceipt: false) {}
        XCTAssertEqual(closes, 1)
    }

}
