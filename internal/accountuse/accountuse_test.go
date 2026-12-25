package accountuse

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testpath"
)

func testSalt() string {
	sum := sha256.Sum256([]byte("example-catalog-salt"))
	return hex.EncodeToString(sum[:])
}

func testID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:16])
}

func testCatalog(entries ...accounts.Entry) accounts.File {
	return accounts.File{
		SchemaVersion: 1,
		Salt:          testSalt(),
		Entries:       entries,
	}
}

func testEntry(idSeed, label, provider, mode, dir string) accounts.Entry {
	return accounts.Entry{
		ID:        testID(idSeed),
		Label:     label,
		Provider:  provider,
		Mode:      mode,
		Directory: dir,
	}
}

func int64Ptr(v int64) *int64        { return &v }
func timePtr(t time.Time) *time.Time { return &t }

func claudeQuotaView(at time.Time, fiveHourUsed float64, fiveHourReset time.Time, weeklyUsed float64, weeklyReset time.Time) accounts.QuotaView {
	age := int64(0)
	return accounts.QuotaView{
		State:       "reported",
		Source:      accounts.ClaudeQuotaSource,
		RetrievedAt: &at,
		AgeSeconds:  &age,
		Freshness:   "provider_unknown",
		Details: &accounts.QuotaDetails{
			Buckets: []accounts.QuotaBucket{
				{
					Key: "five_hour",
					Windows: []accounts.QuotaMeter{{
						Name:            "primary",
						UsedPercent:     fiveHourUsed,
						DurationMinutes: int64Ptr(FiveHourDurationMinutes),
						ResetsAt:        &fiveHourReset,
					}},
				},
				{
					Key: "seven_day",
					Windows: []accounts.QuotaMeter{{
						Name:            "primary",
						UsedPercent:     weeklyUsed,
						DurationMinutes: int64Ptr(WeeklyDurationMinutes),
						ResetsAt:        &weeklyReset,
					}},
				},
			},
		},
	}
}

func codexQuotaView(at, now time.Time, fiveHourUsed int, fiveHourReset time.Time, weeklyUsed int, weeklyReset time.Time) accounts.QuotaView {
	age := int64(now.Sub(at) / time.Second)
	fresh := "fresh"
	if age > 1800 {
		fresh = "stale"
	}
	return accounts.QuotaView{
		State:      "reported",
		Source:     accounts.QuotaSource,
		ObservedAt: &at,
		AgeSeconds: &age,
		Freshness:  fresh,
		Windows: []accounts.QuotaWindow{
			{Name: "primary", UsedPercent: fiveHourUsed, DurationMinutes: int64Ptr(FiveHourDurationMinutes), ResetsAt: &fiveHourReset},
			{Name: "secondary", UsedPercent: weeklyUsed, DurationMinutes: int64Ptr(WeeklyDurationMinutes), ResetsAt: &weeklyReset},
		},
	}
}

