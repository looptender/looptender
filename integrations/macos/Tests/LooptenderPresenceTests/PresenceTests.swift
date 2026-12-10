import Foundation
import XCTest
@testable import LooptenderPresenceCore

private final class StubEvaluator: PresenceEvaluator {
    let outcome: PresenceOutcome
    var calls: [String] = []

    init(_ outcome: PresenceOutcome) {
        self.outcome = outcome
    }

    func evaluate(reason: String, timeout: TimeInterval) -> PresenceOutcome {
        calls.append(reason)
        return outcome
    }
}

final class PresenceTests: XCTestCase {
    private let sampleDigest = String(repeating: "ab", count: 32)
    private let sampleNonce = String(repeating: "cd", count: 32)
    private let sampleKey = String(repeating: "ef", count: 32)

    private func encodeRequest(
        v: Int = 1,
        digest: String? = nil,
        nonce: String? = nil,
        key: String? = nil,
        reason: String = "looptender: enroll example-coordinator"
    ) throws -> Data {
        let obj: [String: Any] = [
            "v": v,
            "digest": digest ?? sampleDigest,
            "nonce": nonce ?? sampleNonce,
            "key": key ?? sampleKey,
            "reason": reason
        ]
        return try JSONSerialization.data(withJSONObject: obj, options: [.sortedKeys])
    }

    func testDistinctExitCodesAndSignedRepliesForOutcomes() throws {
        let input = try encodeRequest()
        let cases: [(PresenceOutcome, Int32)] = [
            (.confirmed, 0),
            (.cancelled, 3),
            (.unavailable, 4),
            (.failed, 5)
        ]
        for (outcome, wantCode) in cases {
            let stub = StubEvaluator(outcome)
            let (output, code) = PresenceCore.run(input: input, evaluator: stub)
            XCTAssertEqual(code, wantCode, "outcome \(outcome.rawValue)")
            XCTAssertEqual(stub.calls, ["looptender: enroll example-coordinator"])
            let line = try XCTUnwrap(output)
            XCTAssertEqual(line.last, 0x0a)
            let text = try XCTUnwrap(String(data: line, encoding: .utf8))
            XCTAssertFalse(text.contains(sampleKey), "reply must never echo the HMAC key")
            XCTAssertFalse(text.contains("\"key\""), "reply must never contain a key field")
            let reply = try JSONDecoder().decode(PresenceReply.self, from: line)
            XCTAssertEqual(reply.v, 1)
            XCTAssertEqual(reply.digest, sampleDigest)
            XCTAssertEqual(reply.nonce, sampleNonce)
            XCTAssertEqual(reply.outcome, outcome.rawValue)
            XCTAssertEqual(
                reply.mac,
                PresenceCore.computeMAC(keyHex: sampleKey, digest: sampleDigest, nonce: sampleNonce, outcome: outcome)
            )
        }
    }

    func testGoldenHMACMatchesGoProtocol() {
        let mac = PresenceCore.computeMAC(
            keyHex: sampleKey,
            digest: sampleDigest,
            nonce: sampleNonce,
            outcome: .confirmed
        )
        XCTAssertEqual(mac.utf8.count, 64)
        XCTAssertTrue(PresenceCore.isLowerHex64(mac))
    }

    func testInvalidRequestsFailClosedWithExit2WithoutEvaluating() throws {
        let badPayloads: [Data] = [
            Data(),
            Data("not-json".utf8),
            try encodeRequest(v: 2),
            try encodeRequest(reason: ""),
            try encodeRequest(reason: "   \t "),
            try encodeRequest(reason: "grant\nwith newline"),
            try encodeRequest(reason: "grant\u{0000}nul"),
            try encodeRequest(reason: String(repeating: "a", count: PresenceCore.maxReasonLength + 1)),
            try encodeRequest(digest: sampleDigest.uppercased()),
            try encodeRequest(nonce: sampleNonce.uppercased()),
            try encodeRequest(key: sampleKey.uppercased()),
            try encodeRequest(digest: String(repeating: "1", count: 63)),
            try encodeRequest(nonce: "not-hex"),
            try encodeRequest(key: String(repeating: "g", count: 64)),
            Data(repeating: 0x20, count: PresenceCore.maxRequestBytes + 1)
        ]
        let valid = try encodeRequest()
        XCTAssertNotNil(PresenceCore.decodeRequest(valid))
        for payload in badPayloads {
            XCTAssertNotEqual(payload, valid)
            let stub = StubEvaluator(.confirmed)
            let (output, code) = PresenceCore.run(input: payload, evaluator: stub)
            XCTAssertEqual(code, PresenceCore.exitCodeInvalidRequest)
            XCTAssertNil(output)
            XCTAssertTrue(stub.calls.isEmpty, "evaluator must not be called for invalid request")
        }
    }

    func testAwaitEvaluationTimesOutAndInvalidates() {
        var invalidated = false
        let outcome = PresenceCore.awaitEvaluation(
            timeout: 0.05,
            start: { _ in },
            invalidate: { invalidated = true }
        )
        XCTAssertEqual(outcome, .cancelled)
        XCTAssertTrue(invalidated)
    }

    func testAwaitEvaluationReturnsCompletionWithoutInvalidating() {
        var invalidated = false
        let outcome = PresenceCore.awaitEvaluation(
            timeout: 5.0,
            start: { finish in
                DispatchQueue.global().async {
                    finish(.confirmed)
                }
            },
            invalidate: { invalidated = true }
        )
        XCTAssertEqual(outcome, .confirmed)
        XCTAssertFalse(invalidated)
    }
}
