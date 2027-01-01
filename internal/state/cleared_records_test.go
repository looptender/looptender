package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

func TestStateSnapshotClearedRecordsReadAsAbsent(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for name, clear := range map[string]func(string) error{
		UsageLimitFileName:    func(d string) error { return SaveUsageLimit(d, nil) },
		gitProgressName:       func(d string) error { return SaveProgressUnavailable(d, nil) },
		AgreementSentName:     func(d string) error { return SaveAgreementSent(d, "") },
		UnreadName:            func(d string) error { return SaveUnread(d, nil) },
		ErrorEvidenceFileName: func(d string) error { return SaveErrorEvidence(d, at, nil) },
		NetworkWakeName:       BelieveNetworkCheckForWakes,
		NetworkSeenName:       ForgetNetworkSeenDown,
		UsageWatchSettingName: func(d string) error { return SaveUsageWatchSetting(d, nil) },
		BBConcurrencyFileName: func(d string) error { return SaveBBConcurrency(d, nil) },
		AgentUnreadName:       func(d string) error { return SaveAgentUnread(d, nil) },
		QuietLoopName:         func(d string) error { return SaveQuietLoop(d, nil) },
		AgentPendingName:      func(d string) error { return SaveAgentPending(d, nil) },
		AdmissionFileName:     func(d string) error { return SaveDeferral(d, nil) },
		ModelStepName:         func(d string) error { return SaveModelStep(d, nil) },
		ModelLimitName:        func(d string) error { return SaveModelLimit(d, ModelLimit{}) },
		ModelStepNoteName:     func(d string) error { return SaveModelStepNote(d, nil) },
		ModelStepSettingName:  func(d string) error { return SaveModelStepSetting(d, nil) },

		RestrictionRecordedName: func(d string) error { return SaveRestrictionRecorded(d, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			staged := filepath.Join(dir, "staged")
			if err := os.WriteFile(staged, []byte(`{"version":1,"revision":"0123456789abcdef"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := snapshot.Replace(staged, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := clear(dir); err != nil {
					t.Fatal(err)
				}
				if _, err := snapshot.ReadRecord(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("a cleared record does not read as absent: %v", err)
				}
			}
		})
	}
}
