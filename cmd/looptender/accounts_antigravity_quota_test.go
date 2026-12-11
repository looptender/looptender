package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const antigravityUsageFixture = `{
  "conversation_id": "",
  "status": "SUCCESS",
  "response": "unused prose",
  "duration_seconds": 0,
  "num_turns": 0,
  "usage": {"input_tokens": 0, "output_tokens": 0, "thinking_tokens": 0, "cache_read_tokens": 0, "total_tokens": 0},
  "command": {
    "name": "usage",
    "data": {
      "description": "Within each group, models share a weekly limit and a 5-hour limit.",
      "groups": [
        {
          "name": "Gemini Models",
          "description": "Gemini models",
          "buckets": [
            {"id": "gemini-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 0.75, "reset_time": "2026-11-26T23:56:55Z"},
            {"id": "gemini-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 1, "reset_time": "2026-11-20T04:56:55Z"}
          ]
        },
        {
          "name": "Claude and GPT models",
          "description": "Partner models",
          "buckets": [
            {"id": "3p-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 0.5, "reset_time": "2026-11-26T23:56:55Z"},
            {"id": "3p-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 0.1, "reset_time": "2026-11-20T04:56:55Z"}
          ]
        }
      ]
    }
  }
}`

func TestAccountAntigravityQuotaParse(t *testing.T) {
	d, reason := accountAntigravityQuotaParse([]byte(antigravityUsageFixture), nil)
	if reason != "" || d == nil || len(d.Buckets) != 4 || d.Partial || d.Omitted != 0 {
		t.Fatalf("parse: reason=%q details=%+v", reason, d)
	}
	by := map[string]float64{}
	for _, b := range d.Buckets {
		if len(b.Windows) != 1 || b.Windows[0].DurationMinutes == nil {
			t.Fatalf("bucket %s windows=%v", b.Key, b.Windows)
		}
		by[b.Key] = b.Windows[0].UsedPercent
	}
	if by["gemini-weekly"] != 25 || by["gemini-5h"] != 0 || by["3p-weekly"] != 50 || by["3p-5h"] != 90 {
		t.Fatalf("used percents: %#v", by)
	}
}

func TestAccountAntigravityQuotaParseErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		err  error
		want string
	}{
		{"timeout", nil, context.DeadlineExceeded, "timeout"},
		{"cancelled", nil, context.Canceled, "cancelled"},
		{"output limit", nil, errAntigravityQuotaOutputLimit, "schema_unavailable"},
		{"exit", nil, &exec.ExitError{}, "quota_unavailable"},
		{"other", nil, errors.New("boom"), "status_unavailable"},
		{"bad json", []byte(`{`), nil, "schema_unavailable"},
		{"wrong command", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"models","data":{}}}`), nil, "schema_unavailable"},
		{"non-success status", []byte(`{"status":"ERROR","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"missing status", []byte(`{"num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"nonzero num_turns", []byte(`{"status":"SUCCESS","num_turns":1,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"missing num_turns", []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"missing remaining_fraction", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"null remaining_fraction", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":null,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"bad fraction > 1", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1.5,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"bad fraction < 0", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":-0.1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"wrong window", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"weekly","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "schema_unavailable"},
		{"no groups", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[]}}}`), nil, "schema_unavailable"},
		{"only unknown bucket", []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"future-bucket","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55Z"}]}]}}}`), nil, "no_windows"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, reason := accountAntigravityQuotaParse(tc.raw, tc.err)
			if d != nil || reason != tc.want {
				t.Fatalf("got details=%v reason=%q want %q", d, reason, tc.want)
			}
		})
	}
}

func TestAccountAntigravityQuotaParseUnknownExtraBucketSetsPartialAndOmitted(t *testing.T) {
	raw := []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0.8,"reset_time":"2026-11-20T04:56:55Z"},{"id":"future-bucket","window":"monthly","remaining_fraction":0.5,"reset_time":"2026-12-01T00:00:00Z"}]}]}}}`)
	d, reason := accountAntigravityQuotaParse(raw, nil)
	if reason != "" || d == nil || len(d.Buckets) != 1 || !d.Partial || d.Omitted != 1 {
		t.Fatalf("got details=%+v reason=%q", d, reason)
	}
}