func TestSummarizeLoginFingerprintGrouping(t *testing.T) {
	now := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	e1 := testEntry("claude-a", "Alpha", "claude-code", "explicit_directory", "/private/example/claude-a")
	e2 := testEntry("claude-b", "Alpha Mirror", "claude-code", "explicit_directory", "/private/example/claude-b")
	e3 := testEntry("claude-c", "Beta", "claude-code", "explicit_directory", "/private/example/claude-c")
	cat := testCatalog(e1, e2, e3)

	sharedFP := accounts.LoginFingerprint(cat, "claude-code", "shared-login@example.com")
	otherFP := accounts.LoginFingerprint(cat, "claude-code", "other-login@example.com")

	reset5h := now.Add(2 * time.Hour)
	reset7d := now.Add(4 * 24 * time.Hour)
	caches := QuotaCache{
		Logins: map[string]accounts.LoginEntry{
			e1.ID: {ID: e1.ID, Last: accounts.LoginMark{Fingerprint: sharedFP, At: now.Add(-time.Hour)}},
			e2.ID: {ID: e2.ID, Last: accounts.LoginMark{Fingerprint: sharedFP, At: now.Add(-time.Hour)}},
			e3.ID: {ID: e3.ID, Last: accounts.LoginMark{Fingerprint: otherFP, At: now.Add(-time.Hour)}},
		},
		Views: map[string]accounts.QuotaView{
			e1.ID: claudeQuotaView(now.Add(-20*time.Minute), 70, reset5h, 40, reset7d),
			e2.ID: claudeQuotaView(now.Add(-5*time.Minute), 89, reset5h, 42, reset7d),
			e3.ID: claudeQuotaView(now.Add(-6*time.Minute), 29, reset5h, 20, reset7d),
		},
	}
	loops := []LoopObservation{
		{Loop: "loop-one", ActiveProvider: "claude-code", StatedAccountID: e1.ID, StatedRouteValid: true},
		{Loop: "loop-two", ActiveProvider: "claude-code", StatedAccountID: e2.ID, StatedRouteValid: true},
	}

	got := Summarize(cat, caches, loops, now)
	if len(got) != 2 {
		t.Fatalf("expected 2 login groups (e1+e2 merged, e3 separate), got %d: %+v", len(got), got)
	}
	if got[0].Label != "Alpha" || len(got[0].Entries) != 2 || got[0].LoginGroup != sharedFP {
		t.Fatalf("unexpected merged group: %+v", got[0])
	}
	if len(got[0].Loops) != 2 || got[0].Loops[0].Loop != "loop-one" || got[0].Loops[1].Loop != "loop-two" {
		t.Fatalf("expected both loops under merged login group, got %+v", got[0].Loops)
	}
	if got[0].Windows[0].UsedPercent != 89 || got[0].Windows[0].RemainingPercent != 11 {
		t.Fatalf("expected newest reading 89%% used / 11%% left, got %+v", got[0].Windows[0])
	}
	if got[0].Warning == nil || got[0].Warning.Trigger != "low_remaining" || len(got[0].Warning.Alternatives) != 1 || got[0].Warning.Alternatives[0].Label != "Beta" {
		t.Fatalf("expected shared warning naming Beta, got %+v", got[0].Warning)
	}
	if !strings.Contains(got[0].Warning.Text, "Beta has 71% left") {
		t.Fatalf("warning text missing alternative headroom: %q", got[0].Warning.Text)
	}
}

