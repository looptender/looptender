//go:build unix

package textfile

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
)

func TestUnixNoFollowAcquisition(t *testing.T) {
	_, err := openUnixFlags("fictional", func(_ string, flags int, mode uint32) (int, error) {
		if flags&(unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC) != unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC || mode != 0 {
			t.Fatal("unsafe flags")
		}
		return -1, unix.ENOENT
	}, unix.O_NOFOLLOW)
	if !errors.Is(err, ErrNotExist) || !errors.Is(err, ErrOpen) {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "task")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(target, []byte("fictional"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if b, e := ReadRegular(link, 32); e != nil || string(b) != "fictional" {
		t.Fatal("ordinary link changed", e)
	}
	if b, i, e := ReadRegularNoFollow(link, 32); e == nil || b != nil || i != nil {
		t.Fatal("link admitted")
	}
	if b, i, e := ReadRegularNoFollow(target, 32); e != nil || string(b) != "fictional" || i.Mode().Perm() != 0600 {
		t.Fatal("regular refused", e)
	}
}
