package remote

type Need int

const (
	NeedLocal Need = iota
	NeedSession
	NeedPasskey
	NeedRefused
)

func (n Need) String() string {
	switch n {
	case NeedSession:
		return "session"
	case NeedPasskey:
		return "passkey"
	case NeedRefused:
		return "refused"
	default:
		return "local"
	}
}

var actionNeeds = map[string]Need{
	"view":            NeedSession,
	"pause":           NeedSession,
	"stop":            NeedSession,
	"handoff-reject":  NeedSession,
	"device-revoke":   NeedSession,
	"sign-out":        NeedSession,
	"work-deny":       NeedSession,
	"work-interrupt":  NeedSession,
	"resume":          NeedPasskey,
	"handoff-accept":  NeedPasskey,
	"answer":          NeedPasskey,
	"work-approve":    NeedPasskey,
	"work-reply":      NeedPasskey,
	"work-queue":      NeedPasskey,
	"work-checkpoint": NeedPasskey,
	"enroll":          NeedRefused,
	"advance":         NeedRefused,
	"re-enroll":       NeedRefused,
	"grant":           NeedRefused,
}

func NeedFor(action string) Need {
	if n, ok := actionNeeds[action]; ok {
		return n
	}
	return NeedLocal
}
