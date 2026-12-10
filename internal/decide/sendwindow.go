package decide

type SendWindowFacts struct {
	Generation uint64
}

type SendWindowInput struct {
	Max, Used     int64
	Window        *SendWindowFacts
	OwnerKnown    bool
	Generation    uint64
	OwnerFollowed bool
}

type SendWindowAction string

const (
	SendWindowKeep   SendWindowAction = ""
	SendWindowRebase SendWindowAction = "rebase"
	SendWindowRenew  SendWindowAction = "renew"
)

const (
	SendWindowTransfer = "transfer"
	SendWindowResume   = "resume"
)

type SendWindowDecision struct {
	Action SendWindowAction
	Cause  string
}

func DecideSendWindow(in SendWindowInput) SendWindowDecision {
	w := in.Window
	switch {
	case in.Max <= 0:
		return SendWindowDecision{}
	case w == nil:
		return SendWindowDecision{Action: SendWindowRebase}
	case !in.OwnerKnown || in.Generation <= w.Generation:
		return SendWindowDecision{}
	case w.Generation == 0 || in.OwnerFollowed || in.Used <= 0:
		return SendWindowDecision{Action: SendWindowRebase}
	}
	return SendWindowDecision{Action: SendWindowRenew, Cause: SendWindowTransfer}
}

func SendReserve(limit int64) int64 {
	if limit <= 0 {
		return 0
	}
	return max(1, (limit+9)/10)
}

func SendsNearCap(limit, used int64) bool {
	return limit > 0 && limit-used <= SendReserve(limit)
}
