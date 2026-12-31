package decide

import (
	"strings"

	"github.com/looptender/looptender/internal/evidence"
)

type HoldScope string

const (
	HoldNone     HoldScope = ""
	HoldAccount  HoldScope = "account"
	HoldProvider HoldScope = "provider"
)

const (
	AccountHeldReason            = "account held: the provider refused it for a plan or billing reason"
	AccountHoldsUnreadableReason = "account-holds.json could not be read, so nothing is sent to the session; inspect or fix it from a terminal, then resume"
)

const accountOnHold = "account_on_hold"

func DeclinedCode(code string) ErrorClass {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "403", "restricted", "permission_denied", "permission_error", "forbidden", "oauth_org_not_allowed", "account_on_hold", "billing_error":
		return ErrRestricted
	case "refused", "refusal", "policy", "cyberpolicy", "misalignmentpolicyviolation":
		return ErrRefused
	}
	return ""
}

func planOrBillingCode(code string) bool { return code == "billing_error" }

func PlanOrBillingRefusal(d evidence.Detail) bool {
	d = evidence.Clean(d)
	if d.Source == "custom_result" || !planOrBillingCode(d.Code) {
		return false
	}
	if d.HTTPStatus != nil && *d.HTTPStatus == 403 {
		return false
	}
	return planOrBillingCode(d.Category) || DeclinedCode(d.Category) == ""
}

func RestrictionScope(class ErrorClass, d evidence.Detail, accountStated bool) HoldScope {
	switch {
	case class != ErrRestricted:
		return HoldNone
	case accountStated && PlanOrBillingRefusal(d):
		return HoldAccount
	}
	return HoldProvider
}

type NarrowVerdict string

const (
	NarrowAllowed         NarrowVerdict = "allowed"
	NarrowNoAccount       NarrowVerdict = "no_account"
	NarrowSeveralAccounts NarrowVerdict = "several_accounts"
	NarrowRealRestriction NarrowVerdict = "real_restriction"
)

func NarrowRestriction(d evidence.Detail, accountStated, severalRefused bool) NarrowVerdict {
	switch {
	case realRestriction(evidence.Clean(d)):
		return NarrowRealRestriction
	case severalRefused:
		return NarrowSeveralAccounts
	case !accountStated:
		return NarrowNoAccount
	}
	return NarrowAllowed
}

func realRestriction(d evidence.Detail) bool {
	return d.Code == accountOnHold || d.Category == accountOnHold || DeclinedCode(d.Code) == ErrRefused || DeclinedCode(d.Category) == ErrRefused
}

func WiderRestriction(current, next evidence.Detail) bool {
	return restrictionWidth(next) > restrictionWidth(current)
}

func restrictionWidth(d evidence.Detail) int {
	switch {
	case realRestriction(evidence.Clean(d)):
		return 2
	case PlanOrBillingRefusal(d):
		return 0
	}
	return 1
}

func WidestRestrictionCode(current string, others ...string) string {
	for _, code := range others {
		if evidence.Code(code) == accountOnHold {
			return code
		}
	}
	if !planOrBillingCode(evidence.Code(current)) {
		return current
	}
	for _, code := range others {
		if DeclinedCode(code) == ErrRestricted && !planOrBillingCode(evidence.Code(code)) && evidence.Code(code) != "unavailable" {
			return code
		}
	}
	return current
}
