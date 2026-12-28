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

func WidestRestrictionCode(current string, others ...string) string {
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
