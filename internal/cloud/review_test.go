package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func editSettings(t *testing.T, d Dir, edit func(map[string]any)) {
	t.Helper()
	p := filepath.Join(d.Path, settingsFile)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	out, _ := json.Marshal(m)
	if err := os.WriteFile(p, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsChangedOutsideTheCommandsTurnSendingOff(t *testing.T) {
	var hits atomic.Int64
	srv, _ := hostile(t, func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		jsonReply(200, `{"accepted":true}`)(w, req)
	})
	for _, edit := range []func(map[string]any){
		func(m map[string]any) { m["masking"] = "names" },
		func(m map[string]any) { m["baseURL"] = "https://elsewhere.example.com" },
		func(m map[string]any) { delete(m, "seal") },
	} {
		r := newRig(t, srv.URL, false)
		editSettings(t, r.dir, func(m map[string]any) { m["enabled"] = true })
		editSettings(t, r.dir, edit)
		out, err := r.sender(srv.URL).PushOnce(context.Background())
		if !errors.Is(err, ErrSettingsChanged) || out.Due != DueOff {
			t.Fatalf("%+v %v", out, err)
		}
		if s, _ := r.dir.LoadSettings(); s.Enabled || s.Masking != MaskCounts || s.Seal != "" || s.SealedBy(r.keys.LoopSecret) {
			t.Fatalf("sending must be off, masking back to counts and the edited file left unsealed: %+v", s)
		}
		if out, err := r.sender(srv.URL).PushOnce(context.Background()); err != nil || out.Due != DueOff {
			t.Fatalf("a second push after a changed file must stay off: %+v %v", out, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d pushes left after a changed cloud.json", hits.Load())
	}
	r := newRig(t, srv.URL, true)
	if out, err := r.sender(srv.URL).PushOnce(context.Background()); err != nil || out.Result != "accepted" || hits.Load() != 1 {
		t.Fatalf("control: sealed settings push: %+v %v", out, err)
	}
}

type countingStore struct {
	FileStore
	loads *atomic.Int64
}

func (c countingStore) Load() (DeviceSecrets, error) {
	c.loads.Add(1)
	return c.FileStore.Load()
}

func TestNothingIsReadInsideTheFloor(t *testing.T) {
	srv, _ := hostile(t, jsonReply(200, `{"accepted":true}`))
	r := newRig(t, srv.URL, true)
	var loads, snaps atomic.Int64
	s := r.sender(srv.URL)
	s.Secrets = countingStore{FileStore: r.secrets, loads: &loads}
	s.Snapshot = func(ctx context.Context) ([]byte, error) { snaps.Add(1); return fixtureSnapshot(ctx) }
	if out, err := s.PushOnce(context.Background()); err != nil || out.Result != "accepted" {
		t.Fatalf("%+v %v", out, err)
	}
	if loads.Load() != 1 || snaps.Load() != 1 {
		t.Fatalf("control: a due push reads once: %d %d", loads.Load(), snaps.Load())
	}
	r.now = r.now.Add(time.Minute)
	if out, _ := s.PushOnce(context.Background()); out.Due != DueTooSoon {
		t.Fatalf("%+v", out)
	}
	if loads.Load() != 1 || snaps.Load() != 1 {
		t.Fatalf("inside the floor nothing is read: %d secret loads, %d snapshots", loads.Load(), snaps.Load())
	}
}

func TestALostStatusFileKeepsTheSequenceRising(t *testing.T) {
	var seqs []string
	srv, _ := hostile(t, func(w http.ResponseWriter, req *http.Request) {
		seqs = append(seqs, req.Header.Get("Looptender-Seq"))
		jsonReply(200, `{"accepted":true}`)(w, req)
	})
	r := newRig(t, srv.URL, true)
	s := r.sender(srv.URL)
	if _, err := s.PushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.dir.Path, statusFile)); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(6 * time.Minute)
	if _, err := s.PushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(seqs) != 2 || len(seqs[1]) < len(seqs[0]) || (len(seqs[1]) == len(seqs[0]) && seqs[1] <= seqs[0]) {
		t.Fatalf("the sequence after a lost status must still rise: %v", seqs)
	}
	if NextSeq(5, time.Unix(0, 0)) != 6 || NextSeq(0, time.UnixMilli(1000)) != 1000 {
		t.Fatal("control: the sequence is the larger of last+1 and the clock in milliseconds")
	}
}

func TestConnectRefusesAnotherAccountAndSendsANameOnlyAtNames(t *testing.T) {
	s := &standIn{pollStatus: "approved", login: "fictional-stranger"}
	srv := s.server(t)
	asked := false
	c, d, fs, _ := connector(t, srv.URL, func(context.Context, string, []byte, string) error { asked = true; return nil })
	err := c.Connect(context.Background(), "Fictional Laptop", MaskOrdinal, "fictional-owner")
	if err == nil || !strings.Contains(err.Error(), "fictional-stranger") || asked {
		t.Fatalf("an approval by another account must be refused before asking: %v", err)
	}
	if st, _ := d.LoadSettings(); st.Enabled {
		t.Fatal("sending must stay off")
	}
	if _, err := fs.Load(); !errors.Is(err, ErrNoSecrets) || s.disconnects != 1 || s.keyCalls != 0 {
		t.Fatalf("nothing stored and the token dropped: %v %d %d", err, s.disconnects, s.keyCalls)
	}
	if s.startBody["platform"] != "darwin" || s.startBody["name"] != nil {
		t.Fatalf("at masked no name leaves the machine: %v", s.startBody)
	}
	ok := &standIn{pollStatus: "approved", login: "Fictional-Owner"}
	srv2 := ok.server(t)
	var account string
	c2, d2, _, _ := connector(t, srv2.URL, func(_ context.Context, _ string, _ []byte, a string) error { account = a; return nil })
	if err := c2.Connect(context.Background(), "Fictional Laptop", MaskNames, "fictional-owner"); err != nil {
		t.Fatalf("control: the expected account (any case) connects: %v", err)
	}
	if account != "Fictional-Owner" || ok.startBody["name"] != "Fictional Laptop" {
		t.Fatalf("the check names the account and names mode sends the name: %q %v", account, ok.startBody)
	}
	if st, _ := d2.LoadSettings(); st.Login != "Fictional-Owner" {
		t.Fatalf("%+v", st)
	}
	if err := (Connector{}).Connect(context.Background(), "x", MaskOrdinal, "not a login!"); err == nil {
		t.Fatal("an expected login that is not a GitHub login is refused")
	}
}

func TestEachAnswerRefusalHoldsOnItsOwn(t *testing.T) {
	mk := func(status int, ctype string, body string, length int64) *http.Response {
		h := http.Header{}
		if ctype != "" {
			h.Set("Content-Type", ctype)
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: length}
	}
	if _, err := readAnswer(mk(200, "application/json", `{"accepted":true}`, -1), []string{"accepted"}); err != nil {
		t.Fatalf("control: %v", err)
	}
	if _, err := readAnswer(mk(302, "application/json", `{"accepted":true}`, -1), nil); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("a 3xx is refused even when the HTTP client follows nothing: %v", err)
	}
	big := `{"accepted":true,"pad":"` + strings.Repeat("x", MaxResponseBytes) + `"}`
	if _, err := readAnswer(mk(200, "application/json", big, -1), nil); err == nil || !strings.Contains(err.Error(), "4 KiB") {
		t.Fatalf("a long body without a declared length is refused: %v", err)
	}
	if _, err := readAnswer(mk(200, "text/plain", `{"accepted":true}`, -1), nil); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Fatalf("valid JSON with the wrong type is refused: %v", err)
	}
	if NewHTTPClient().Timeout != 30*time.Second {
		t.Fatal("the whole request is bounded at 30 seconds")
	}
}

