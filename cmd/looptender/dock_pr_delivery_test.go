package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prready"
	"github.com/looptender/looptender/internal/registry"
)

func dockPRFixture(t *testing.T) (*dockServer, *config.Config, registry.Entry) {
	t.Helper()
	cfg := deliveryFixture(t)
	dir := filepath.Join(t.TempDir(), "registry")
	stateDir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(dir, cfg.Loop.Name, cfg.Path(), stateDir)
	if err != nil {
		t.Fatal(err)
	}
	s := newDockServer(7777, dockTokenAuth{token: strings.Repeat("a", 64)}, &dockReader{directory: dir, now: deliveryNow})
	return s, cfg, entry
}
func dockPRRequest(s *dockServer, method, key, query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:7777/"+strings.Repeat("a", 64)+"/"+dockPRDeliveryPath+"?loop="+key+query, nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func dockPRResponse(t *testing.T, w *httptest.ResponseRecorder) dockPRDeliveryResponse {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	var r dockPRDeliveryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.SchemaVersion != 1 || r.View.Historical == nil || !dockPRDeliveryKey.MatchString(r.LoopKey) {
		t.Fatal(r)
	}
	return r
}
func TestDockPRDeliveryGuardedSelectedRead(t *testing.T) {
	s, cfg, e := dockPRFixture(t)
	deliveryTrack(t, cfg)
	calls := 0
	if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	before := treeDigest(t, filepath.Dir(cfg.Path()))
	regBefore := treeDigest(t, s.reader.directory)
	got := dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1"))
	if got.View.State != "cached" || got.View.Latest == nil || got.View.Latest.HeadChecks.Results.Failure != 1 || got.View.Latest.Policy.QueueRequirement != "present" {
		t.Fatalf("lost independent facts %+v", got.View)
	}
	if got.View.Latest.QueueMembership != "not_collected" || got.View.Latest.TestedTree != "not_collected" || got.View.Latest.RemoteRevision != "uncompared" {
		t.Fatal("authority promotion")
	}
	if got.View.Latest.Pr.Reviews.ObservedCount != 1 || got.View.Latest.Pr.Threads.Unresolved != 1 {
		t.Fatal("lost review facts")
	}
	if before != treeDigest(t, filepath.Dir(cfg.Path())) || regBefore != treeDigest(t, s.reader.directory) || calls != 6 {
		t.Fatal("read mutated or queried")
	}
	raw, _ := json.Marshal(got)
	for _, secret := range []string{cfg.Path(), cfg.SourcesDigest(), "ownerThread", "sourceDigest", "addressDigest", "rows", "parents", "\"ready\"", "\"rules\"", "check-name"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("private key/prose %q", secret)
		}
	}
}
func TestDockPRDeliveryRequestRefusalBeforeRead(t *testing.T) {
	s, cfg, e := dockPRFixture(t)
	_ = cfg
	loads, reads := 0, 0
	ops := s.deliveryOps()
	load := ops.load
	ops.load = func() (registry.File, error) { loads++; return load() }
	ops.read = func(*config.Config, time.Time) *deliveryView { reads++; return nil }
	s.prDeliveryOps = &ops
	for _, tc := range []struct{ method, key, q string }{
		{"GET", dockKey(e.ID), ""}, {"GET", dockKey(e.ID), "&identifiers=0"}, {"GET", dockKey(e.ID), "&identifiers=1&identifiers=1"}, {"GET", dockKey(e.ID), "&identifiers=1&loop=" + dockKey(e.ID)}, {"GET", dockKey(e.ID), "&identifiers=1&path=PRIVATE"}, {"GET", "lBAD", "&identifiers=1"}, {"GET", dockKey(e.ID), "&identifiers=1&bad=%zz"}, {"HEAD", dockKey(e.ID), "&identifiers=1"}, {"POST", dockKey(e.ID), "&identifiers=1"},
	} {
		w := dockPRRequest(s, tc.method, tc.key, tc.q)
		if w.Code == 200 || strings.Contains(w.Body.String(), "PRIVATE") {
			t.Fatal(tc, w.Code)
		}
	}
	for _, kind := range []string{"token", "origin", "host", "site"} {
		r := httptest.NewRequest("GET", s.url(strings.Repeat("a", 64))+dockPRDeliveryPath+"?loop="+dockKey(e.ID)+"&identifiers=1", nil)
		switch kind {
		case "token":
			r.URL.Path = "/bad/" + dockPRDeliveryPath
		case "origin":
			r.Header.Set("Origin", "https://example.com")
		case "host":
			r.Host = "example.com"
		case "site":
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(kind, w.Code)
		}
	}
	if loads != 0 || reads != 0 {
		t.Fatal("refused request read inputs", loads, reads)
	}
}
func TestDockPRDeliveryBindingBrackets(t *testing.T) {
	for _, kind := range []string{"missing", "initial-collision", "bad-config", "removed", "rebase", "final-collision", "sources", "registry-error"} {
		t.Run(kind, func(t *testing.T) {
			s, _, e := dockPRFixture(t)
			ops := s.deliveryOps()
			reads, loads := 0, 0
			ops.key = func(string) string { return dockKey(e.ID) } // deterministic collision seam, not a guessed 48-bit preimage
			ops.load = func() (registry.File, error) {
				loads++
				entries := []registry.Entry{e}
				if kind == "missing" || kind == "removed" && loads == 2 {
					entries = nil
				}
				if kind == "initial-collision" || kind == "final-collision" && loads == 2 {
					other := e
					other.ID = "loop_" + strings.Repeat("b", 32)
					entries = append(entries, other)
				}
				if kind == "rebase" && loads == 2 {
					entries[0].StateDir += "-moved"
				}
				if kind == "registry-error" && loads == 2 {
					return registry.File{}, fmt.Errorf("PRIVATE")
				}
				return registry.File{SchemaVersion: 1, Entries: entries}, nil
			}
			if kind == "bad-config" {
				ops.config = func(registry.Entry) (*config.Config, bool) { return nil, false }
			}
			ops.read = func(cfg *config.Config, _ time.Time) *deliveryView {
				reads++
				if kind == "sources" {
					b, err := os.ReadFile(cfg.Path())
					if err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(cfg.Path(), append(b, '\n'), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			s.prDeliveryOps = &ops
			w := dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1")
			if w.Code == 200 || strings.Contains(w.Body.String(), "PRIVATE") {
				t.Fatal(kind, w.Code, w.Body.String())
			}
			want := 1
			if kind == "missing" || kind == "initial-collision" || kind == "bad-config" {
				want = 0
			}
			if reads != want {
				t.Fatal("wrong selected reads", reads, want)
			}
		})
	}
}
func TestDockPRDeliverySingleInflightAndRelease(t *testing.T) {
	s, _, e := dockPRFixture(t)
	ops := s.deliveryOps()
	entered, release := make(chan struct{}), make(chan struct{})
	ops.read = func(*config.Config, time.Time) *deliveryView { close(entered); <-release; return nil }
	s.prDeliveryOps = &ops
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1") }()
	select {
	case <-entered:
	case early := <-done:
		t.Fatalf("read not entered: %d %s", early.Code, early.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("read did not enter")
	}
	w := dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1")
	if w.Code != 409 || !strings.Contains(w.Body.String(), "busy") {
		t.Fatal(w.Code, w.Body.String())
	}
	close(release)
	dockPRResponse(t, <-done)
	// No goroutine remains before changing fixture dependencies.
	ops.read = func(*config.Config, time.Time) *deliveryView { return nil }
	dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1"))
	ops.config = func(registry.Entry) (*config.Config, bool) { return nil, false }
	if dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1").Code != 503 {
		t.Fatal("fixture")
	}
	ops.config = clientConfig
	dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1"))
	r := httptest.NewRequest("GET", s.url(strings.Repeat("a", 64))+dockPRDeliveryPath+"?loop="+dockKey(e.ID)+"&identifiers=1", nil)
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r.WithContext(ctx))
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
	dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1"))
}
func TestDockPRDeliveryStatesAndNanosecondFreshness(t *testing.T) {
	for _, kind := range []string{"absent", "tracked", "cleared", "cached", "pending", "historical", "boundary", "after", "future", "failed", "partial", "two-historical", "corrupt", "oversize", "missing-control", "held"} {
		t.Run(kind, func(t *testing.T) {
			s, cfg, e := dockPRFixture(t)
			if kind != "absent" {
				deliveryTrack(t, cfg)
			}
			if kind != "absent" && kind != "tracked" && kind != "cleared" {
				calls := 0
				if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
					t.Fatal(err)
				}
			}
			p := filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)
			want := "cached"
			switch kind {
			case "absent":
				want = "not_recorded"
			case "tracked":
				want = "tracked"
			case "cleared":
				want = "cleared"
				if _, err := deliveryMutate(deliveryEnv(), cfg, "clear", "", 0, 1, nil, deliveryNow, realDeliveryOps()); err != nil {
					t.Fatal(err)
				}
			case "pending":
				want = "pending"
				ops := realDeliveryOps()
				ops.before = func(stage string) {
					if stage == "reserved" {
						panic("fictional interruption")
					}
				}
				func() {
					defer func() {
						if recover() == nil {
							t.Fatal("no interruption")
						}
					}()
					_, _ = deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, nil, deliveryNow, ops)
				}()
			case "historical":
				want = "historical"
				b, _ := os.ReadFile(cfg.Path())
				if err := os.WriteFile(cfg.Path(), append(b, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
			case "boundary":
				s.reader.now = func() time.Time { return deliveryAt.Add(5 * time.Minute) }
			case "after":
				want = "historical"
				s.reader.now = func() time.Time { return deliveryAt.Add(5*time.Minute + time.Nanosecond) }
			case "future":
				want = "historical"
				s.reader.now = func() time.Time { return deliveryAt.Add(-time.Nanosecond) }
			case "failed":
				if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, func(context.Context, ...string) ([]byte, error) { return nil, fmt.Errorf("PRIVATE") }, deliveryNow, realDeliveryOps()); err != nil {
					t.Fatal(err)
				}
			case "partial":
				calls := 0
				query := deliveryQuery(t, &calls)
				if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, func(ctx context.Context, args ...string) ([]byte, error) {
					b, err := query(ctx, args...)
					return bytes.ReplaceAll(b, []byte(`"hasNextPage":false`), []byte(`"hasNextPage":true`)), err
				}, deliveryNow, realDeliveryOps()); err != nil {
					t.Fatal(err)
				}
			case "two-historical":
				calls := 0
				if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
					t.Fatal(err)
				}
				s.reader.now = func() time.Time { return deliveryAt.Add(6 * time.Minute) }
				want = "historical"
			case "corrupt":
				want = "unavailable"
				if err := os.WriteFile(p, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "oversize":
				want = "unavailable"
				if err := os.WriteFile(p, bytes.Repeat([]byte("x"), prready.DeliveryMaxBytes+1), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-control":
				want = "unavailable"
				if err := os.Remove(filepath.Join(cfg.Loop.StateDir, control.FileName)); err != nil {
					t.Fatal(err)
				}
			case "held":
				c, _ := control.Load(cfg.Loop.StateDir)
				c.Paused = true
				if err := control.Save(cfg.Loop.StateDir, c); err != nil {
					t.Fatal(err)
				}
				want = "historical"
			}
			before := treeDigest(t, filepath.Dir(cfg.Path()))
			beforeRecords := dockPRTreeRecords(t, filepath.Dir(cfg.Path()))
			v := dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1")).View
			if v.State != want {
				t.Fatalf("%s got %s", kind, v.State)
			}
			if treeDigest(t, filepath.Dir(cfg.Path())) != before {
				t.Fatalf("read changed fixture; diagnostic differences: %v (separate non-atomic reads)", dockPRTreeDifferences(beforeRecords, dockPRTreeRecords(t, filepath.Dir(cfg.Path()))))
			}
			if kind == "cleared" && (v.Binding.Pr != nil || v.Binding.Repo != nil) {
				t.Fatal("tombstone identifiers")
			}
			if kind == "pending" && (v.Latest != nil || len(v.Historical) != 1) {
				t.Fatal("pending promoted history")
			}
			if kind == "after" && v.Historical[0].FreshnessAtRead != "stale" {
				t.Fatal("nanosecond lost")
			}
			if kind == "future" && v.Historical[0].FreshnessAtRead != "unknown" {
				t.Fatal("future promoted")
			}
			if kind == "partial" && v.Latest.Pr.Reviews.Completeness != "incomplete" {
				t.Fatal("partial review promoted")
			}
			if kind == "two-historical" && (len(v.Historical) != 2 || v.Latest != nil) {
				t.Fatal("history dropped or promoted")
			}
			if kind == "failed" && (v.Latest.Pr.Endpoint != "error" || v.Latest.HeadChecks.Completeness != "unknown") {
				t.Fatal("failure promoted")
			}
		})
	}
}
func TestDockPRDeliveryExactIdentitiesAndBounds(t *testing.T) {
	if strconv.IntSize == 64 {
		for _, n := range []int64{1, 42, 99, 999, 9007199254740993, 9223372036854775807} {
			v := deliveryView{State: "tracked", Repo: "example-org/example-app", PR: int(n), Revision: ^uint64(0), Attempt: 9007199254740993, Attribution: "not_captured"}
			p, err := dockPRDeliveryProject(&v)
			if err != nil {
				t.Fatal(err)
			}
			b, err := dockPRDeliveryJSON(p, dockPRDeliveryMax, true)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(`"pr":"`+strconv.FormatInt(n, 10)+`"`)) || p.Binding.Revision != "18446744073709551615" || p.Binding.Attempt != "9007199254740993" {
				t.Fatal("identity rounded", string(b))
			}
		}
	}
	for _, limit := range []int{512, 32 << 10, dockPRDeliveryMax} {
		// JSON string contributes two quotes; exact byte cap and +1 refusal.
		b, err := dockPRDeliveryJSON(strings.Repeat("x", limit-3), limit, true)
		if err != nil || len(b) != limit {
			t.Fatal("equality refused")
		}
		if _, err = dockPRDeliveryJSON(strings.Repeat("x", limit-2), limit, true); err == nil {
			t.Fatal("one byte over admitted")
		}
	}
	for _, v := range []deliveryView{
		{State: "tracked", Repo: "example-org/example-app", PR: 42, Revision: 0, Attribution: "not_captured"},
		{State: "tracked", Repo: "example-org/example-app", PR: 0, Revision: 1, Attribution: "not_captured"},
		{State: "cleared", Repo: "PRIVATE", Revision: 1, Attribution: "not_captured"},
		{State: "unavailable", Repo: "PRIVATE", Attribution: "unknown"},
	} {
		if _, err := dockPRDeliveryProject(&v); err == nil {
			t.Fatal("invalid union admitted")
		}
	}
	if _, ok := dockPRDeliveryTime(time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("invalid read time")
	}
}
func TestDockPRDeliveryUnsupportedSummaryAndPrivateRows(t *testing.T) {
	s, cfg, e := dockPRFixture(t)
	deliveryTrack(t, cfg)
	calls := 0
	if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	original := readDeliveryStatus(cfg, deliveryAt)
	original.Latest.HeadChecks.Rows[0].Name = "PRIVATE<script>"
	p, err := dockPRDeliveryProject(original)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	if bytes.Contains(b, []byte("PRIVATE")) || bytes.Contains(b, []byte("<script>")) {
		t.Fatal("row name exposed")
	}
	// Independent sum check, not equality against a second projector invocation.
	results := p.Latest.HeadChecks.Results
	if results.Running+results.Success+results.Failure+results.Cancelled+results.Skipped+results.Neutral+results.TimedOut+results.ActionRequired+results.Stale+results.Unknown != p.Latest.HeadChecks.ObservedCount {
		t.Fatal("lost result rows")
	}
	ops := s.deliveryOps()
	ops.read = func(*config.Config, time.Time) *deliveryView {
		v := *original
		o := *original.Latest
		o.PR.State = "PRIVATE<script>"
		v.Latest = &o
		return &v
	}
	s.prDeliveryOps = &ops
	w := dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1")
	got := dockPRResponse(t, w)
	if !reflect.DeepEqual(got.View, dockPRDeliveryEmpty("unavailable", "unknown")) || strings.Contains(w.Body.String(), "PRIVATE") {
		t.Fatal("partial unsupported output")
	}
}

