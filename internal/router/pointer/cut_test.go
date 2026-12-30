package pointer

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

const keyedSettings = "{\n  \"env\": {\n    \"ANTHROPIC_API_KEY\": \"made-up-api-key\",\n    \"ANTHROPIC_CUSTOM_HEADERS\": \"X-Example: made-up-header\"\n  }\n}\n"

const keyedPointed = "{\n  \"env\": {\n    \"ANTHROPIC_API_KEY\": \"made-up-api-key\",\n    \"ANTHROPIC_CUSTOM_HEADERS\": \"X-Example: made-up-header\\nX-Looptender-Client: made-up-client-secret\",\n    \"ANTHROPIC_BASE_URL\": \"https://127.0.0.1:47000\",\n    \"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL\": \"1\",\n    \"NODE_EXTRA_CA_CERTS\": \"/home/example/.local/state/looptender/router/front-cert.pem\"\n  }\n}\n"

func earlierRecord(t *testing.T, original, pointed string, unpointed bool) Record {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"original": []byte(original), "written": digest([]byte(pointed)), "baseUrl": made.BaseURL, "trustFile": made.TrustFile,
		"secretDigest": digest([]byte(made.Secret)), "headersBefore": "X-Example: made-up-header", "hadHeaders": true, "hadEnv": true, "unpointed": unpointed,
	})
	if err != nil {
		t.Fatal(err)
	}
	var rec Record
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func wantNoCopy(t *testing.T, what string, rec Record) {
	t.Helper()
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"made-up-api-key", "made-up-header", made.Secret, base64.StdEncoding.EncodeToString([]byte(keyedSettings))[:40]} {
		if strings.Contains(string(b), v) {
			t.Errorf("%s: the record holds %q: %s", what, v, b)
		}
	}
	if rec.Written != "" {
		t.Errorf("%s: a digest under the earlier name, with no copy to restore: %s", what, b)
	}
}

func TestARecordHoldsNoValueOfTheSettings(t *testing.T) {
	pointed, rec, err := Point([]byte(keyedSettings), made)
	if err != nil || string(pointed) != keyedPointed {
		t.Fatalf("%v\n%s\nwant\n%s", err, pointed, keyedPointed)
	}
	wantNoCopy(t, "pointed", rec)
	direct, rec2, err := Unpoint(pointed, rec)
	if err != nil {
		t.Fatal(err)
	}
	wantNoCopy(t, "direct", rec2)
	for name, original := range layouts {
		p := made
		if name == "own certificate bundle" {
			p.TrustFile = ""
		}
		if _, rec, err := Point([]byte(original), p); err != nil || original != "" && (rec.OriginalDigest == "" || !onlyInserted(rec.Inserted)) {
			t.Errorf("%s: %v %+v", name, err, rec)
		}
	}
	for name, spoil := range map[string]func(*Record){
		"another digest":         func(r *Record) { r.OriginalDigest = digest([]byte("other")) },
		"a range past the end":   func(r *Record) { r.Inserted = []Cut{{At: len(direct) - 1, Len: 9}} },
		"ranges out of order":    func(r *Record) { r.Inserted = []Cut{{At: 9, Len: 9}, {At: 1, Len: 1}} },
		"a length past any file": func(r *Record) { r.Inserted = []Cut{{At: 3, Len: math.MaxInt}} },
		"a negative place":       func(r *Record) { r.Inserted = []Cut{{At: -4, Len: 2}} },
		"no ranges":              func(r *Record) { r.Inserted, r.OriginalDigest = nil, "" },
	} {
		early := rec
		spoil(&early)
		if again, next, err := Unpoint(pointed, early); err != nil || string(again) != string(direct) {
			t.Errorf("%s, before Unpoint: %v\n%s", name, err, again)
		} else if out, _, err := Remove(again, next); err != nil || string(out) != keyedSettings {
			t.Errorf("%s, after Unpoint: %v\n%s", name, err, out)
		}
		bad := rec2
		spoil(&bad)
		out, absent, err := Remove(direct, bad)
		if err != nil || absent || string(out) != keyedSettings {
			t.Errorf("%s: %v %v\n%s", name, absent, err, out)
		}
	}
}

