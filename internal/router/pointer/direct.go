package pointer

import (
	"bytes"
	"os"
)

type Written struct {
	path          string
	before, after []byte
	mode          os.FileMode
	existed       bool
}

func (w *Written) Undo() error {
	if w == nil {
		return nil
	}
	still := unchanged(w.path, w.after, true)
	if w.existed {
		return replace(w.path, w.before, w.mode, still)
	}
	if err := still(); err != nil {
		return err
	}
	return os.Remove(w.path)
}

func unchanged(path string, want []byte, existed bool) func() error {
	return func() error {
		b, _, exists, err := read(path)
		if err != nil {
			return err
		}
		if exists != existed || !bytes.Equal(b, want) {
			return ErrChanged
		}
		return nil
	}
}

func alreadyDirect(current []byte, rec Record) (Record, bool) {
	rec.Unpointed = true
	if rec.Kind == KindCodex {
		rec.Written = digest(codexProfile(CodexProviderURL, Unpointed))
		return rec, digest(current) == rec.Written
	}
	rec.Written, rec.Pointed, rec.OriginalDigest, rec.Inserted = "", "", "", nil
	is, err := ours(current, rec)
	return rec, err == nil && is
}

func DirectFile(path string, rec Record, clients *Clients, client string) (Record, *Written, error) {
	b, mode, exists, err := read(path)
	if err != nil {
		return rec, nil, err
	}
	if !exists {
		return rec, nil, ErrChanged
	}
	out, next, err := Unpoint(b, rec)
	if err != nil {
		direct, is := alreadyDirect(b, rec)
		if !is {
			return rec, nil, err
		}
		return direct, nil, clients.Rotate(client)
	}
	if err := clients.Rotate(client); err != nil {
		return rec, nil, err
	}
	if err := replace(path, out, mode, unchanged(path, b, true)); err != nil {
		return rec, nil, err
	}
	return next, &Written{path: path, before: b, after: out, mode: mode, existed: true}, nil
}

func RepointFile(path string, rec Record, p Pointer) (Record, *Written, error) {
	b, mode, exists, err := read(path)
	if err != nil {
		return rec, nil, err
	}
	base := b
	if exists {
		if base, _, err = Remove(b, rec); err != nil {
			return rec, nil, err
		}
	}
	out, next, err := Point(base, p)
	if err != nil {
		return rec, nil, err
	}
	if err := replace(path, out, 0o600, unchanged(path, b, exists)); err != nil {
		return rec, nil, err
	}
	return next, &Written{path: path, before: b, after: out, mode: mode, existed: exists}, nil
}
