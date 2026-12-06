package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// turn-episode.json round-trips, is empty when absent, and is refused when it
// is not this build's: another version, a turn that is not a key, too large.
func TestTurnEpisodeRecord(t *testing.T) {
	dir := t.TempDir()
	if r, err := LoadTurnEpisode(dir); err != nil || r.Version != TurnEpisodeVersion || r.Episodes != 0 {
		t.Fatalf("absent: %+v %v", r, err)
	}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	want := TurnEpisode{Version: TurnEpisodeVersion, ErrorTurnSeen: "0123456789abcdef", ErrorTurnTarget: "primary", Restarted: true, Episodes: 3, LastAt: at}
	if err := SaveTurnEpisode(dir, want); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadTurnEpisode(dir); err != nil || r != want {
		t.Fatalf("%+v %v", r, err)
	}
	if err := SaveTurnEpisode(dir, TurnEpisode{ErrorTurnSeen: "thr_example/bb-turn-1"}); err == nil {
		t.Fatal("a turn name, not a key, was saved")
	}
	for name, body := range map[string]string{
		"another version": `{"version":2}`,
		"not a key":       `{"version":1,"errorTurnSeen":"thr_example/bb-turn-1"}`,
		"negative count":  `{"version":1,"episodes":-1}`,
		"not json":        `{`,
		"too large":       `{"version":1,"errorTurnTarget":"` + string(make([]byte, 5000)) + `"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, TurnEpisodeFileName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadTurnEpisode(dir); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}
