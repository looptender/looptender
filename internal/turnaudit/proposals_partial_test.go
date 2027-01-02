//go:build linux

package turnaudit

import (
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

func TestWriteProposalsRewritesAfterAFailedWrite(t *testing.T) {
	dir := t.TempDir()
	findings := func() []Finding {
		return []Finding{{TurnID: "fictional", Kind: KindCorrection, Standing: true, Claim: "Keep replies short."}}
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 16, Max: old.Max}); err != nil {
		t.Fatal(err)
	}
	_, _, werr := WriteProposals(dir, findings())
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	if werr == nil {
		t.Fatal("the limited write succeeded")
	}
	retried := findings()
	written, existing, err := WriteProposals(dir, retried)
	if err != nil || written != 1 || existing != 0 {
		t.Fatalf("retry wrote %d, found %d, %v", written, existing, err)
	}
	b, err := os.ReadFile(retried[0].Proposal)
	if err != nil || !strings.Contains(string(b), "Keep replies short.") {
		t.Fatalf("proposal = %q, %v", b, err)
	}
}
