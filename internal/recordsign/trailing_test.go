package recordsign

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestCheckRefusesBytesAfterTheBundle(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	record := []byte("fictional record")
	bundle, err := Sign(&Key{priv: priv}, record, Implementation{Version: "v0.0.0", Commit: strings.Repeat("a", 40)}, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Check(append(slices.Clone(bundle), '\n'), record); err != nil {
		t.Fatalf("trailing newline: %v", err)
	}
	for _, tail := range []string{"x", "{}", "}", "]", "}garbage"} {
		if _, err := Check(append(slices.Clone(bundle), tail...), record); !errors.Is(err, ErrBundleShape) {
			t.Errorf("tail %q: %v", tail, err)
		}
	}
}
