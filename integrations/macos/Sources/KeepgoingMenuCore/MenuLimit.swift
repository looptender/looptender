import Foundation

public enum MenuLimit {
    public static let word = "--opened-for-agent"
    public static let marker = "LOOPTENDER_MENU_ORIGIN"
    public static let markerValue = "agent-request"
    public static let firstLine = "Opened at an agent's request · limited"
    public static let liftHint = "Quit and open Looptender yourself for full controls"
    public static let agentMarkers = ["BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"]

    public static var active = false

    public static func limited(arguments: [String], environment: [String: String]) -> Bool {
        arguments.contains(word) || environment[marker] != nil || agentMarkers.contains { environment[$0]?.isEmpty == false }
    }

    public static func mark(_ environment: [String: String], limited: Bool) -> [String: String] {
        guard limited else { return environment }
        var marked = environment
        marked[marker] = markerValue
        return marked
    }
}
