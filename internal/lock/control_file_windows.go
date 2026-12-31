package lock

import (
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

func moveControlUnlessFile(root *os.Root, from, to string) error {
	return snapshot.MoveUnlessRegular(filepath.Join(root.Name(), from), filepath.Join(root.Name(), to))
}
