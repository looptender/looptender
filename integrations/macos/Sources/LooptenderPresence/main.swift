import Foundation
import LocalAuthentication
import LooptenderPresenceCore

struct LocalAuthenticationEvaluator: PresenceEvaluator {
    func evaluate(reason: String, timeout: TimeInterval) -> PresenceOutcome {
        let context = LAContext()
        context.touchIDAuthenticationAllowableReuseDuration = 0
        var error: NSError?
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else {
            return .unavailable
        }
        return PresenceCore.awaitEvaluation(
            timeout: timeout,
            start: { finish in
                context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, err in
                    if ok {
                        finish(.confirmed)
                    } else if let la = err as? LAError, [.userCancel, .appCancel, .systemCancel].contains(la.code) {
                        finish(.cancelled)
                    } else {
                        finish(.failed)
                    }
                }
            },
            invalidate: {
                context.invalidate()
            }
        )
    }
}

guard CommandLine.arguments.count == 1 else {
    exit(PresenceCore.exitCodeInvalidRequest)
}

var data = Data()
let limit = PresenceCore.maxRequestBytes + 1
while data.count < limit {
    guard let chunk = try? FileHandle.standardInput.read(upToCount: limit - data.count), !chunk.isEmpty else {
        break
    }
    data.append(chunk)
}

let (output, code) = PresenceCore.run(input: data, evaluator: LocalAuthenticationEvaluator())
if let output {
    FileHandle.standardOutput.write(output)
}
exit(code)
