package turnaudit

import (
	"os"
	"path/filepath"
	"time"
)

const (
	removeTries = 40
	removePause = 50 * time.Millisecond
)

type callFolder struct {
	root, work, instructions string
}

func newCallFolder(system string) (callFolder, error) {
	root, err := os.MkdirTemp("", "looptender-turn-audit-")
	if err != nil {
		return callFolder{}, err
	}
	f := callFolder{root: root, work: filepath.Join(root, "work"), instructions: filepath.Join(root, "instructions.txt")}
	if err := f.fill(system); err != nil {
		f.remove()
		return callFolder{}, err
	}
	return f, nil
}

func (f callFolder) fill(system string) error {
	if err := restrictToUser(f.root); err != nil {
		return err
	}
	if err := os.Mkdir(f.work, 0o700); err != nil {
		return err
	}
	return os.WriteFile(f.instructions, []byte(system), 0o600)
}

func (f callFolder) remove() {
	for try := 0; os.RemoveAll(f.root) != nil && try < removeTries; try++ {
		time.Sleep(removePause)
	}
}
