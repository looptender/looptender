package decide

type DirectChildren struct {
	Complete bool
	States   map[string]ChildState
}
type ChildState struct {
	Execution          string
	PendingInteraction bool
}
