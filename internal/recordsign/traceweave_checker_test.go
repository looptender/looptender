package recordsign

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTraceweaveCheckerAcceptsAndRefuses(t *testing.T) {
	spec := os.Getenv("TRACEWEAVE_SPEC_DIR")
	if spec == "" {
		t.Skip("set TRACEWEAVE_SPEC_DIR to a clone of traceweave-spec at " + SpecCommit)
	}
	checker := filepath.Join(spec, "tools", "check_registration_bundle.py")
	dir := t.TempDir()
	record := []byte(`{"base":{"commit":"1111111111111111111111111111111111111111"},"draft":true,"lane":"docs","loop":"example-coordinator","recordVersion":"looptender-lane-record-draft-1"}`)
	seed := bytes.Repeat([]byte{9}, 32)
	k := &Key{priv: ed25519.NewKeyFromSeed(seed)}
	bundle, err := Sign(k, record, exampleImpl, bytes.NewReader(bytes.Repeat([]byte{0x42}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	changed := bytes.Clone(record)
	changed[len(changed)-3] ^= 1
	var b Bundle
	json.Unmarshal(bundle, &b)
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)).Public().(ed25519.PublicKey)
	b.VerificationMaterial.PublicKeys[0] = PublicKeyEntry{KeyID: keyID(other), Alg: "ed25519", PublicKeyHex: hex.EncodeToString(other)}
	b.Envelope.Signatures[0].KeyID = keyID(other)
	wrongKey, _ := json.Marshal(b)
	cases := []struct {
		name   string
		bundle []byte
		record []byte
		want   int
	}{
		{"accepted", bundle, record, 0},
		{"changed-record-byte", bundle, changed, 1},
		{"wrong-key", wrongKey, record, 1},
		{"truncated-bundle", bundle[:len(bundle)/2], record, 1},
	}
	for _, c := range cases {
		bp := put(c.name+".bundle.json", c.bundle)
		rp := put(c.name+".record.json", c.record)
		cmd := exec.Command("python3", "-I", "-B", checker, "--json", "--artifact", "0="+rp, bp)
		cmd.Dir = t.TempDir()
		done := make(chan struct{})
		var out []byte
		go func() { out, _ = cmd.CombinedOutput(); close(done) }()
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			cmd.Process.Kill()
			t.Fatalf("%s: the checker did not finish", c.name)
		}
		if got := cmd.ProcessState.ExitCode(); got != c.want {
			t.Errorf("%s: exit %d, want %d\n%s", c.name, got, c.want, out)
		}
		t.Logf("%s: exit %d\n%s", c.name, cmd.ProcessState.ExitCode(), out)
	}
}