func TestAccountAntigravityQuotaParseResetTimezone(t *testing.T) {
	raw := []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T04:56:55+07:00"}]}]}}}`)
	d, reason := accountAntigravityQuotaParse(raw, nil)
	if reason != "" || d == nil || len(d.Buckets) != 1 || d.Buckets[0].Windows[0].ResetsAt == nil {
		t.Fatalf("parse: %q %#v", reason, d)
	}
	want := time.Date(2026, 11, 19, 21, 56, 55, 0, time.UTC)
	if !d.Buckets[0].Windows[0].ResetsAt.Equal(want) {
		t.Fatalf("reset %s want %s", d.Buckets[0].Windows[0].ResetsAt, want)
	}
}

const antigravityUnusedBucketsFixture = `{
  "conversation_id": "",
  "status": "SUCCESS",
  "response": "unused prose",
  "duration_seconds": 0,
  "num_turns": 0,
  "command": {
    "name": "usage",
    "data": {
      "groups": [
        {"name": "Gemini Models", "buckets": [
          {"id": "gemini-weekly", "window": "weekly", "remaining_fraction": 0.62, "reset_time": "2031-04-09T10:15:00Z"},
          {"id": "gemini-5h", "window": "5h", "remaining_fraction": 0.4, "reset_time": "2031-04-05T14:15:00Z"}
        ]},
        {"name": "Claude and GPT models", "buckets": [
          {"id": "3p-weekly", "window": "weekly", "remaining_fraction": 1, "reset_time": "1970-01-01T00:00:00Z"},
          {"id": "3p-5h", "window": "5h", "remaining_fraction": 1, "reset_time": "1970-01-01T00:00:00Z"}
        ]}
      ]
    }
  }
}`

func TestAccountAntigravityQuotaParseUnusedBucketsHaveNoReset(t *testing.T) {
	d, reason := accountAntigravityQuotaParse([]byte(antigravityUnusedBucketsFixture), nil)
	if reason != "" || d == nil || len(d.Buckets) != 4 || d.Partial || d.Omitted != 0 {
		t.Fatalf("parse: reason=%q details=%+v", reason, d)
	}
	for _, b := range d.Buckets {
		w := b.Windows[0]
		switch b.Key {
		case "3p-weekly", "3p-5h":
			if w.ResetsAt != nil || w.UsedPercent != 0 {
				t.Fatalf("%s: reset=%v used=%v, want no reset and 0%% used", b.Key, w.ResetsAt, w.UsedPercent)
			}
		default:
			if w.ResetsAt == nil || w.ResetsAt.Year() != 2031 {
				t.Fatalf("%s: reset=%v", b.Key, w.ResetsAt)
			}
		}
	}

	if !accounts.ValidQuotaDetails(d) {
		t.Fatal("details do not validate")
	}
	at := time.Date(2031, 4, 5, 12, 0, 0, 0, time.UTC)
	v := accounts.QuotaView{Details: d, State: "reported", Source: accounts.AntigravityQuotaSource, Freshness: "provider_unknown", RetrievedAt: &at}
	s := accounts.SummarizeQuota(v, at)
	rows := map[string]accounts.QuotaSummaryRow{}
	for _, r := range s.Rows {
		rows[r.Name] = r
	}
	for _, name := range []string{"Claude/GPT · 7-day", "Claude/GPT · 5-hour"} {
		r, ok := rows[name]
		if !ok || r.ResetsAt != nil || r.Ended || r.UsedPercent == nil || *r.UsedPercent != 0 {
			t.Fatalf("%s: %+v (rows %+v)", name, r, s.Rows)
		}
	}
	if r := rows["Gemini · 5-hour"]; r.ResetsAt == nil || r.Ended {
		t.Fatalf("Gemini · 5-hour: %+v", r)
	}
}

