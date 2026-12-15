package away

import (
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const UnrecordedName = "forwards-unrecorded.json"

type unrecorded struct {
	ID     string    `json:"id"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
}

func NoteUnrecorded(dir, id string, now time.Time) error {
	n, _ := Unrecorded(dir, id)
	b, err := json.Marshal(unrecorded{ID: id, Count: n + 1, LastAt: now})
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, UnrecordedName), append(b, '\n'), 0o600, true)
}

func Unrecorded(dir, id string) (int, time.Time) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, UnrecordedName))
	if err != nil || len(b) > 4096 {
		return 0, time.Time{}
	}
	var u unrecorded
	if json.Unmarshal(b, &u) != nil || u.ID != id || !ValidID(id) || u.Count <= 0 {
		return 0, time.Time{}
	}
	return u.Count, u.LastAt
}
