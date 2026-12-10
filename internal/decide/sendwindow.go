package decide

import "slices"

type SendWindowFacts struct {
	Generation uint64
	Target     string
	BaseSeq    int64
	Own        []int64
	Unmatched  int64
	Synced     bool
}

type SendWindowInput struct {
	Max, Used     int64
	Window        *SendWindowFacts
	OwnerKnown    bool
	Generation    uint64
	OwnerFollowed bool
	Target        string
	PersonKnown   bool
	PersonSeqs    []int64
	LogSeq        int64
}

type SendWindowAction string

const (
	SendWindowKeep   SendWindowAction = ""
	SendWindowRebase SendWindowAction = "rebase"
	SendWindowRenew  SendWindowAction = "renew"
)

const (
	SendWindowPersonMessage = "person_message"
	SendWindowTransfer      = "transfer"
	SendWindowResume        = "resume"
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
	case in.OwnerKnown && in.Generation > w.Generation && (w.Generation == 0 || in.OwnerFollowed):
		return SendWindowDecision{Action: SendWindowRebase}
	case in.OwnerKnown && in.Generation > w.Generation:
		return renewOrRebase(in, SendWindowTransfer)
	case !w.Synced:
		return SendWindowDecision{Action: SendWindowRebase}
	case in.Target != w.Target:
		return SendWindowDecision{Action: SendWindowRebase}
	case !in.PersonKnown:
		return SendWindowDecision{}
	case in.LogSeq < w.BaseSeq:
		return SendWindowDecision{Action: SendWindowRebase}
	case PersonMessagesSince(w, in.PersonSeqs) > w.Unmatched:
		return renewOrRebase(in, SendWindowPersonMessage)
	}
	return SendWindowDecision{}
}

func PersonMessagesSince(w *SendWindowFacts, seqs []int64) int64 {
	var n int64
	for _, s := range seqs {
		if s > w.BaseSeq && !slices.Contains(w.Own, s) {
			n++
		}
	}
	return n
}

func renewOrRebase(in SendWindowInput, cause string) SendWindowDecision {
	if in.Used <= 0 {
		return SendWindowDecision{Action: SendWindowRebase}
	}
	return SendWindowDecision{Action: SendWindowRenew, Cause: cause}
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
