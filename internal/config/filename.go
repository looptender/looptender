package config

import (
	"errors"
	"os"
)

const (
	FileName       = "looptender.yaml"
	LegacyFileName = "keepgoing.yaml"
)

var ErrDefaultAmbiguous = errors.New("both " + FileName + " and " + LegacyFileName + " are in this directory; choose one with -c")

const DefaultHelp = "default ./" + FileName + ", or ./" + LegacyFileName + " when only that is there"

func DefaultPath() (string, error) {
	current, legacy := present(FileName), present(LegacyFileName)
	switch {
	case current && legacy:
		a, aerr := os.Stat(FileName)
		b, berr := os.Stat(LegacyFileName)
		if aerr == nil && berr == nil && os.SameFile(a, b) {
			if isLink(FileName) && !isLink(LegacyFileName) {
				return LegacyFileName, nil
			}
			return FileName, nil
		}
		return "", ErrDefaultAmbiguous
	case legacy:
		return LegacyFileName, nil
	}
	return FileName, nil
}

func present(name string) bool {
	_, err := os.Lstat(name)
	return err == nil
}

func isLink(name string) bool {
	info, err := os.Lstat(name)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}
