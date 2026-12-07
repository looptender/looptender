package control

import (
	"os"

	"github.com/looptender/looptender/internal/snapshot"
)

func WritePrivateFile(path string, data []byte) error {
	return writeAtomicSync(path, data, 0o600, true)
}

func OpenPrivateSnapshot(path string) (*os.File, error) { return snapshot.OpenRecord(path) }
