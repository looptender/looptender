package turnaudit

import (
	"os"
	"testing"

	"github.com/looptender/looptender/internal/testaccess"
)

func TestCallFolderKeepsInstructionsPrivateAndOutOfTheWorkFolder(t *testing.T) {
	f, err := newCallFolder(SystemPrompt)
	if err != nil {
		t.Fatal(err)
	}
	testaccess.Private(t, f.instructions)
	if content, err := os.ReadFile(f.instructions); err != nil || string(content) != SystemPrompt {
		t.Errorf("instructions %q, %v", content, err)
	}
	if entries, err := os.ReadDir(f.work); err != nil || len(entries) != 0 {
		t.Errorf("work folder has %v, %v", entries, err)
	}
	f.remove()
	if _, err := os.Stat(f.root); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}