func TestDockPRDeliveryPanelSessionBoundary(t *testing.T) {
	s, _, e := dockPRFixture(t)
	state, err := newPanelState(7777, time.Hour, deliveryNow)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := state.newSession()
	if err != nil {
		t.Fatal(err)
	}
	s.auth = state
	s.served.Changes = "off"
	h := &panelHandler{state: state, guard: newDockGuard(7777), page: s}
	ops := s.deliveryOps()
	calls := 0
	ops.read = func(*config.Config, time.Time) *deliveryView { calls++; return nil }
	s.prDeliveryOps = &ops
	request := func(value string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:7777"+state.pagePath()+dockPRDeliveryPath+"?loop="+dockKey(e.ID)+"&identifiers=1", nil)
		if value != "" {
			r.AddCookie(&http.Cookie{Name: panelCookieName, Value: value})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	dockPRResponse(t, request(cookie))
	if calls != 1 {
		t.Fatal(calls)
	}
	if request("").Code != 403 || request("wrong").Code != 403 || calls != 1 {
		t.Fatal("session bypass")
	}
	state.mu.Lock()
	state.sessions = nil
	state.mu.Unlock()
	if request(cookie).Code != 403 || calls != 1 {
		t.Fatal("expired session read")
	}
}
func TestDockPRDeliveryTrackLargeIdentity(t *testing.T) {
	if strconv.IntSize != 64 {
		return
	} // Native 32-bit track has a narrower existing int domain.
	s, cfg, e := dockPRFixture(t)
	n64 := int64(9007199254740993)
	if _, err := deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", int(n64), 0, nil, deliveryNow, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	r := deliveryLoad(t, cfg)
	r.Revision = ^uint64(0)
	r.Attempt = 9007199254740993
	b, err := prready.EncodeDeliveryRecord(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile), b, 0600); err != nil {
		t.Fatal(err)
	}
	v := dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1")).View
	if v.Binding == nil || v.Binding.Pr == nil || *v.Binding.Pr != "9007199254740993" || v.Binding.Revision != "18446744073709551615" || v.Binding.Attempt != "9007199254740993" {
		t.Fatal("track identity lost")
	}
}

// Diagnostic only: preserve treeDigest's WalkDir/DirEntry.Info then ReadFile
// acquisition semantics, including directory metadata. This separate read is
// not an atomic snapshot of the digest and must never replace its equality gate.
type dockPRTreeRecord struct {
	Type    os.FileMode
	Mode    os.FileMode
	Size    int64
	Mtime   int64
	Content string
}

func dockPRTreeRecords(t *testing.T, root string) map[string]dockPRTreeRecord {
	t.Helper()
	records := make(map[string]dockPRTreeRecord)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		r := dockPRTreeRecord{Type: info.Mode().Type(), Mode: info.Mode(), Size: info.Size(), Mtime: info.ModTime().UnixNano()}
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			r.Content = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		records[filepath.ToSlash(rel)] = r
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return records
}
func dockPRTreeDifferences(before, after map[string]dockPRTreeRecord) []string {
	keys := make(map[string]bool)
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	paths := make([]string, 0, len(keys))
	for k := range keys {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	var out []string
	for _, p := range paths {
		a, aok := before[p]
		b, bok := after[p]
		if !aok {
			out = append(out, fmt.Sprintf("%q added: %+v", p, b))
			continue
		}
		if !bok {
			out = append(out, fmt.Sprintf("%q removed: %+v", p, a))
			continue
		}
		if a.Type != b.Type {
			out = append(out, fmt.Sprintf("%q type: %v -> %v", p, a.Type, b.Type))
		}
		if a.Mode != b.Mode {
			out = append(out, fmt.Sprintf("%q mode: %v -> %v", p, a.Mode, b.Mode))
		}
		if a.Size != b.Size {
			out = append(out, fmt.Sprintf("%q size: %d -> %d", p, a.Size, b.Size))
		}
		if a.Mtime != b.Mtime {
			out = append(out, fmt.Sprintf("%q mtime: %d -> %d", p, a.Mtime, b.Mtime))
		}
		if a.Content != b.Content {
			out = append(out, fmt.Sprintf("%q content: %s -> %s", p, a.Content, b.Content))
		}
	}
	return out
}
func TestDockPRDeliveryTreeDiagnostics(t *testing.T) {
	for _, kind := range []string{"unchanged", "content", "size", "mtime", "mode", "added", "removed", "type"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "fictional")
			if err := os.WriteFile(path, []byte("alpha"), 0600); err != nil {
				t.Fatal(err)
			}
			at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
			before := dockPRTreeRecords(t, root)
			digest := treeDigest(t, root)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "content":
				must(os.WriteFile(path, []byte("bravo"), 0600))
				must(os.Chtimes(path, at, at))
			case "size":
				must(os.WriteFile(path, []byte("longer fictional content"), 0600))
			case "mtime":
				must(os.Chtimes(path, at.Add(-24*time.Hour), at.Add(-24*time.Hour)))
			case "mode":
				must(os.Chmod(path, 0400))
				defer os.Chmod(path, 0600)
			case "added":
				must(os.WriteFile(filepath.Join(root, "added"), []byte("fictional"), 0600))
			case "removed":
				must(os.Remove(path))
			case "type":
				must(os.Remove(path))
				must(os.Mkdir(path, 0700))
			}
			after := dockPRTreeRecords(t, root)
			diffs := dockPRTreeDifferences(before, after)
			if kind == "unchanged" {
				if len(diffs) != 0 || treeDigest(t, root) != digest {
					t.Fatalf("unchanged: %v", diffs)
				}
				return
			}
			if treeDigest(t, root) == digest {
				t.Fatal("original digest missed deliberate mutation")
			}
			want := `"fictional" ` + kind + ":"
			if kind == "added" {
				want = `"added" added:`
			}
			if kind == "removed" {
				want = `"fictional" removed:`
			}
			if !strings.Contains(strings.Join(diffs, "\n"), want) {
				t.Fatalf("missing %s diagnostic: %v", kind, diffs)
			}
			for _, d := range diffs {
				if strings.Contains(d, root) {
					t.Fatal("absolute path in diagnostic")
				}
			}
		})
	}
}
