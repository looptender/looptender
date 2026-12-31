package adapter

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

const (
	NotACode    = state.NotACode
	CodeNotRead = "code not read"
)

var temporaryNames = map[string]bool{"connectionfailed": true, "httpconnectionfailed": true, "responsestreamconnectionfailed": true, "internalservererror": true, "servererror": true, "serveroverloaded": true}

var namesWithoutAClass = map[string]bool{"activeturnnotsteerable": true, "badrequest": true, "billing": true, "budgetexceeded": true, "contextwindowexceeded": true, "invalidrequest": true, "maxoutputtokens": true,
	"maxturns": true, "other": true, "responsetoomanyfailedattempts": true, "sandbox": true, "sandboxerror": true, "structuredoutputretries": true, "success": true, "threadrollbackfailed": true, "toomanyfailedattempts": true}

func Unfamiliar(status *int, category string, codes ...string) decide.UnfamiliarError {
	if status != nil && (*status >= http.StatusInternalServerError || *status == http.StatusRequestTimeout) {
		return decide.UnfamiliarError{}
	}
	for _, name := range append([]string{category}, codes...) {
		switch class := ClassifyCode(name); {
		case temporaryNames[squashed(name)], class == decide.ErrNetwork, class == decide.ErrOverloaded:
			return decide.UnfamiliarError{}
		}
	}
	out := decide.UnfamiliarError{Category: unfamiliarName(category)}
	for _, c := range codes {
		if out.Code == "" {
			out.Code = unfamiliarName(c)
		}
	}
	return out
}

func squashed(name string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(name)))
}

func unfamiliarName(raw string) string {
	name := strings.TrimSpace(raw)
	lower := strings.ToLower(name)
	if _, err := strconv.Atoi(name); name == "" || err == nil || codesThatSayNothing[lower] || namesWithoutAClass[squashed(name)] ||
		ClassifyCode(name) != decide.ErrUnknown || evidence.Code(name) != "unavailable" {
		return ""
	}
	if state.SanitizeShapeKey(name) != name {
		return NotACode
	}
	return name
}
