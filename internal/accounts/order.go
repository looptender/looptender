package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const OrderFileName = "display-order.json"

const maxOrderBytes = 64 << 10

type orderFile struct {
	SchemaVersion int      `json:"schemaVersion"`
	IDs           []string `json:"ids"`
}

func LoadOrder(dir string) ([]string, error) {
	if checkDir(dir) != nil {
		return nil, ErrInvalid
	}
	p := filepath.Join(dir, OrderFileName)
	st, err := snapshot.LstatRecord(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Mode()&os.ModeSymlink != 0 || st.Size() > maxOrderBytes {
		return nil, ErrInvalid
	}
	opened, err := snapshot.OpenRecord(p)
	if err != nil {
		return nil, ErrInvalid
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil || !config.PrivateFile(info) || info.Size() > maxOrderBytes {
		return nil, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(opened, maxOrderBytes+1))
	if err != nil || len(raw) > maxOrderBytes {
		return nil, ErrInvalid
	}
	var o orderFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&o) != nil || d.Decode(new(any)) != io.EOF || o.SchemaVersion != 1 || o.IDs == nil || len(o.IDs) > MaxEntries {
		return nil, ErrInvalid
	}
	seen := map[string]bool{}
	for _, id := range o.IDs {
		if !validToken(id) || seen[id] {
			return nil, ErrInvalid
		}
		seen[id] = true
	}
	return o.IDs, nil
}

func Ordered(f File, saved []string) []string {
	in := map[string]bool{}
	for _, e := range f.Entries {
		in[e.ID] = true
	}
	out := make([]string, 0, len(f.Entries))
	placed := map[string]bool{}
	for _, id := range saved {
		if in[id] && !placed[id] {
			out = append(out, id)
			placed[id] = true
		}
	}
	for _, e := range f.Entries {
		if !placed[e.ID] {
			out = append(out, e.ID)
		}
	}
	return out
}

func SetOrder(dir string, ids []string) ([]string, error) {
	if checkDir(dir) != nil || len(ids) > MaxEntries {
		return nil, ErrInvalid
	}
	if checkFile(filepath.Join(dir, "display-order.lock")) != nil {
		return nil, ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "display-order")
	if err != nil {
		return nil, err
	}
	defer held.Release()
	f, err := Load(dir)
	if err != nil {
		return nil, err
	}
	saved, err := LoadOrder(dir)
	if err != nil {
		saved = nil
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validToken(id) || seen[id] || Find(&f, id) == nil {
			return nil, ErrChanged
		}
		seen[id] = true
	}
	current := Ordered(f, saved)
	out := append([]string{}, ids...)
	for _, id := range current {
		if !seen[id] {
			out = append(out, id)
		}
	}
	raw, err := json.Marshal(orderFile{SchemaVersion: 1, IDs: out})
	if err != nil || len(raw) > maxOrderBytes {
		return nil, ErrInvalid
	}
	if err := control.WritePrivateFile(filepath.Join(dir, OrderFileName), append(raw, '\n')); err != nil {
		return nil, ErrInvalid
	}
	return out, nil
}

func ResetOrder(dir string) error {
	if checkDir(dir) != nil {
		return ErrInvalid
	}
	if checkFile(filepath.Join(dir, "display-order.lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "display-order")
	if err != nil {
		return err
	}
	defer held.Release()
	if err := snapshot.Remove(filepath.Join(dir, OrderFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrInvalid
	}
	return nil
}

func SortCards(v *View, order []string) {
	if v == nil || len(order) == 0 || len(v.Cards) < 2 {
		return
	}
	rank := map[string]int{}
	for i, id := range order {
		rank[id] = i
	}
	cards := make([]Card, 0, len(v.Cards))
	var rest []Card
	byID := map[string]Card{}
	for _, c := range v.Cards {
		if _, ok := rank[c.ID]; ok {
			byID[c.ID] = c
		} else {
			rest = append(rest, c)
		}
	}
	for _, id := range order {
		if c, ok := byID[id]; ok {
			cards = append(cards, c)
		}
	}
	v.Cards = append(cards, rest...)
}
