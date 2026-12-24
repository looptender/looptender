package login

import (
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

const maxCredentialBytes = 64 << 10

func readPrivateFile(path string, ownUID int) ([]byte, error) {
	return readCheckedFile(path, ownUID, true)
}

func readRegularFile(path string, ownUID int) ([]byte, error) {
	return readCheckedFile(path, ownUID, false)
}

func readCheckedFile(path string, ownUID int, requirePrivate bool) ([]byte, error) {
	return readCheckedFileCapped(path, ownUID, requirePrivate, maxCredentialBytes)
}

func readCappedFile(path string, ownUID int, limit int64) ([]byte, error) {
	return readCheckedFileCapped(path, ownUID, false, limit)
}

func readCheckedFileCapped(path string, ownUID int, requirePrivate bool, limit int64) ([]byte, error) {
	dirPath := filepath.Dir(path)
	dirInfo, err := os.Lstat(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, ErrUnavailable
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, ErrUntrustedFile
	}
	if dirInfo.Mode().Perm()&0o022 != 0 || !sameOwner(dirInfo, ownUID) {
		return nil, ErrUntrustedFile
	}

	st, err := snapshot.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, ErrUnavailable
	}
	if !st.Mode().IsRegular() {
		return nil, ErrUntrustedFile
	}
	if !sameOwner(st, ownUID) || (requirePrivate && st.Mode().Perm()&0o077 != 0) {
		return nil, ErrUntrustedFile
	}
	if st.Size() > limit {
		return nil, ErrInvalid
	}

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, ErrUnavailable
	}
	defer f.Close()

	fst, err := f.Stat()
	if err != nil || !os.SameFile(st, fst) || !fst.Mode().IsRegular() || !sameOwner(fst, ownUID) || (requirePrivate && fst.Mode().Perm()&0o077 != 0) {
		return nil, ErrUntrustedFile
	}

	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, ErrUnavailable
	}
	if int64(len(b)) > limit {
		return nil, ErrInvalid
	}
	return b, nil
}
