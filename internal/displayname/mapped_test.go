package displayname

import "testing"

func TestAddressWithDottedTailIsHiddenWhole(t *testing.T) {
	for note, want := range map[string]string{
		"peer ::ffff:192.0.2.1 down":          "peer [hidden] down",
		"peer 64:ff9b::198.51.100.7.":         "peer [hidden].",
		"peer ::ffff:203.0.113.200:8080":      "peer [hidden]:8080",
		"peer 0:0:0:0:0:ffff:192.0.2.1 down":  "peer [hidden] down",
		"peer fe80::1 and 192.0.2.1 down":     "peer [hidden] and [hidden] down",
		"at 12:30:192.0.2.1 and 12:30:45 UTC": "at 12:30:[hidden] and 12:30:45 UTC",
	} {
		if got, _ := MaskIdentifiers(note); got != want {
			t.Errorf("%q: got %q, want %q", note, got, want)
		}
	}
}