func TestAnEarlierRecordStillRestores(t *testing.T) {
	keyedDirect := strings.NewReplacer(made.BaseURL, ProviderURL, made.Secret, Unpointed).Replace(keyedPointed)
	for _, c := range []struct {
		name, settings string
		unpointed      bool
	}{{"pointed", keyedPointed, false}, {"direct", keyedDirect, true}} {
		rec := earlierRecord(t, keyedSettings, c.settings, c.unpointed)
		if out, absent, err := Remove([]byte(c.settings), rec); err != nil || absent || string(out) != keyedSettings {
			t.Errorf("%s: %v\n%s", c.name, err, out)
		}
		next := WithoutCopy([]byte(c.settings), rec)
		wantNoCopy(t, c.name+", rewritten", next)
		if next.OriginalDigest == "" {
			t.Errorf("%s: rewritten without what restores it: %+v", c.name, next)
		}
		if out, absent, err := Remove([]byte(c.settings), next); err != nil || absent || string(out) != keyedSettings {
			t.Errorf("%s, rewritten: %v\n%s", c.name, err, out)
		}
		edited := strings.Replace(c.settings, "made-up-api-key", "another-key", 1)
		next = WithoutCopy([]byte(edited), rec)
		wantNoCopy(t, c.name+", edited", next)
		for _, r := range []Record{rec, next} {
			if out, _, err := Remove([]byte(edited), r); err != nil || string(out) != strings.Replace(keyedSettings, "made-up-api-key", "another-key", 1) {
				t.Errorf("%s, edited: %v\n%s", c.name, err, out)
			}
		}
	}
	direct, rec, err := Unpoint([]byte(keyedPointed), earlierRecord(t, keyedSettings, keyedPointed, false))
	if err != nil || string(direct) != keyedDirect {
		t.Fatalf("%v\n%s", err, direct)
	}
	if out, _, err := Remove(direct, rec); err != nil || string(out) != keyedSettings {
		t.Fatalf("after Unpoint: %v\n%s", err, out)
	}
}

func TestAnEarlierRecordIsKeptWhenOnlyItsCopyRestoresTheFile(t *testing.T) {
	for name, was := range map[string]string{
		"a blank line between headers": `"X-Example: made-up-header\n\nX-Other: 1"`,
		"an escaped letter":            `"X-Example: made-up-h\u00e9ader"`,
		"an escaped slash":             `"X-Example: made-up\/header"`,
	} {
		original := strings.Replace(keyedSettings, `"X-Example: made-up-header"`, was, 1)
		var headers string
		if err := json.Unmarshal([]byte(was), &headers); err != nil {
			t.Fatal(err)
		}
		written := string(quoted(strings.Join(append(withoutOurs(headers), headerLine(made.Secret)), "\n")))
		pointed := strings.Replace(keyedPointed, `"X-Example: made-up-header\nX-Looptender-Client: made-up-client-secret"`, written, 1)
		direct := strings.NewReplacer(made.BaseURL, ProviderURL, made.Secret, Unpointed).Replace(pointed)
		for _, c := range []struct {
			settings  string
			unpointed bool
		}{{pointed, false}, {direct, true}} {
			next := WithoutCopy([]byte(c.settings), earlierRecord(t, original, c.settings, c.unpointed))
			if out, absent, err := Remove([]byte(c.settings), next); err != nil || absent || string(out) != original {
				t.Errorf("%s, unpointed %v: %v\n%s\nwant\n%s", name, c.unpointed, err, out, original)
			}
		}
		out, rec, err := Point([]byte(original), made)
		if err != nil {
			t.Fatal(err)
		}
		wantNoCopy(t, name, rec)
		if back, _, err := Remove(out, rec); err != nil || string(back) != original {
			t.Errorf("%s, pointed by this build: %v\n%s", name, err, back)
		}
	}
}
