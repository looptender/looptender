package nativelane

import "fmt"

var HandoffFields = []string{"assignment", "assignmentRevision", "declaredBy", "declaredAt", "outcome", "availability", "blocker", "evidenceRefs", "remainingRefs", "dependencyRefs", "nextOwner", "successorRef"}

var requiredHandoffFields = []string{"assignment", "assignmentRevision", "declaredBy", "declaredAt", "outcome", "availability", "blocker", "evidenceRefs"}

func HandoffInstructions(id string) string {
	return handoffInstructions(id, "the file named in $LOOPTENDER_LANE_HANDOFF", `Check it before you finish: looptender assignment handoff --draft --file "$LOOPTENDER_LANE_HANDOFF"`)
}

func handoffInstructions(id, destination, check string) string {
	return fmt.Sprintf(`

---
Looptender lane handoff. When your work ends, write one JSON object to %[2]s, with only these fields:

{"assignment":%[1]q,"assignmentRevision":1,"declaredBy":%[1]q,"declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["a pull request URL, commit or file"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}

- declaredBy must be %[1]q. declaredAt is the current UTC time and may not be in the future.
- outcome is complete, unfinished, waiting or superseded. complete: blocker none and remainingRefs empty. unfinished: remainingRefs and nextOwner. waiting: remainingRefs, dependencyRefs, nextOwner, and blocker person or dependency. superseded: remainingRefs, nextOwner and successorRef.
- availability is available, busy or waiting. evidenceRefs needs at least one entry.
- %[3]s
- Anything else, such as a summary, run links or what you could not verify, goes in report.md in the same directory. Any other field makes the handoff invalid, and the lane is recorded as no_handoff.

Stop only processes you started, by their recorded process or task ID; never by name or pattern.
`, id, destination, check)
}