func TestLoopPlacementStatedObservedAndUnknownTable(t *testing.T) {
	now := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	dirA := testpath.Abs("/private/example/claude-a")
	dirB := testpath.Abs("/private/example/claude-b")
	eA := testEntry("claude-a", "Alpha", "claude-code", "explicit_directory", dirA)
	eB := testEntry("claude-b", "Beta", "claude-code", "explicit_directory", dirB)
	eDup := testEntry("claude-dup", "Alpha Dup", "claude-code", "explicit_directory", dirA)
	cat := testCatalog(eA, eB)
	catAmb := testCatalog(eA, eDup)
	home := testpath.Abs("/private/example/home")
	eDefault := testEntry("claude-default", "Default", "claude-code", "inherited", "")
	catDefault := testCatalog(eA, eDefault)
	eHomeDir := testEntry("claude-home-dir", "Home dir", "claude-code", "explicit_directory", filepath.Join(home, ".claude"))
	catHomeDir := testCatalog(eA, eHomeDir)
	catBoth := testCatalog(eDefault, eHomeDir)
	eCodexDefault := testEntry("codex-default", "Codex Default", "codex", "inherited", "")
	eCodexExplicit := testEntry("codex-explicit", "Codex Explicit", "codex", "explicit_directory", filepath.Join(home, ".codex"))
	eCodexOther := testEntry("codex-other", "Codex Other", "codex", "explicit_directory", "/private/example/codex-b")
	catCodex := testCatalog(eA, eCodexDefault, eCodexOther)
	catCodexBoth := testCatalog(eCodexDefault, eCodexExplicit)
	catCodexNone := testCatalog(eCodexOther)
	bbRead := now.Add(-time.Minute)
	oldRead := now.Add(-25 * time.Hour)
	eMarked := eA
	eMarked.DefaultLogin = true
	catMarked := testCatalog(eMarked, eB)

	keyHex := hex.EncodeToString(make([]byte, 32))
	mkRec := func(dir string, at time.Time) *state.RouteAccount {
		return &state.RouteAccount{
			SchemaVersion: 1,
			Key:           keyHex,
			Observations: []state.RouteAccountObservation{{
				Provider:        "claude-code",
				Selection:       "explicit_directory",
				DirectoryDigest: state.RouteDirectoryDigest(keyHex, "claude-code", dir),
				ObservedAt:      at,
				Source:          state.RouteAccountFromThread,
			}},
		}
	}

	mkUnset := func(at time.Time) *state.RouteAccount {
		return &state.RouteAccount{
			SchemaVersion: 1,
			Key:           keyHex,
			Observations: []state.RouteAccountObservation{{
				Provider:   "claude-code",
				Selection:  state.RouteAccountInherited,
				ObservedAt: at,
				Source:     state.RouteAccountFromThread,
			}},
		}
	}

	cases := []struct {
		name              string
		cat               accounts.File
		lo                LoopObservation
		wantPlaced        string
		wantBasis         string
		wantReason        string
		wantStatedDefault bool
	}{
		{
			name:       "stated valid",
			cat:        cat,
			lo:         LoopObservation{Loop: "l1", ActiveProvider: "claude-code", StatedAccountID: eA.ID, StatedRouteValid: true},
			wantPlaced: "Alpha",
			wantBasis:  BasisStated,
		},
		{
			name:       "stated invalid stays unknown",
			cat:        cat,
			lo:         LoopObservation{Loop: "l2", ActiveProvider: "claude-code", StatedAccountID: eA.ID, StatedRouteValid: false},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "stated_route_invalid",
		},
		{
			name:       "observed fresh within 24h",
			cat:        cat,
			lo:         LoopObservation{Loop: "l3", ActiveProvider: "claude-code", ActiveIsBB: true, Observed: mkRec(dirB, now.Add(-2*time.Hour))},
			wantPlaced: "Beta",
			wantBasis:  BasisObserved,
		},
		{
			name:       "observed stale >24h never placed",
			cat:        cat,
			lo:         LoopObservation{Loop: "l4", ActiveProvider: "claude-code", ActiveIsBB: true, Observed: mkRec(dirB, now.Add(-25*time.Hour))},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "stale",
		},
		{
			name:       "observed future >1m never placed",
			cat:        cat,
			lo:         LoopObservation{Loop: "l5", ActiveProvider: "claude-code", ActiveIsBB: true, Observed: mkRec(dirB, now.Add(5*time.Minute))},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "stale",
		},
		{
			name:       "observed ambiguous never placed",
			cat:        catAmb,
			lo:         LoopObservation{Loop: "l6", ActiveProvider: "claude-code", ActiveIsBB: true, Observed: mkRec(dirA, now.Add(-time.Hour))},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "ambiguous",
		},
		{
			name:       "the default login places on the inherited entry",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l8", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkUnset(now.Add(-time.Hour))},
			wantPlaced: "Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "settings that can choose the login make a record unknown",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l13", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkUnset(now.Add(-time.Hour)), EntryLoginSettings: map[string]string{eDefault.ID: "apiKeyHelper in settings.json"}},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "login_setting",
		},
		{
			name:       "a directory set to ~/.claude is not the default login",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l9", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkRec(filepath.Join(home, ".claude"), now.Add(-time.Hour))},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "no_entry",
		},
		{
			name:       "the default login is not an explicit entry at ~/.claude",
			cat:        catHomeDir,
			lo:         LoopObservation{Loop: "l10", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkUnset(now.Add(-time.Hour))},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "no_entry",
		},
		{
			name:       "a directory set to ~/.claude is the explicit entry naming it",
			cat:        catBoth,
			lo:         LoopObservation{Loop: "l11", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkRec(filepath.Join(home, ".claude"), now.Add(-time.Hour))},
			wantPlaced: "Home dir",
			wantBasis:  BasisObserved,
		},
		{
			name:       "the default login beside an explicit ~/.claude entry is the inherited one",
			cat:        catBoth,
			lo:         LoopObservation{Loop: "l12", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkUnset(now.Add(-time.Hour))},
			wantPlaced: "Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "a BB Claude thread with no directory variable is on the default login",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l10", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantPlaced: "Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "a BB Claude thread with no record is not an explicit entry at ~/.claude",
			cat:        catHomeDir,
			lo:         LoopObservation{Loop: "l30", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "no_entry",
		},
		{
			name:       "a BB Claude thread with no record is the inherited entry beside an explicit ~/.claude",
			cat:        catBoth,
			lo:         LoopObservation{Loop: "l31", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantPlaced: "Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "project settings that can choose the login make a BB thread unknown",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l33", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Setting: "apiKeyHelper in settings.json"}},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "login_setting",
		},
		{
			name:       "the default login's own settings that can choose the login make it unknown",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l34", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}, EntryLoginSettings: map[string]string{eDefault.ID: "forceLoginMethod in settings.json"}},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "login_setting",
		},
		{
			name:       "a BB Codex thread with no directory variable is on the default login",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l11", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantPlaced: "Codex Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "an entry naming the default directory and an inherited entry are ambiguous",
			cat:        catCodexBoth,
			lo:         LoopObservation{Loop: "l12", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantBasis:  BasisUnknown,
			wantReason: "ambiguous",
		},
		{
			name:       "no entry for the default login stays unknown",
			cat:        catCodexNone,
			lo:         LoopObservation{Loop: "l13", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantBasis:  BasisUnknown,
			wantReason: "no_entry",
		},
		{
			name:       "an unconfirmed BB environment is never guessed",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l14", ActiveProvider: "codex", ActiveIsBB: true, Home: home},
			wantBasis:  BasisUnknown,
			wantReason: "not_observed",
		},
		{
			name:       "a loop that is not a BB thread is never placed by the BB environment",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l15", ActiveProvider: "codex", Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantBasis:  BasisUnknown,
			wantReason: "not_observed",
		},
		{
			name:       "an old BB environment reading is stale",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l16", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: oldRead, Readable: true}},
			wantBasis:  BasisUnknown,
			wantReason: "stale",
		},
		{
			name:       "a recorded directory while BB settings now name none is unknown",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l17", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}, Observed: mkRec(dirB, now.Add(-time.Hour))},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "bb_settings_differ",
		},
		{
			name:       "a recorded default login while BB settings name no directory stands",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l32", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}, Observed: mkUnset(now.Add(-time.Hour))},
			wantPlaced: "Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "BB settings naming a token make a recorded directory unknown",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l18", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"ANTHROPIC_API_KEY"}}, Observed: mkRec(dirB, now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "bb_login_variable",
		},
		{
			name:       "BB settings naming the keychain directory make the default login unknown",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l19", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CLAUDE_SECURESTORAGE_CONFIG_DIR"}}},
			wantBasis:  BasisUnknown,
			wantReason: "bb_login_variable",
		},
		{
			name:       "a Codex key in BB settings makes a Codex thread unknown",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l20", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"OPENAI_API_KEY"}}},
			wantBasis:  BasisUnknown,
			wantReason: "bb_login_variable",
		},
		{
			name:       "a Claude token in BB settings says nothing about a Codex thread",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l21", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CLAUDE_CODE_OAUTH_TOKEN"}}},
			wantPlaced: "Codex Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "unverifiable BB settings make a recorded directory unknown",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l22", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead}, Observed: mkRec(dirB, now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "bb_settings_unverified",
		},
		{
			name:       "BB that could not be run says so",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l22b", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Unread: ReasonBBUnreachable}, Observed: mkRec(dirB, now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "bb_unreachable",
		},
		{
			name:       "a BB read still running says so",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l22c", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Unread: ReasonBBReadPending}},
			wantBasis:  BasisUnknown,
			wantReason: "read_pending",
		},
		{
			name:       "a reason never places a readable thread elsewhere",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l22d", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Unread: ReasonBBReadPending}},
			wantPlaced: "Codex Default",
			wantBasis:  BasisObserved,
		},
		{
			name:       "a recorded default login is unknown when BB settings name a directory",
			cat:        catDefault,
			lo:         LoopObservation{Loop: "l23", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CLAUDE_CONFIG_DIR"}}, Observed: mkUnset(now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "bb_settings_differ",
		},
		{
			name:       "a recorded named directory stands when BB settings name a directory",
			cat:        testCatalog(eA, eB, eDefault),
			lo:         LoopObservation{Loop: "l24", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CLAUDE_CONFIG_DIR"}}, Observed: mkRec(dirB, now.Add(-time.Hour))},
			wantPlaced: "Beta",
			wantBasis:  BasisObserved,
		},
		{
			name:       "no record and a directory in BB settings is never the default login",
			cat:        catCodex,
			lo:         LoopObservation{Loop: "l25", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CODEX_HOME"}}},
			wantBasis:  BasisUnknown,
			wantReason: "not_observed",
		},
		{
			name:       "a stated account stands whatever BB settings say",
			cat:        cat,
			lo:         LoopObservation{Loop: "l26", ActiveProvider: "claude-code", ActiveIsBB: true, StatedAccountID: eA.ID, StatedRouteValid: true, BBSettings: &BBSettings{At: bbRead, Names: []string{"ANTHROPIC_API_KEY"}}},
			wantPlaced: "Alpha",
			wantBasis:  BasisStated,
		},
		{
			name:              "a session on the default login counts toward the marked account",
			cat:               catMarked,
			lo:                LoopObservation{Loop: "m1", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkUnset(now.Add(-time.Hour))},
			wantPlaced:        "Alpha",
			wantBasis:         BasisObserved,
			wantStatedDefault: true,
		},
		{
			name:       "the marked account's own folder still counts toward it",
			cat:        catMarked,
			lo:         LoopObservation{Loop: "m2", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkRec(dirA, now.Add(-time.Hour))},
			wantPlaced: "Alpha",
			wantBasis:  BasisObserved,
		},
		{
			name:              "a BB Claude thread with no directory variable counts toward the marked account",
			cat:               catMarked,
			lo:                LoopObservation{Loop: "m3", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantPlaced:        "Alpha",
			wantBasis:         BasisObserved,
			wantStatedDefault: true,
		},
		{
			name:       "the marked account's folder recorded while BB names a directory stands",
			cat:        catMarked,
			lo:         LoopObservation{Loop: "m4", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CLAUDE_CONFIG_DIR"}}, Observed: mkRec(dirA, now.Add(-time.Hour))},
			wantPlaced: "Alpha",
			wantBasis:  BasisObserved,
		},
		{
			name:       "the marked account's folder recorded while BB names none is unknown",
			cat:        catMarked,
			lo:         LoopObservation{Loop: "m5", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}, Observed: mkRec(dirA, now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "bb_settings_differ",
		},
		{
			name:       "a default login recorded while BB names a directory is unknown with a mark too",
			cat:        catMarked,
			lo:         LoopObservation{Loop: "m6", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true, Names: []string{"CLAUDE_CONFIG_DIR"}}, Observed: mkUnset(now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "bb_settings_differ",
		},
		{
			name:       "without a mark the default login still names no account",
			cat:        cat,
			lo:         LoopObservation{Loop: "m7", ActiveProvider: "claude-code", ActiveIsBB: true, Home: home, Observed: mkUnset(now.Add(-time.Hour))},
			wantBasis:  BasisUnknown,
			wantReason: "no_entry",
		},
		{
			name:       "a mark never makes a Codex default login a Claude account",
			cat:        testCatalog(eMarked, eCodexOther),
			lo:         LoopObservation{Loop: "m8", ActiveProvider: "codex", ActiveIsBB: true, Home: home, BBSettings: &BBSettings{At: bbRead, Readable: true}},
			wantBasis:  BasisUnknown,
			wantReason: "no_entry",
		},
		{
			name:       "no observation never guessed",
			cat:        cat,
			lo:         LoopObservation{Loop: "l7", ActiveProvider: "claude-code", ActiveIsBB: true},
			wantPlaced: "",
			wantBasis:  BasisUnknown,
			wantReason: "not_observed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sum := SummarizeAll(tc.cat, QuotaCache{}, []LoopObservation{tc.lo}, now)
			if tc.wantPlaced == "" {
				for _, a := range sum.Accounts {
					if len(a.Loops) != 0 {
						t.Fatalf("loop should not be placed on %s: %+v", a.Label, a.Loops)
					}
				}
				if len(sum.UnknownLoops) != 1 || sum.UnknownLoops[0].Basis != BasisUnknown || sum.UnknownLoops[0].Reason != tc.wantReason {
					t.Fatalf("unexpected unknownLoops: %+v", sum.UnknownLoops)
				}
				return
			}
			if len(sum.UnknownLoops) != 0 {
				t.Fatalf("unexpected unknownLoops: %+v", sum.UnknownLoops)
			}
			var found *LoopUse
			for _, a := range sum.Accounts {
				if a.Label == tc.wantPlaced && len(a.Loops) == 1 {
					found = &a.Loops[0]
				}
			}
			if found == nil || found.Basis != tc.wantBasis {
				t.Fatalf("expected loop placed on %s with basis %s, got %+v", tc.wantPlaced, tc.wantBasis, sum.Accounts)
			}
			if found.StatedDefault != tc.wantStatedDefault {
				t.Fatalf("stated default login = %v, want %v", found.StatedDefault, tc.wantStatedDefault)
			}
		})
	}
}

func TestWindowProjectionsFiveHourAndWeeklyTable(t *testing.T) {
	now := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	e := testEntry("codex-a", "Codex Alpha", "codex", "explicit_directory", "/private/example/codex-a")
	cat := testCatalog(e)
	reset5h := now.Add(3 * time.Hour)
	reset7dEnough := now.Add(5 * 24 * time.Hour)
	reset7dTooEarly := now.Add(7*24*time.Hour - 6*time.Hour)

	t.Run("five_hour single reading says not enough readings", func(t *testing.T) {
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				e.ID: codexQuotaView(now.Add(-5*time.Minute), now, 60, reset5h, 40, reset7dEnough),
			},
		}
		got := Summarize(cat, caches, nil, now)
		if got[0].Windows[0].Projection.State != ProjectionNotEnoughReadings || got[0].Windows[0].Projection.Text != "not enough readings" {
			t.Fatalf("expected not enough readings for 5h, got %+v", got[0].Windows[0].Projection)
		}
		wp := got[0].Windows[1].Projection
		if wp.State != ProjectionProjected || !wp.BeforeReset || wp.Method != "weekly_elapsed" {
			t.Fatalf("expected weekly projection before reset, got %+v", wp)
		}
	})

	t.Run("five_hour readings <10 min apart say not enough readings", func(t *testing.T) {
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				e.ID: codexQuotaView(now.Add(-2*time.Minute), now, 65, reset5h, 10, reset7dTooEarly),
			},
			History: map[string][]WindowSample{
				e.ID: {{Window: "five_hour", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 60, At: now.Add(-9 * time.Minute), ResetsAt: &reset5h}},
			},
		}
		got := Summarize(cat, caches, nil, now)
		if got[0].Windows[0].Projection.State != ProjectionNotEnoughReadings {
			t.Fatalf("expected not enough readings when span <10m, got %+v", got[0].Windows[0].Projection)
		}
		if got[0].Windows[1].Projection.State != ProjectionNotEnoughReadings {
			t.Fatalf("expected weekly not enough readings when <12h elapsed, got %+v", got[0].Windows[1].Projection)
		}
	})

	t.Run("five_hour slope over >=30 min projects run-out and triggers shared warning within 2h", func(t *testing.T) {
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				e.ID: codexQuotaView(now, now, 70, reset5h, 20, reset7dEnough),
			},
			History: map[string][]WindowSample{
				e.ID: {
					{Window: "five_hour", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 10, At: now.Add(-60 * time.Minute), ResetsAt: &reset5h},
					{Window: "five_hour", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 50, At: now.Add(-30 * time.Minute), ResetsAt: &reset5h},
					{Window: "five_hour", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 60, At: now.Add(-15 * time.Minute), ResetsAt: &reset5h},
				},
			},
		}
		loops := []LoopObservation{
			{Loop: "loop-a", ActiveProvider: "codex", StatedAccountID: e.ID, StatedRouteValid: true},
			{Loop: "loop-b", ActiveProvider: "codex", StatedAccountID: e.ID, StatedRouteValid: true},
		}
		got := Summarize(cat, caches, loops, now)
		p5 := got[0].Windows[0].Projection
		if p5.State != ProjectionProjected || p5.Method != "five_hour_slope" || !p5.BeforeReset {
			t.Fatalf("expected 5h slope projection before reset, got %+v", p5)
		}
		if p5.TimeToLimitSeconds == nil || *p5.TimeToLimitSeconds < 2600 || *p5.TimeToLimitSeconds > 2800 {
			t.Fatalf("expected ~2700s time to limit, got %+v", p5)
		}
		if got[0].Warning == nil || got[0].Warning.Trigger != "run_out_soon" {
			t.Fatalf("expected run_out_soon shared warning, got %+v", got[0].Warning)
		}
	})

	t.Run("single loop near limit does NOT trigger shared warning", func(t *testing.T) {
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				e.ID: codexQuotaView(now, now, 95, reset5h, 20, reset7dEnough),
			},
		}
		loops := []LoopObservation{
			{Loop: "solo-loop", ActiveProvider: "codex", StatedAccountID: e.ID, StatedRouteValid: true},
		}
		got := Summarize(cat, caches, loops, now)
		if got[0].Warning != nil {
			t.Fatalf("expected no shared warning with only 1 loop, got %+v", got[0].Warning)
		}
	})

	t.Run("bb claude warning adds non-switchable note and never suggests unperformable switch", func(t *testing.T) {
		c1 := testEntry("cl-1", "Example Alpha", "claude-code", "explicit_directory", "/private/example/cl-1")
		c2 := testEntry("cl-2", "Example Beta", "claude-code", "explicit_directory", "/private/example/cl-2")
		cCat := testCatalog(c1, c2)
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				c1.ID: claudeQuotaView(now.Add(-2*time.Minute), 92, reset5h, 40, reset7dEnough),
				c2.ID: claudeQuotaView(now.Add(-6*time.Minute), 29, reset5h, 20, reset7dEnough),
			},
		}
		loops := []LoopObservation{
			{Loop: "coord-1", ActiveProvider: "claude-code", ActiveIsBB: true, StatedAccountID: c1.ID, StatedRouteValid: true},
			{Loop: "coord-2", ActiveProvider: "claude-code", ActiveIsBB: true, StatedAccountID: c1.ID, StatedRouteValid: true},
		}
		got := Summarize(cCat, caches, loops, now)
		if got[0].Warning == nil || !strings.Contains(got[0].Warning.Note, "cannot move a BB thread") {
			t.Fatalf("expected BB non-switchable note, got %+v", got[0].Warning)
		}
		if len(got[0].Warning.Alternatives) != 1 || got[0].Warning.Alternatives[0].Label != "Example Beta" {
			t.Fatalf("expected Example Beta alternative, got %+v", got[0].Warning.Alternatives)
		}
	})

	t.Run("ended window, previous-reset history, and polling-not-granted", func(t *testing.T) {
		c1 := testEntry("cx-1", "Gamma", "codex", "explicit_directory", "/private/example/cx-1")
		c2 := testEntry("cx-2", "Delta", "codex", "explicit_directory", "/private/example/cx-2")
		c3 := testEntry("cx-3", "Epsilon", "codex", "explicit_directory", "/private/example/cx-3")
		cCat := testCatalog(c1, c2, c3)
		endedReset := now.Add(-10 * time.Minute)
		prevReset := reset5h.Add(-5 * time.Hour)
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				c1.ID: codexQuotaView(now.Add(-5*time.Minute), now, 90, reset5h, 99, endedReset),
				c2.ID: codexQuotaView(now.Add(-5*time.Minute), now, 90, reset5h, 20, reset7dEnough),
			},
			History: map[string][]WindowSample{
				c1.ID: {
					{Window: "five_hour", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 10, At: now.Add(-40 * time.Minute), ResetsAt: &prevReset},
				},
			},
			PollingGranted: map[string]bool{
				c1.ID: true,
				c3.ID: false,
			},
		}
		loops := []LoopObservation{
			{Loop: "l-a", ActiveProvider: "codex", StatedAccountID: c1.ID, StatedRouteValid: true},
			{Loop: "l-b", ActiveProvider: "codex", StatedAccountID: c1.ID, StatedRouteValid: true},
		}
		got := Summarize(cCat, caches, loops, now)
		if got[0].Windows[0].Projection.State != ProjectionNotEnoughReadings {
			t.Fatalf("previous-reset sample should be ignored: %+v", got[0].Windows[0].Projection)
		}
		if !got[0].Windows[1].Ended || got[0].Windows[1].Projection.State != ProjectionUnavailable {
			t.Fatalf("expected ended weekly window: %+v", got[0].Windows[1])
		}
		if got[0].Warning == nil || len(got[0].Warning.Alternatives) != 0 || !strings.Contains(got[0].Warning.Text, "no other saved codex account") {
			t.Fatalf("expected warning with zero alternatives when Delta has <15%% left: %+v", got[0].Warning)
		}
		if got[2].QuotaState != "unavailable" || got[2].PollingGranted == nil || *got[2].PollingGranted {
			t.Fatalf("expected Epsilon unavailable with pollingGranted=false: %+v", got[2])
		}
	})

	t.Run("tiny positive 5h slope does not overflow int64 duration or raise false warning", func(t *testing.T) {
		c1 := testEntry("tiny-1", "TinySlope", "claude-code", "explicit_directory", "/private/example/tiny-1")
		cCat := testCatalog(c1)
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				c1.ID: claudeQuotaView(now, 50.0+1e-12, reset5h, 20, reset7dEnough),
			},
			History: map[string][]WindowSample{
				c1.ID: {
					{Window: "five_hour", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 50.0, At: now.Add(-30 * time.Minute), ResetsAt: &reset5h},
				},
			},
		}
		loops := []LoopObservation{
			{Loop: "l1", ActiveProvider: "claude-code", StatedAccountID: c1.ID, StatedRouteValid: true},
			{Loop: "l2", ActiveProvider: "claude-code", StatedAccountID: c1.ID, StatedRouteValid: true},
		}
		got := Summarize(cCat, caches, loops, now)
		p5 := got[0].Windows[0].Projection
		if p5.State != ProjectionStable || p5.BeforeReset || p5.TimeToLimitSeconds != nil || p5.ExhaustsAt != nil {
			t.Fatalf("expected safe stable projection on tiny slope, got %+v", p5)
		}
		if got[0].Warning != nil {
			t.Fatalf("tiny positive slope must not raise false shared_near_limit warning: %+v", got[0].Warning)
		}
	})

	t.Run("non-nil empty PollingGranted reports false while nil omits field", func(t *testing.T) {
		c1 := testEntry("poll-1", "Unpolled", "claude-code", "explicit_directory", "/private/example/poll-1")
		cCat := testCatalog(c1)
		gotEmpty := Summarize(cCat, QuotaCache{PollingGranted: map[string]bool{}}, nil, now)
		if gotEmpty[0].PollingGranted == nil || *gotEmpty[0].PollingGranted {
			t.Fatalf("expected non-nil PollingGranted=false for empty non-nil map, got %+v", gotEmpty[0].PollingGranted)
		}
		gotNil := Summarize(cCat, QuotaCache{PollingGranted: nil}, nil, now)
		if gotNil[0].PollingGranted != nil {
			t.Fatalf("expected nil PollingGranted when map is nil, got %+v", *gotNil[0].PollingGranted)
		}
	})

	t.Run("explicit non-5h duration sample never matches 5h window even with matching bucket name", func(t *testing.T) {
		c1 := testEntry("dur-1", "DurCheck", "claude-code", "explicit_directory", "/private/example/dur-1")
		cCat := testCatalog(c1)
		caches := QuotaCache{
			Views: map[string]accounts.QuotaView{
				c1.ID: claudeQuotaView(now, 80, reset5h, 20, reset7dEnough),
			},
			History: map[string][]WindowSample{
				c1.ID: {
					{Window: "five_hour", DurationMinutes: WeeklyDurationMinutes, UsedPercent: 20, At: now.Add(-30 * time.Minute), ResetsAt: &reset5h},
				},
			},
		}
		got := Summarize(cCat, caches, nil, now)
		if got[0].Windows[0].Projection.State != ProjectionNotEnoughReadings {
			t.Fatalf("non-5h duration sample must be rejected, got %+v", got[0].Windows[0].Projection)
		}
	})
}

