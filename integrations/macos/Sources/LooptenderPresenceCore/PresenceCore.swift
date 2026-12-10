import CryptoKit
import Foundation

public enum PresenceOutcome: String, Equatable, Sendable {
    case confirmed
    case cancelled
    case unavailable
    case failed

    public var exitCode: Int32 {
        switch self {
        case .confirmed:
            return 0
        case .cancelled:
            return 3
        case .unavailable:
            return 4
        case .failed:
            return 5
        }
    }
}

public struct PresenceRequest: Decodable, Equatable, Sendable {
    public let v: Int
    public let digest: String
    public let nonce: String
    public let key: String
    public let reason: String

    public init(v: Int, digest: String, nonce: String, key: String, reason: String) {
        self.v = v
        self.digest = digest
        self.nonce = nonce
        self.key = key
        self.reason = reason
    }
}

public struct PresenceReply: Codable, Equatable, Sendable {
    public let v: Int
    public let digest: String
    public let nonce: String
    public let outcome: String
    public let mac: String

    public init(v: Int, digest: String, nonce: String, outcome: String, mac: String) {
        self.v = v
        self.digest = digest
        self.nonce = nonce
        self.outcome = outcome
        self.mac = mac
    }
}

public protocol PresenceEvaluator {
    func evaluate(reason: String, timeout: TimeInterval) -> PresenceOutcome
}

private final class OutcomeBox: @unchecked Sendable {
    private let lock = NSLock()
    private var settled = false
    private var value: PresenceOutcome = .failed

    func complete(_ outcome: PresenceOutcome) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if settled {
            return false
        }
        settled = true
        value = outcome
        return true
    }

    func outcome() -> PresenceOutcome {
        lock.lock()
        defer { lock.unlock() }
        return value
    }
}

public enum PresenceCore {
    public static let protocolName = "looptender-presence-v1"
    public static let maxRequestBytes = 8192
    public static let maxReasonLength = 512
    public static let defaultTimeoutSeconds: TimeInterval = 120
    public static let exitCodeInternalError: Int32 = 1
    public static let exitCodeInvalidRequest: Int32 = 2

    public static func isLowerHex64(_ s: String) -> Bool {
        s.utf8.count == 64 && s.utf8.allSatisfy { (0x30...0x39).contains($0) || (0x61...0x66).contains($0) }
    }

    public static func decodeHex(_ hex: String) -> Data {
        var out = Data(capacity: hex.utf8.count / 2)
        var high: UInt8 = 0
        for (i, c) in hex.utf8.enumerated() {
            let v: UInt8 = c <= 0x39 ? c - 0x30 : c - 0x61 + 10
            if i % 2 == 0 {
                high = v << 4
            } else {
                out.append(high | v)
            }
        }
        return out
    }

    public static func decodeRequest(_ data: Data) -> PresenceRequest? {
        guard data.count <= maxRequestBytes,
              let req = try? JSONDecoder().decode(PresenceRequest.self, from: data) else {
            return nil
        }
        guard req.v == 1,
              isLowerHex64(req.digest),
              isLowerHex64(req.nonce),
              isLowerHex64(req.key),
              !req.reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              req.reason.count <= maxReasonLength,
              !req.reason.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else {
            return nil
        }
        return req
    }

    public static func computeMAC(keyHex: String, digest: String, nonce: String, outcome: PresenceOutcome) -> String {
        let message = Data("\(protocolName)\n\(digest)\n\(nonce)\n\(outcome.rawValue)".utf8)
        let code = HMAC<SHA256>.authenticationCode(for: message, using: SymmetricKey(data: decodeHex(keyHex)))
        return code.map { String(format: "%02x", $0) }.joined()
    }

    public static func awaitEvaluation(
        timeout: TimeInterval,
        start: (@escaping @Sendable (PresenceOutcome) -> Void) -> Void,
        invalidate: () -> Void
    ) -> PresenceOutcome {
        let box = OutcomeBox()
        let done = DispatchSemaphore(value: 0)
        start { outcome in
            if box.complete(outcome) {
                done.signal()
            }
        }
        let clamped = max(0, timeout)
        if done.wait(timeout: .now() + clamped) == .timedOut {
            if box.complete(.cancelled) {
                invalidate()
            }
        }
        return box.outcome()
    }

    public static func run(
        input: Data,
        evaluator: PresenceEvaluator,
        timeout: TimeInterval = defaultTimeoutSeconds
    ) -> (output: Data?, exitCode: Int32) {
        guard let req = decodeRequest(input) else {
            return (nil, exitCodeInvalidRequest)
        }
        let outcome = evaluator.evaluate(reason: req.reason, timeout: timeout)
        let mac = computeMAC(keyHex: req.key, digest: req.digest, nonce: req.nonce, outcome: outcome)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        guard var line = try? encoder.encode(
            PresenceReply(v: 1, digest: req.digest, nonce: req.nonce, outcome: outcome.rawValue, mac: mac)
        ) else {
            return (nil, exitCodeInternalError)
        }
        line.append(0x0a)
        return (line, outcome.exitCode)
    }
}
