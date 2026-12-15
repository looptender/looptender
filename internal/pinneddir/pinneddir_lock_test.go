package pinneddir

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentLockOpensAllSucceed(t *testing.T) {
	for n := 0; n < 50; n++ {
		root := realTempDir(t)
		store := filepath.Join(root, "store")
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				d, err := Open(store, true)
				if err != nil {
					t.Error(err)
					return
				}
				defer d.Close()
				f, err := d.OpenLock("example.lock")
				if err != nil {
					t.Errorf("open lock: %v", err)
					return
				}
				f.Close()
			}()
		}
		wg.Wait()
	}
}
