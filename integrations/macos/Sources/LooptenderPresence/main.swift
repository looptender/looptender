// looptender-presence asks macOS for the device owner's presence (Touch ID,
// or the login password where Touch ID is unavailable) on behalf of a
// looptender process that is granting a local claim. It is not a
// general-purpose tool: it reads exactly one request on standard input and
// writes exactly one reply on standard output, then exits.
//
// Protocol looptender-presence-v1 (cmd/looptender/presence_helper.go):
//
//   request: {"v":1,"digest":"<64 hex>","nonce":"<64 hex>","key":"<64 hex>","reason":"<text>"}
//   reply:   {"v":1,"digest":"...","nonce":"...","outcome":"confirmed|cancelled|failed|unavailable","mac":"<64 hex>"}
//
// mac is HMAC-SHA256 under the request's one-time key over
// "looptender-presence-v1\n" + digest + "\n" + nonce + "\n" + outcome. The
// caller verifies this process's code signature before it sends the key,
// so a reply that verifies came from this program answering that request.
// A malformed request exits with status 2 and writes nothing, and nothing is
// asked of the person.

import CryptoKit
import Foundation
import LocalAuthentication

let protocolName = "looptender-presence-v1"
let maxRequest = 8192
let maxReason = 512

struct Request: Decodable {
    let v: Int
    let digest: String
    let nonce: String
    let key: String
    let reason: String
}

struct Reply: Encodable {
    let v: Int
    let digest: String
    let nonce: String
    let outcome: String
    let mac: String
}

func isLowerHex64(_ s: String) -> Bool {
    s.utf8.count == 64 && s.utf8.allSatisfy { (0x30...0x39).contains($0) || (0x61...0x66).contains($0) }
}

func bytes(hex: String) -> Data {
    var out = Data(capacity: hex.utf8.count / 2)
    var high: UInt8 = 0
    for (i, c) in hex.utf8.enumerated() {
        let v: UInt8 = c <= 0x39 ? c - 0x30 : c - 0x61 + 10
        if i % 2 == 0 { high = v << 4 } else { out.append(high | v) }
    }
    return out
}

func readRequest() -> Request? {
    var data = Data()
    while data.count <= maxRequest {
        guard let chunk = try? FileHandle.standardInput.read(upToCount: maxRequest + 1 - data.count), !chunk.isEmpty else { break }
        data.append(chunk)
    }
    guard data.count <= maxRequest, let req = try? JSONDecoder().decode(Request.self, from: data) else { return nil }
    guard req.v == 1, isLowerHex64(req.digest), isLowerHex64(req.nonce), isLowerHex64(req.key),
          !req.reason.isEmpty, req.reason.count <= maxReason,
          !req.reason.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else { return nil }
    return req
}

func ask(_ reason: String) -> String {
    let context = LAContext()
    context.touchIDAuthenticationAllowableReuseDuration = 0 // never reuse an earlier unlock
    var error: NSError?
    guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else { return "unavailable" }
    var outcome = "failed"
    let done = DispatchSemaphore(value: 0)
    context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, err in
        if ok {
            outcome = "confirmed"
        } else if let la = err as? LAError, [.userCancel, .appCancel, .systemCancel].contains(la.code) {
            outcome = "cancelled"
        }
        done.signal()
    }
    done.wait()
    return outcome
}

guard let req = readRequest() else { exit(2) }
let outcome = ask(req.reason)
let message = Data("\(protocolName)\n\(req.digest)\n\(req.nonce)\n\(outcome)".utf8)
let code = HMAC<SHA256>.authenticationCode(for: message, using: SymmetricKey(data: bytes(hex: req.key)))
let mac = code.map { String(format: "%02x", $0) }.joined()
let encoder = JSONEncoder()
encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
guard var line = try? encoder.encode(Reply(v: 1, digest: req.digest, nonce: req.nonce, outcome: outcome, mac: mac)) else { exit(1) }
line.append(0x0a)
FileHandle.standardOutput.write(line)
exit(0)
