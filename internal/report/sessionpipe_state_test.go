package report

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionpipeAmbiguousStatePreservesBytesAndPreventsPOST(t *testing.T) {
	const id = "00000000000000000000000000000001"
	const valid = `{"version":1,"id":"` + id + `","next":9}`
	cases := map[string]string{
		"duplicate next rollback": strings.Replace(valid, `"next":9`, `"next":9,"next":1`, 1),
		"duplicate next same":     strings.Replace(valid, `"next":9`, `"next":9,"next":9`, 1),
		"duplicate escaped next":  strings.Replace(valid, `"next":9`, `"next":9,"n\u0065xt":1`, 1),
		"duplicate version":       strings.Replace(valid, `"version":1`, `"version":2,"version":1`, 1),
		"duplicate id":            strings.Replace(valid, `"id":`, `"id":"00000000000000000000000000000002","id":`, 1),
		"case next rollback":      strings.Replace(valid, `"next":9`, `"next":9,"Next":1`, 1),
		"case next only":          strings.Replace(valid, `"next"`, `"NEXT"`, 1),
		"case version":            strings.Replace(valid, `"version"`, `"Version"`, 1),
		"case id":                 strings.Replace(valid, `"id"`, `"ID"`, 1),
		"unsupported version":     strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"unknown field":           strings.Replace(valid, `"next":9`, `"next":9,"extra":true`, 1),
		"malformed":               valid[:len(valid)-1],
		"trailing object":         valid + `{}`,
		"array":                   `[` + valid + `]`,
		"null":                    `null`,
		"invalid identity":        strings.Replace(valid, id, "not-an-identity", 1),
	}
	for _, next := range []string{"0", "-1", "1.5", "1e1", `"9"`, "null", "9007199254740990", "9007199254740991", "18446744073709551616"} {
		cases["invalid next "+next] = strings.Replace(valid, `"next":9`, `"next":`+next, 1)
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			posts := 0
			srv := pipeReceiver(t, pipeAck, func(_ *http.Request, _ pipeBatch) { posts++ })
			c := pipeConfig(t, srv.URL)
			dir := t.TempDir()
			path := filepath.Join(dir, sessionpipeFile)
			if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
				t.Fatal(err)
			}
			// Fresh reporters must keep refusing the same evidence after restart.
			for range 2 {
				r, err := NewRecorded(c, dir)
				if err != nil {
					t.Fatal(err)
				}
				if err := r.Report(context.Background(), Event{Type: "error"}); err == nil || posts != 0 {
					t.Fatalf("err=%v posts=%d", err, posts)
				}
				after, err := os.ReadFile(path)
				if err != nil || string(after) != bad {
					t.Fatalf("snapshot changed: %q err=%v", after, err)
				}
			}
		})
	}
}

func TestSessionpipeValidStateRestartAndSequenceBoundary(t *testing.T) {
	const id = "00000000000000000000000000000001"
	const maxNext = (1 << 53) - 3
	for _, next := range []uint64{9, maxNext} {
		t.Run(fmt.Sprint(next), func(t *testing.T) {
			posts := 0
			srv := pipeReceiver(t, "dynamic", func(_ *http.Request, b pipeBatch) {
				for j, event := range b.Events {
					if event.Session["id"] != id || event.Session["seq"] != float64(next+uint64(posts*2+j)+1) {
						t.Errorf("identity or sequence changed: %+v", event.Session)
					}
				}
				posts++
			})
			c := pipeConfig(t, srv.URL)
			dir := t.TempDir()
			path := filepath.Join(dir, sessionpipeFile)
			// Field order and whitespace are not ambiguity; retain compatibility.
			body := fmt.Sprintf(" {\n\"next\":%d,\"id\":%q,\"version\":1} \n", next, id)
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			for attempt := range 2 {
				r, err := NewRecorded(c, dir)
				if err != nil {
					t.Fatal(err)
				}
				err = r.Report(context.Background(), Event{Type: "error"})
				wantPosts := attempt + 1
				if next == maxNext && attempt == 1 {
					wantPosts = 1
					if err == nil {
						t.Fatal("exhausted sequence accepted")
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if posts != wantPosts {
					t.Fatalf("posts=%d want=%d", posts, wantPosts)
				}
				want := fmt.Sprintf(`{"version":1,"id":%q,"next":%d}`, id, next+uint64(wantPosts*2))
				after, err := os.ReadFile(path)
				if err != nil || string(after) != want {
					t.Fatalf("snapshot=%q want=%q err=%v", after, want, err)
				}
			}
		})
	}
}
