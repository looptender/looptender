package scenario

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBuiltBinaryCannotSkipTheFlush(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("not run: reading the binary's symbols needs the Go toolchain, which is not on PATH")
	}
	out, err := exec.Command("go", "tool", "nm", keepgoingBin).Output()
	if err != nil {
		t.Fatalf("go tool nm: %v", err)
	}
	symbols := string(out)
	const pkg = "github.com/looptender/looptender/internal/snapshot."
	if !strings.Contains(symbols, pkg+"skipSync") {
		t.Fatalf("the built binary has no %sskipSync symbol: the flush helper is not linked in, or the binary is stripped and cannot be checked", pkg)
	}
	if strings.Contains(symbols, pkg+"SkipSyncInTests") {
		t.Fatal("the built keepgoing binary contains snapshot.SkipSyncInTests: something in the command can turn the flush off")
	}
	if strings.Contains(symbols, " testing.testBinary") {
		t.Fatal("the built keepgoing binary links testing.testBinary")
	}
}
