package daemoninfo

import (
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/snapshot/snapshottest"
)

func TestEndpointSnapshotSavesWhileReadersPoll(t *testing.T) {
	dir := t.TempDir()
	first, err := Start(dir, "example-build", true)
	if err != nil {
		t.Fatal(err)
	}
	first.listener.Close()
	<-first.done
	read := func() error { _, _ = readEndpoint(filepath.Join(dir, FileName)); return nil }
	var servers []*Server
	snapshottest.ReadersPoll(t, 40, read, func(int) error {
		s, err := Start(dir, "example-build", true)
		if err == nil {
			servers = append(servers, s)
		}
		return err
	})
	for _, s := range servers {
		s.Close()
	}
}
