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

// OrderFileName holds the order a person chose for showing catalog entries.
// It is its own private file beside the catalog, not a catalog field: the
// catalog refuses unknown fields, so an older build would stop reading a
// catalog that carried it, and changing the order must not touch an entry's
// revision or binding. Display order is presentation only: no route order,
// loop or preference reads it.
const OrderFileName = "display-order.json"

const maxOrderBytes = 64 << 10

type orderFile struct {
	SchemaVersion int      `json:"schemaVersion"`
	IDs           []string `json:"ids"`
}

// LoadOrder returns the saved display order, or nil when none is saved. IDs
// no longer in the catalog stay in the file until the next save and are
// ignored by Ordered.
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

// Ordered lists every catalog entry's ID in display order: the saved IDs
// still in the catalog first, in their saved order, then the rest in catalog
// order, so a new entry appears last.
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

// SetOrder saves ids, which must name each catalog entry at most once, as the
// display order; entries it leaves out keep their current relative order
// after it. It reads the catalog but never writes it, so no entry's revision,
// binding or evidence changes. It returns the full order saved.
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
		// An unreadable order is replaced, never merged.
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

// ResetOrder removes the saved order, so entries show in catalog order.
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
	// snapshot.Remove also removes the record marker WritePrivateFile leaves
	// on Windows; with it left behind, LoadOrder reads the order as unreadable.
	if err := snapshot.Remove(filepath.Join(dir, OrderFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrInvalid
	}
	return nil
}

// SortCards puts v's cards in display order. A card whose ID the order does
// not name keeps its place relative to the others after the named ones.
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