func TestEncodeChecksTheFieldListItself(t *testing.T) {
	p := Payload{SchemaVersion: PayloadVersion, PushedAt: "2026-12-13T10:00:00Z", ReadAt: "2026-12-13T10:00:00Z", Complete: true,
		Device: PayloadDevice{DeviceID: testDeviceID, DeviceName: "Device 1", Build: "other", OS: "darwin"}}
	if _, err := Encode(p); err != nil {
		t.Fatalf("control: %v", err)
	}
	p.Device.OS = "plan9"
	if _, err := Encode(p); err == nil {
		t.Fatal("a payload outside the field list is refused by Encode")
	}
}

func TestLabelsDropFormatCharacters(t *testing.T) {
	if got := label("Laptop‮gnp.exe\u0085​"); got != "Laptopgnp.exe" {
		t.Fatalf("%q", got)
	}
	if label("Fictional Laptop") != "Fictional Laptop" {
		t.Fatal("control: plain text passes")
	}
}

type boundedReader struct {
	read  int
	limit int
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.read > b.limit {
		return 0, errors.New("read past the bound")
	}
	for i := range p {
		p[i] = 'x'
	}
	b.read += len(p)
	return len(p), nil
}

func TestAnAnswerIsReadOnlyUpToItsBound(t *testing.T) {
	body := &boundedReader{limit: MaxResponseBytes + 1}
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(body), ContentLength: -1}
	_, err := readAnswer(resp, nil)
	if err == nil || !strings.Contains(err.Error(), "4 KiB") {
		t.Fatalf("an endless body stops at the bound: %v", err)
	}
	if body.read > MaxResponseBytes+1+32*1024 {
		t.Fatalf("read %d bytes", body.read)
	}
}