func TestSummarizeForwardsFailedRefreshAndEndedWindow(t *testing.T) {
	now := time.Date(2030, 3, 5, 12, 0, 0, 0, time.UTC)
	failedAt := now.Add(-10 * time.Minute)
	endedAt := now.Add(-1 * time.Hour)
	c1 := testEntry("fail-1", "Claude 2", "claude-code", "explicit_directory", "/private/example/claude-2")
	cat := testCatalog(c1)
	qv := claudeQuotaView(now.Add(-2*time.Hour), 100, endedAt, 40, now.Add(24*time.Hour))
	qv.FailedRefreshAt = &failedAt
	qv.FailedRefreshReason = "timeout"
	got := Summarize(cat, QuotaCache{Views: map[string]accounts.QuotaView{c1.ID: qv}}, nil, now)
	if len(got) != 1 {
		t.Fatalf("got %d accounts, want 1", len(got))
	}
	if got[0].FailedRefreshAt == nil || !got[0].FailedRefreshAt.Equal(failedAt) {
		t.Fatalf("FailedRefreshAt = %v, want %v", got[0].FailedRefreshAt, failedAt)
	}
	if got[0].FailedRefreshText == "" {
		t.Fatal("FailedRefreshText is empty, want concise reason")
	}
	if len(got[0].Windows) < 2 || !got[0].Windows[0].Ended || got[0].Windows[1].Ended {
		t.Fatalf("windows ended flags = %+v", got[0].Windows)
	}
}

func TestDefaultLoginPlacementNamesTheBBEnvironment(t *testing.T) {
	now := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	read := now.Add(-time.Minute)
	cat := testCatalog(testEntry("codex-default", "Codex Default", "codex", "inherited", ""))
	sum := SummarizeAll(cat, QuotaCache{}, []LoopObservation{{Loop: "l1", ActiveProvider: "codex", ActiveIsBB: true, Home: "/private/example/home", BBSettings: &BBSettings{At: read, Readable: true}}}, now)
	if len(sum.Accounts) != 1 || len(sum.Accounts[0].Loops) != 1 {
		t.Fatalf("loop not placed: %+v", sum)
	}
	got := sum.Accounts[0].Loops[0]
	if got.ObservedSource != SourceBBEnvironment || got.ObservedAt == nil || !got.ObservedAt.Equal(read) || !got.BBThread {
		t.Fatalf("placement = %+v", got)
	}
}
