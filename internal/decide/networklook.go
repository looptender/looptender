package decide

type NetworkLook string

const (
	LookReached    NetworkLook = "reached"
	LookDown       NetworkLook = "down"
	LookCannotTell NetworkLook = "cannot_tell"
)

func JudgeNetworkLook(ok, timedOut bool, class ErrorClass, earlierLooks int) NetworkLook {
	if ok {
		return LookReached
	}
	if timedOut {
		if earlierLooks == 0 {
			return LookDown
		}
		return LookCannotTell
	}
	switch class {
	case ErrRateLimit, ErrOverloaded, ErrRestricted, ErrRefused:
		return LookReached
	case ErrNetwork:
		return LookDown
	}
	return LookCannotTell
}