func TestStartAndPollAnswersAreCheckedField(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		reply string
	}{
		{"match code", "/v1/device/start", `{"deviceCode":"` + strings.Repeat("d", 43) + `","userCode":"WXYZ-2345","matchCode":"<b>1</b>","verificationUri":"BASE/connect","expiresIn":600,"interval":5}`},
		{"login", "/v1/device/poll", `{"status":"approved","deviceId":"` + testDeviceID + `","token":"` + testToken[:43] + `","login":"evil login<script>"}`},
	} {
		mux := http.NewServeMux()
		var base string
		mux.HandleFunc(tc.path, func(w http.ResponseWriter, r *http.Request) {
			jsonReply(200, strings.ReplaceAll(tc.reply, "BASE", base))(w, r)
		})
		srv := httptestServer(t, mux)
		base = srv
		c := Client{BaseURL: srv, HTTP: NewHTTPClient()}
		var err error
		if tc.path == "/v1/device/start" {
			_, err = c.StartDevice(context.Background(), "", "darwin")
		} else {
			_, err = c.PollDevice(context.Background(), strings.Repeat("d", 43))
		}
		if !errors.Is(err, ErrFailedResponse) {
			t.Fatalf("%s: a malformed value is refused: %v", tc.name, err)
		}
	}
}

func httptestServer(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestAPushKeepsTheLoopNumbersItSent(t *testing.T) {
	srv, _ := hostile(t, jsonReply(200, `{"accepted":true}`))
	r := newRig(t, srv.URL, true)
	if out, err := r.sender(srv.URL).PushOnce(context.Background()); err != nil || out.Result != "accepted" {
		t.Fatalf("%+v %v", out, err)
	}
	st, err := r.dir.LoadStatus()
	if err != nil {
		t.Fatal(err)
	}
	if st.LoopNumbers.ByRef[LoopRef(r.keys.LoopSecret, "loop-key-alpha")] != 1 || st.LoopNumbers.Next < 2 {
		t.Fatalf("the numbers sent are kept for the next push: %+v", st.LoopNumbers)
	}
}
