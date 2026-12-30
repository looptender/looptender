package accounts

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

const (
	HoldNoticesFileName = "hold-notices.json"

	holdNoticesSchema = 1
	holdNoticesLock   = "hold-notices"
	maxHoldNotices    = 256

	HoldNoticeFor = time.Hour
)

type HoldNotice struct {
	Hold     string    `json:"hold"`
	Channel  string    `json:"channel"`
	SentAt   time.Time `json:"sentAt"`
	Expected []string  `json:"expected"`
	Told     []string  `json:"told"`
}

type holdNoticesFile struct {
	SchemaVersion int          `json:"schemaVersion"`
	Notices       []HoldNotice `json:"notices"`
}

func loadHoldNotices(dir string) (holdNoticesFile, error) {
	if checkDir(dir) != nil {
		return holdNoticesFile{}, ErrInvalid
	}
	raw, found, err := readHoldRecord(filepath.Join(dir, HoldNoticesFileName))
	if err != nil {
		return holdNoticesFile{}, ErrInvalid
	}
	f := holdNoticesFile{SchemaVersion: holdNoticesSchema}
	if !found {
		return f, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.SchemaVersion != holdNoticesSchema {
		return holdNoticesFile{}, ErrInvalid
	}
	return f, nil
}

func updateHoldNotices(dir string, change func(*holdNoticesFile) bool) error {
	if checkDir(dir) != nil || checkFile(filepath.Join(dir, holdNoticesLock+".lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, holdNoticesLock)
	if err != nil {
		return err
	}
	defer held.Release()
	f, err := loadHoldNotices(dir)
	if err != nil {
		return err
	}
	if !change(&f) {
		return nil
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, HoldNoticesFileName), append(raw, '\n'))
}

func RecordHoldNotice(dir string, n HoldNotice, loop string, standing []string) error {
	return updateHoldNotices(dir, func(f *holdNoticesFile) bool {
		n.Told = []string{loop}
		f.Notices = slices.DeleteFunc(f.Notices, func(old HoldNotice) bool {
			if old.Hold != n.Hold || old.Channel != n.Channel {
				return !slices.Contains(standing, old.Hold)
			}
			for _, id := range old.Told {
				if !slices.Contains(n.Told, id) {
					n.Told = append(n.Told, id)
				}
			}
			return true
		})
		expected := []string{}
		for _, id := range n.Expected {
			if !slices.Contains(n.Told, id) {
				expected = append(expected, id)
			}
		}
		n.Expected = expected
		f.Notices = append(f.Notices, n)
		if extra := len(f.Notices) - maxHoldNotices; extra > 0 {
			f.Notices = slices.Delete(f.Notices, 0, extra)
		}
		return true
	})
}

func TakeHoldNotice(dir, hold, channel, loop string, now, resumed time.Time) (told bool, err error) {
	err = updateHoldNotices(dir, func(f *holdNoticesFile) bool {
		for i, n := range f.Notices {
			if n.Hold != hold || n.Channel != channel {
				continue
			}
			at := slices.Index(n.Expected, loop)
			if at < 0 || n.SentAt.After(now) || now.Sub(n.SentAt) >= HoldNoticeFor || !resumed.Before(n.SentAt) {
				continue
			}
			f.Notices[i].Expected = slices.Delete(n.Expected, at, at+1)
			f.Notices[i].Told = append(n.Told, loop)
			told = true
		}
		return told
	})
	return told && err == nil, err
}
