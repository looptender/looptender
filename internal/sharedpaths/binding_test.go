package sharedpaths

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bindingFixture(t *testing.T, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fc3-contract", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
}

func TestSharedPathsBindingFrozenEncodings(t *testing.T) {
	var fixture struct {
		PrefixHex string
		Vectors   []struct{ Name, RawJSON, EncodingHex, FramedHex, SHA256 string }
	}
	bindingFixture(t, "encoding-vectors.json", &fixture)
	if hex.EncodeToString([]byte(bindingPrefix)) != fixture.PrefixHex || len(fixture.Vectors) != 9 {
		t.Fatal("unexpected frozen prefix/vector inventory")
	}
	for _, v := range fixture.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			x, err := parseBindingValue([]byte(v.RawJSON))
			if err != nil {
				t.Fatal(err)
			}
			body, err := bindingBytes(x)
			if err != nil || hex.EncodeToString(body) != v.EncodingHex {
				t.Fatalf("body mismatch: %v", err)
			}
			framed := append([]byte(bindingPrefix), body...)
			if hex.EncodeToString(framed) != v.FramedHex {
				t.Fatal("framing mismatch")
			}
			digest, err := bindingDigest(x)
			if err != nil || digest != v.SHA256 {
				t.Fatalf("digest mismatch: %v", err)
			}
		})
	}
}

func TestSharedPathsBindingOperationDigests(t *testing.T) {
	var ops map[string]json.RawMessage
	bindingFixture(t, "operations.json", &ops)
	var expected map[string]string
	if err := json.Unmarshal(ops["digests"], &expected); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"describe", "validate", "collect"} {
		var response struct{ RequestDigest string }
		if err := json.Unmarshal(ops[mode+"Response"], &response); err != nil {
			t.Fatal(err)
		}
		expected[mode+"Request"] = response.RequestDigest
	}
	collect, err := parseBindingValue(ops["collectRequest"])
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range expected {
		t.Run(name, func(t *testing.T) {
			var value any
			var err error
			if name == "membership" {
				value = collect.(map[string]any)["membership"]
			} else {
				value, err = parseBindingValue(ops[name])
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := bindingDigest(value)
			if err != nil || got != want {
				t.Fatalf("operation binding mismatch: %v", err)
			}
		})
	}
}

func TestSharedPathsBindingRawVectors(t *testing.T) {
	var fixture struct {
		Cases []struct{ Name, UTF8Hex, Expected string }
	}
	bindingFixture(t, "raw-vectors.json", &fixture)
	if len(fixture.Cases) != 19 {
		t.Fatal("unexpected frozen raw inventory")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			raw, err := hex.DecodeString(c.UTF8Hex)
			if err != nil {
				t.Fatal(err)
			}
			_, err = parseBindingValue(raw)
			// These two negatives require exact operation-field validation.
			// Distinct generic keys and null are legal tagged values; accepting
			// them here does not satisfy the fixture's operation-admission result.
			lexicalOnly := c.Name == "case-alias" || c.Name == "null-required"
			wantOK := c.Expected != "reject" || lexicalOnly
			if (err == nil) != wantOK {
				t.Fatalf("lexical admission mismatch: %v", err)
			}
		})
	}
}

func TestSharedPathsBindingUnicode(t *testing.T) {
	for _, raw := range []string{
		`"\ud800"`, `"\udfff"`, `"\ud800\ud800"`, `"\ud800x"`,
		`"\ud800\\udc00"`, `{"\ud800":0}`, `{"a":0,"\u0061":1}`,
		`"\ud800\u0041"`, `{"a":[{"x":1,"x":2}]}`,
	} {
		if _, err := parseBindingValue([]byte(raw)); err == nil {
			t.Fatalf("accepted invalid raw value %q", raw)
		}
	}
	for raw, want := range map[string]string{
		`"\ud83d\ude00"`: "😀", `"\uD83D\uDE00"`: "😀",
		`"\\ud800"`: `\ud800`, `"\""`: `"`, `"\uFFFD"`: "�",
		`"\u0000"`: "\x00", `"é"`: "é",
	} {
		got, err := parseBindingValue([]byte(raw))
		if err != nil || got != want {
			t.Fatalf("valid scalar %q: %v", raw, err)
		}
	}
	for _, raw := range []string{"\v0", "0\u00a0", "\xef\xbb\xbf0", "[0,]", "{\"a\":0,}", "\"\\x41\""} {
		if _, err := parseBindingValue([]byte(raw)); err == nil {
			t.Fatal("accepted non-JSON syntax/whitespace")
		}
	}
}

func TestSharedPathsBindingBounds(t *testing.T) {
	// Input and tagged output have separate ceilings; whitespace consumes only
	// input bytes, while a string's tagged length adds output bytes.
	raw := append([]byte("0"), bytes.Repeat([]byte(" "), wireByteLimit-1)...)
	if _, err := parseBindingValue(raw); err != nil {
		t.Fatal("exact input boundary refused", err)
	}
	if _, err := parseBindingValue(append(raw, ' ')); err == nil {
		t.Fatal("input overflow accepted")
	}
	text := strings.Repeat("x", wireByteLimit-8) // s262136: is eight bytes.
	if body, err := bindingBytes(text); err != nil || len(body) != wireByteLimit {
		t.Fatal("exact output boundary refused", err)
	}
	if body, err := bindingBytes(text + "x"); err == nil || body != nil {
		t.Fatal("output overflow returned bytes")
	}
	for _, depth := range []int{16, 17} {
		raw := strings.Repeat("[", depth-1) + "0" + strings.Repeat("]", depth-1)
		v, err := parseBindingValue([]byte(raw))
		if (err == nil) != (depth == 16) {
			t.Fatal("wrong raw depth admission")
		}
		if depth == 16 {
			if _, err := bindingBytes(v); err != nil {
				t.Fatal(err)
			}
			if _, err := bindingBytes([]any{v}); err == nil {
				t.Fatal("constructed value bypassed depth cap")
			}
		}
	}
	cycle := map[string]any{}
	cycle["self"] = cycle
	for _, v := range []any{float64(1), int64(1), json.Number("1"), []string{"a"}, "\xff", map[string]any{"\xff": nil}, cycle} {
		if got, err := bindingDigest(v); err == nil || got != "" {
			t.Fatal("unsupported/cyclic representation obtained binding")
		}
	}
}

func TestSharedPathsBindingDistinctions(t *testing.T) {
	// These distinctions are important even when a later operation schema
	// refuses one of the values: no coercion may alias their bindings.
	seen := map[string]bool{}
	for _, raw := range []string{`0`, `false`, `null`, `""`, `{}`, `[]`, `{"a":null}`, `{"a":false}`, `"é"`, `"e\u0301"`, `9007199254740992`, `9007199254740993`} {
		v, err := parseBindingValue([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		d, err := bindingDigest(v)
		if err != nil || seen[d] {
			t.Fatal("distinct value bindings collapsed", err)
		}
		seen[d] = true
	}
}
