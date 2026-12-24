package control

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/snapshot"
)

func TestControlSnapshotClearedRecordsReadAsAbsent(t *testing.T) {
	for name, clear := range map[string]func(string) error{
		SharedRulesRecordFileName: ClearSharedRulesRecord,
		MemoryDirFileName:         ClearMemoryDir,
		DecisionsRecordFileName:   ClearDecisionsRecord,
		ReviewLevelFileName:       ClearReviewLevel,
		FeedbackRecordsFileName:   ClearFeedbackRecords,
		SuccessorThreadFileName:   ClearSuccessorThread,
		MoveFileName: func(dir string) error {
			_, _ = TakeMove(dir)
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := writeAtomic(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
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
