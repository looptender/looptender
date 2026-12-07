package accounts

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const LoginsName = "account-logins.json"

const loginDefinition = "looptender login fingerprint v1"

type LoginMark struct {
	Fingerprint string    `json:"fingerprint"`
	At          time.Time `json:"at"`
}

type LoginEntry struct {
	ID       string     `json:"id"`
	Last     LoginMark  `json:"last"`
	Previous *LoginMark `json:"previous,omitempty"`
}

type loginsFile struct {
	SchemaVersion int          `json:"schemaVersion"`
	Entries       []LoginEntry `json:"entries"`
}

func LoginFingerprint(f File, provider, identity string) string {
	key, err := hex.DecodeString(f.Salt)
	identity = strings.TrimSpace(identity)
	if err != nil || len(key) == 0 || identity == "" {
		return ""
	}
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(loginDefinition + "\n" + provider + "\n" + identity))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func LoadLogins(dir string) (map[string]LoginEntry, error) {
	out := map[string]LoginEntry{}
	if checkDir(dir) != nil {
		return out, ErrInvalid
	}
	r, err := snapshot.OpenRecord(filepath.Join(dir, LoginsName))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, ErrInvalid
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil || len(b) > MaxBytes {
		return out, ErrInvalid
	}
	var f loginsFile
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || f.SchemaVersion != 1 {
		return out, ErrInvalid
	}
	for _, e := range f.Entries {
		out[e.ID] = e
	}
	return out, nil
}

func RecordLogin(dir, id, fingerprint string, at time.Time) error {
	if fingerprint == "" || checkDir(dir) != nil {
		return ErrInvalid
	}
	l, err := lock.AcquireNamed(dir, "accounts")
	if err != nil {
		return err
	}
	defer l.Release()
	f, err := Load(dir)
	if err != nil {
		return err
	}
	have, err := LoadLogins(dir)
	if err != nil {
		have = map[string]LoginEntry{}
	}
	e := have[id]
	e.ID = id
	if e.Last.Fingerprint != "" && e.Last.Fingerprint != fingerprint {
		prev := e.Last
		e.Previous = &prev
	}
	e.Last = LoginMark{Fingerprint: fingerprint, At: at.UTC()}
	have[id] = e
	out := loginsFile{SchemaVersion: 1, Entries: []LoginEntry{}}
	for _, c := range f.Entries {
		if x, ok := have[c.ID]; ok {
			out.Entries = append(out.Entries, x)
		}
	}
	b, err := json.Marshal(out)
	if err != nil || len(b) > MaxBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, LoginsName), append(b, '\n'))
}

type LoginView struct {
	State       string     `json:"state"`
	Text        string     `json:"text"`
	SameAs      []string   `json:"sameAs,omitempty"`
	CheckedAt   time.Time  `json:"checkedAt"`
	ChangedFrom *time.Time `json:"changedFrom,omitempty"`
}

func AttachLogins(v *View, logins map[string]LoginEntry) {
	for i := range v.Cards {
		c := &v.Cards[i]
		e, ok := logins[c.ID]
		if !ok || e.Last.Fingerprint == "" {
			continue
		}
		lv := &LoginView{State: "checked", Text: "Login checked " + e.Last.At.Format("2006-01-02") + "; the same as no other entry.", CheckedAt: e.Last.At}
		for j := range v.Cards {
			o := v.Cards[j]
			if j != i && o.Provider == c.Provider && logins[o.ID].Last.Fingerprint == e.Last.Fingerprint {
				lv.SameAs = append(lv.SameAs, o.Label)
			}
		}
		if len(lv.SameAs) > 0 {
			lv.State, lv.Text = "same_as", "Same login as "+strings.Join(lv.SameAs, ", ")+"."
		}
		if p := e.Previous; p != nil {
			at := p.At
			lv.ChangedFrom = &at
			changed := "A different login than when checked on " + p.At.Format("2006-01-02") + "."
			if lv.State == "same_as" {
				lv.Text = changed + " " + lv.Text
			} else {
				lv.State, lv.Text = "changed", changed
			}
		}
		c.Login = lv
	}
}