func TestAccountAntigravityQuotaParseEpochOnlyForUnusedBucket(t *testing.T) {
	bucket := func(frac, reset string) []byte {
		return []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"3p-5h","window":"5h","remaining_fraction":` + frac + `,"reset_time":"` + reset + `"}]}]}}}`)
	}
	cases := []struct {
		name, frac, reset string
		ok                bool
	}{
		{"epoch unused", "1", "1970-01-01T00:00:00Z", true},
		{"epoch unused with offset", "1", "1970-01-01T02:00:00+02:00", true},
		{"epoch with use", "0.9", "1970-01-01T00:00:00Z", false},
		{"epoch used up", "0", "1970-01-01T00:00:00Z", false},
		{"one second after epoch", "1", "1970-01-01T00:00:01Z", false},
		{"before 2000", "1", "1999-12-31T23:59:59Z", false},
		{"before epoch", "1", "1969-12-31T23:59:59Z", false},
		{"empty unused", "1", "", true},
		{"empty with use", "0.9", "", false},
		{"empty used up", "0", "", false},
		{"not RFC 3339", "1", "1970-01-01 00:00:00", false},
		{"date only", "1", "2031-04-05", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, reason := accountAntigravityQuotaParse(bucket(tc.frac, tc.reset), nil)
			if tc.ok {
				if reason != "" || d == nil || len(d.Buckets) != 1 || d.Buckets[0].Windows[0].ResetsAt != nil {
					t.Fatalf("got details=%+v reason=%q, want one bucket with no reset", d, reason)
				}
				return
			}
			if d != nil || reason != "schema_unavailable" {
				t.Fatalf("got details=%+v reason=%q, want schema_unavailable", d, reason)
			}
		})
	}
}

func TestAccountAntigravityQuotaParseOmittedResetTimeOnUnusedBuckets(t *testing.T) {
	raw := []byte(`{
		"conversation_id": "",
		"status": "SUCCESS",
		"response": "unused prose",
		"duration_seconds": 0,
		"num_turns": 0,
		"usage": {"input_tokens": 0, "output_tokens": 0, "thinking_tokens": 0, "cache_read_tokens": 0, "total_tokens": 0},
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"buckets": [
							{"id": "gemini-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 0.25, "reset_time": "2031-04-12T10:00:00Z"},
							{"id": "gemini-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 0.85, "reset_time": "2031-04-08T15:00:00Z"}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{"id": "3p-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 1},
							{"id": "3p-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 1}
						]
					}
				]
			}
		}
	}`)
	d, reason := accountAntigravityQuotaParse(raw, nil)
	if reason != "" || d == nil || len(d.Buckets) != 4 || d.Partial || d.Omitted != 0 {
		t.Fatalf("parse: reason=%q details=%+v", reason, d)
	}
	for _, b := range d.Buckets {
		w := b.Windows[0]
		switch b.Key {
		case "3p-weekly", "3p-5h":
			if w.ResetsAt != nil || w.UsedPercent != 0 {
				t.Fatalf("%s: reset=%v used=%v, want nil reset and 0%% used", b.Key, w.ResetsAt, w.UsedPercent)
			}
		case "gemini-weekly":
			if w.ResetsAt == nil || w.UsedPercent != 75 {
				t.Fatalf("gemini-weekly: reset=%v used=%v", w.ResetsAt, w.UsedPercent)
			}
		case "gemini-5h":
			if w.ResetsAt == nil || w.UsedPercent != 15 {
				t.Fatalf("gemini-5h: reset=%v used=%v", w.ResetsAt, w.UsedPercent)
			}
		}
	}
	if !accounts.ValidQuotaDetails(d) {
		t.Fatal("details do not validate")
	}
}

const antigravityHelpFixture = `Usage of agy:
  --disable-slash-commands        Disable slash command and skill expansion in print mode
  --mode                          Set the agent execution mode for this session (accept-edits, auto, plan)
  --output-format                 Output format for print mode (text, json, stream-json) (default text)
  --print                         Run a single prompt non-interactively and print the response
