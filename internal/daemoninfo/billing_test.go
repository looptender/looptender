package daemoninfo

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/snapshot/snapshottest"
)

const billingStandIn = "stand-in-billing-value-2222"

func rawSnapshot(t *testing.T, dir string) string {
	t.Helper()
	ep, err := readEndpoint(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp4", ep.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, hex.EncodeToString(nonce)+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestStartRecordsInheritedBillingNamesNeverValues(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", billingStandIn)
	t.Setenv("CODEX_API_KEY", billingStandIn)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("EXAMPLE_UNLISTED", billingStandIn)
	dir := t.TempDir()
	s, err := Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t.Setenv("ANTHROPIC_API_KEY", "")
	got, err := Query(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.InheritedBilling == nil || !reflect.DeepEqual(got.InheritedBilling.Names, []string{"ANTHROPIC_API_KEY", "CODEX_API_KEY"}) {
		t.Fatalf("recorded %+v", got.InheritedBilling)
	}
	if raw := rawSnapshot(t, dir); strings.Contains(raw, billingStandIn) || strings.Contains(raw, "EXAMPLE_UNLISTED") || !strings.Contains(raw, "CODEX_API_KEY") {
		t.Fatalf("the daemon's answer carries more than listed names: %s", raw)
	}
	for _, name := range snapshottest.Files(t, dir) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if name != FileName || strings.Contains(string(b), billingStandIn) || strings.Contains(string(b), "API_KEY") {
			t.Fatalf("state directory holds %s: %s", name, b)
		}
	}
}

func TestStartRecordsAnEmptySetAsRecorded(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CODEX_API_KEY", "ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID"} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	s, err := Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := Query(context.Background(), dir)
	if err != nil || got.InheritedBilling == nil || len(got.InheritedBilling.Names) != 0 {
		t.Fatalf("%+v %v", got.InheritedBilling, err)
	}
}

func TestQueryDropsUnlistedBillingNamesAndKeepsAMissingRecordMissing(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.mu.Lock()
	s.snapshot.InheritedBilling = &Inherited{Names: []string{"CODEX_API_KEY", "CODEX_API_KEY=" + billingStandIn, billingStandIn, "CODEX_API_KEY"}}
	s.mu.Unlock()
	got, err := Query(context.Background(), dir)
	if err != nil || got.InheritedBilling == nil || !reflect.DeepEqual(got.InheritedBilling.Names, []string{"CODEX_API_KEY"}) {
		t.Fatalf("%+v %v", got.InheritedBilling, err)
	}
	s.mu.Lock()
	s.snapshot.InheritedBilling = nil
	s.mu.Unlock()
	if got, err = Query(context.Background(), dir); err != nil || got.InheritedBilling != nil {
		t.Fatalf("an older daemon's answer must stay unrecorded: %+v %v", got.InheritedBilling, err)
	}
}

func TestEveryListedNameFitsAnOlderReadersLimit(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CODEX_API_KEY", "ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID"} {
		t.Setenv(name, billingStandIn)
	}
	dir := t.TempDir()
	s, err := Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := Query(context.Background(), dir)
	if err != nil || got.InheritedBilling == nil || len(got.InheritedBilling.Names) != 13 {
		t.Fatalf("%+v %v", got.InheritedBilling, err)
	}
	if raw := rawSnapshot(t, dir); len(raw) > 4096 || strings.Contains(raw, billingStandIn) {
		t.Fatalf("answer is %d bytes", len(raw))
	}
}
