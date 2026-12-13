package recordsign

import (
	"runtime"

	"github.com/looptender/looptender/internal/userdir"
)

const DirName = "records-key"

func DefaultStore() (Store, error) {
	if runtime.GOOS == "windows" {
		return Store{}, ErrUnsupported
	}
	dir, err := userdir.Config(DirName)
	if err != nil {
		return Store{}, err
	}
	s := Store{Dir: dir}
	if runtime.GOOS == "darwin" {
		s.Keychain = SecurityKeychain{}
	}
	return s, nil
}
