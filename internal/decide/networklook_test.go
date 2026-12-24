package decide

import "testing"

func TestJudgeNetworkLook(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ok       bool
		timedOut bool
		class    ErrorClass
		first    NetworkLook
		later    NetworkLook
	}{
		{"passes", true, false, "", LookReached, LookReached},
		{"rate limit", false, false, ErrRateLimit, LookReached, LookReached},
		{"overloaded", false, false, ErrOverloaded, LookReached, LookReached},
		{"restricted", false, false, ErrRestricted, LookReached, LookReached},
		{"refused", false, false, ErrRefused, LookReached, LookReached},
		{"network", false, false, ErrNetwork, LookDown, LookDown},
		{"timeout", false, true, ErrUnknown, LookDown, LookCannotTell},
		{"timeout that names the network", false, true, ErrNetwork, LookDown, LookCannotTell},
		{"auth", false, false, ErrAuth, LookCannotTell, LookCannotTell},
		{"unknown", false, false, ErrUnknown, LookCannotTell, LookCannotTell},
		{"spend", false, false, ErrSpend, LookCannotTell, LookCannotTell},
		{"none", false, false, ErrNone, LookCannotTell, LookCannotTell},
		{"empty", false, false, "", LookCannotTell, LookCannotTell},
		{"a class added later", false, false, "example_new_class", LookCannotTell, LookCannotTell},
	} {
		for looks, want := range []NetworkLook{tc.first, tc.later, tc.later} {
			if got := JudgeNetworkLook(tc.ok, tc.timedOut, tc.class, looks); got != want {
				t.Errorf("%s after %d looks: %s, want %s", tc.name, looks, got, want)
			}
		}
	}
}