`

func TestAccountAntigravityQuotaReadBoundsOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-agy")
	body := "#!/bin/sh\ncase \"$1\" in\n  --version) printf '1.5.21\\n'; exit 0 ;;\n  --help) cat <<'EOF' >&2\n" + antigravityHelpFixture + "EOF\n    exit 0 ;;\n  *) head -c 70000 /dev/zero | tr '\\0' 'a' ;;\nesac\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := accountAntigravityQuotaRead(context.Background(), script, os.Environ(), dir)
	if !errors.Is(err, errAntigravityQuotaOutputLimit) || raw != nil {
		t.Fatalf("got raw=%d err=%v, want errAntigravityQuotaOutputLimit", len(raw), err)
	}
	if d, reason := accountAntigravityQuotaParse(raw, err); d != nil || reason != "schema_unavailable" {
		t.Fatalf("got details=%v reason=%q, want schema_unavailable", d, reason)
	}
}

func TestAccountAntigravityQuotaReadPreflight(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	for _, versionOut := range []string{"1.5.21", "agy 1.5.21", "v1.5.21", "1.5.22-rc.1", "1.5.22+abc1234", "1.5.22-rc.1+abc1234"} {
		t.Run("accepts_"+versionOut, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "invocations.log")
			script := filepath.Join(dir, "fake-agy")
			body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\ncase \"$1\" in\n  --version) printf '%s\\n' '" + versionOut + "'; exit 0 ;;\n  --help) cat <<'EOF' >&2\n" + antigravityHelpFixture + "EOF\n    exit 0 ;;\n  *) cat <<'EOF'\n" + antigravityUsageFixture + "\nEOF\n    ;;\nesac\n"
			if err := os.WriteFile(script, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			raw, err := accountAntigravityQuotaRead(context.Background(), script, os.Environ(), dir)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			d, reason := accountAntigravityQuotaParse(raw, err)
			if reason != "" || d == nil || len(d.Buckets) == 0 {
				t.Fatalf("got details=%+v reason=%q", d, reason)
			}
			invocations, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			wantLog := "--version\n--help\n--print /usage --mode plan --output-format json\n"
			if string(invocations) != wantLog {
				t.Fatalf("invocations=%q, want %q", string(invocations), wantLog)
			}
		})
	}
	for _, tc := range []struct {
		name    string
		body    string
		wantLog string
	}{
		{"empty_version", "echo ''\n", "--version\n"},
		{"codex_cli", "echo 'codex-cli 0.77.0'\n", "--version\n"},
		{"claude_cli", "echo '2.1.326 (Claude Code)'\n", "--version\n"},
		{"multiline", "printf '1.5.21\\nextra\\n'\n", "--version\n"},
		{"version_exit_1", "exit 1\n", "--version\n"},
		{"version_overflow", "head -c 70000 /dev/zero | tr '\\0' 'a'\n", "--version\n"},
		{
			"node_binary_rejected_by_help",
			"case \"$1\" in\n  --version) printf 'v22.1.0\\n' ;;\n  --help) printf 'Usage: node [options] [ script.js ]\\n  -e, --eval script\\n  -p, --print [...]\\n' ;;\nesac\n",
			"--version\n--help\n",
		},
		{
			"help_missing_disable_slash_commands",
			"case \"$1\" in\n  --version) printf '1.5.21\\n' ;;\n  --help) printf '  --print\\n  --mode\\n  --output-format\\n' >&2 ;;\nesac\n",
			"--version\n--help\n",
		},
		{
			"help_exit_1",
			"case \"$1\" in\n  --version) printf '1.5.21\\n' ;;\n  --help) exit 1 ;;\nesac\n",
			"--version\n--help\n",
		},
		{
			"help_overflow",
			"case \"$1\" in\n  --version) printf '1.5.21\\n' ;;\n  --help) head -c 70000 /dev/zero | tr '\\0' 'a' >&2 ;;\nesac\n",
			"--version\n--help\n",
		},
	} {
		t.Run("rejects_"+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "invocations.log")
			script := filepath.Join(dir, "fake-agy")
			body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n" + tc.body
			if err := os.WriteFile(script, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			raw, err := accountAntigravityQuotaRead(context.Background(), script, os.Environ(), dir)
			if raw != nil || !errors.Is(err, errAntigravityUnverifiedCLI) || err.Error() != "unverified_cli" {
				t.Fatalf("got raw=%v err=%v, want unverified_cli", raw, err)
			}
			if d, reason := accountAntigravityQuotaParse(raw, err); d != nil || reason != "unverified_cli" {
				t.Fatalf("parse got details=%+v reason=%q, want unverified_cli", d, reason)
			}
			invocations, _ := os.ReadFile(logPath)
			if string(invocations) != tc.wantLog {
				t.Fatalf("unexpected invocations=%q, want %q", string(invocations), tc.wantLog)
			}
		})
	}
}

func TestAccountsAddRejectsAntigravityExplicitDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var out, errBuf strings.Builder
	e := env{ctx: context.Background(), stdout: &out, stderr: &errBuf}
	code := accountsCommand(e, []string{"add", "--directory", filepath.Join(dir, "accounts"), "--label", "Example Antigravity", "--provider", "antigravity", "--selection", "explicit_directory", "--cli", cli, "--account-dir", dir, "--workdir", dir}, nil)
	if code != exitUsage {
		t.Fatalf("got exit %d stderr=%q, want exitUsage (%d)", code, errBuf.String(), exitUsage)
	}
}

func TestAccountAntigravityPreflightRunsOncePerProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "invocations.log")
	script := filepath.Join(dir, "fake-agy")
	write := func(version, usage string) {
		body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\ncase \"$1\" in\n  --version) printf '%s\\n' '" + version + "'; exit 0 ;;\n  --help) cat <<'EOF' >&2\n" + antigravityHelpFixture + "EOF\n    exit 0 ;;\n  *) " + usage + " ;;\nesac\n"
		if err := os.WriteFile(script+".next", []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(script+".next", script); err != nil {
			t.Fatal(err)
		}
	}
	failMarker := filepath.Join(dir, "fail")
	good := "[ -f '" + failMarker + "' ] && exit 3\n    cat <<'EOF'\n" + antigravityUsageFixture + "\nEOF\n"
	read := func() error {
		_, err := accountAntigravityQuotaRead(context.Background(), script, os.Environ(), dir)
		return err
	}
	expect := func(want string) {
		t.Helper()
		got, _ := os.ReadFile(logPath)
		_ = os.Remove(logPath)
		if string(got) != want {
			t.Fatalf("invocations=%q, want %q", got, want)
		}
	}
	full := "--version\n--help\n--print /usage --mode plan --output-format json\n"
	usage := "--print /usage --mode plan --output-format json\n"
	write("1.5.21", good)
	for i, want := range []string{full, usage, usage} {
		if err := read(); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		expect(want)
	}
	write("1.5.22", good)
	if err := read(); err != nil {
		t.Fatal(err)
	}
	expect(full)
	if err := os.WriteFile(failMarker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := read(); err == nil {
		t.Fatal("failed usage read succeeded")
	}
	expect(usage)
	if err := read(); err == nil {
		t.Fatal("failed usage read succeeded")
	}
	expect(full)
	if err := os.Remove(failMarker); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{full, usage} {
		if err := read(); err != nil {
			t.Fatal(err)
		}
		expect(want)
	}
	write("codex-cli 0.77.0", good)
	if err := read(); !errors.Is(err, errAntigravityUnverifiedCLI) {
		t.Fatalf("a changed program was not checked again: %v", err)
	}
	expect("--version\n")
	identity, ok := accountAntigravityPreflights.Identity(script)
	if !ok {
		t.Fatal("no identity")
	}
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	accountAntigravityPreflights.Pass(script, identity, at)
	if !accountAntigravityPreflights.Passed(script, identity, at.Add(59*time.Minute)) || accountAntigravityPreflights.Passed(script, identity, at.Add(time.Hour)) || accountAntigravityPreflights.Passed(script, identity, at.Add(-time.Minute)) {
		t.Fatal("a pre-flight pass outlived its hour or came from the future")
	}
}

func TestAccountAntigravityPreflightNoticesAnInPlaceRewrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "invocations.log")
	script := filepath.Join(dir, "fake-agy")
	body := func(version string) []byte {
		return []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\ncase \"$1\" in\n  --version) printf '%s\\n' '" + version + "'; exit 0 ;;\n  --help) cat <<'EOF' >&2\n" + antigravityHelpFixture + "EOF\n    exit 0 ;;\n  *) cat <<'EOF'\n" + antigravityUsageFixture + "\nEOF\n    ;;\nesac\n")
	}
	if err := os.WriteFile(script, body("1.5.21"), 0700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := accountAntigravityQuotaRead(context.Background(), script, os.Environ(), dir); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(logPath)
	before, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, body("1.5.29"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(script, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(script); after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Fatal("the fixture did not keep size, time and file")
	}
	if _, err := accountAntigravityQuotaRead(context.Background(), script, os.Environ(), dir); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(logPath)
	if string(got) != "--version\n--help\n--print /usage --mode plan --output-format json\n" {
		t.Fatalf("an in-place rewrite with the same size and time skipped the pre-flight: %q", got)
	}
}
