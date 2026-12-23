package schedule

import (
	"errors"
	"os"
	"path/filepath"
)

const promptsDir = "prompts"

func (st Store) PromptPath(id string) string {
	return filepath.Join(st.Dir, promptsDir, id+".md")
}

func (st Store) WritePrompt(id, text string) error {
	if err := os.MkdirAll(st.Dir, 0o700); err != nil {
		return err
	}
	dir := filepath.Join(st.Dir, promptsDir)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("the prompts folder is not a plain folder")
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	path := st.PromptPath(id)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func (st Store) RemovePrompt(id string) error {
	err := os.Remove(st.PromptPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
