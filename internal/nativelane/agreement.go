package nativelane

import (
	"strings"

	"github.com/looptender/looptender/internal/prompt"
)

func withAgreement(brief string, a prompt.WorkingAgreement) string {
	text := a.LaneText(brief)
	if text == "" {
		return brief
	}
	return strings.TrimRight(brief, "\n") + "\n\n" + text
}
