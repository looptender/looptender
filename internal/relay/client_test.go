package relay

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
)

func clientDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "web", "relay-client"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func node(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is needed to test the relay client and was not found")
		}
		t.Skip("node not found")
	}
	return path
}

func TestRelayClientUnitTests(t *testing.T) {
	bin := node(t)
	dir := clientDir(t)
	files, err := filepath.Glob(filepath.Join(dir, "test", "*.test.mjs"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no client tests found: %v", err)
	}
	cmd := exec.Command(bin, append([]string{"--test"}, files...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("client tests failed: %v\n%s", err, out)
	}
}

type jsClient struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Scanner
	cmd *exec.Cmd
}

func startJSClient(t *testing.T) *jsClient {
	t.Helper()
	bin := node(t)
	cmd := exec.Command(bin, filepath.Join(clientDir(t), "test", "interop.mjs"))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &jsClient{t: t, in: in, out: bufio.NewScanner(stdout), cmd: cmd}
	c.out.Buffer(make([]byte, 1<<20), 1<<20)
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	return c
}

func (c *jsClient) call(req map[string]any) map[string]any {
	c.t.Helper()
	b, _ := json.Marshal(req)
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
	if !c.out.Scan() {
		c.t.Fatalf("the client stopped: %v", c.out.Err())
	}
	var res map[string]any
	if err := json.Unmarshal(c.out.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}
	if e, ok := res["error"]; ok {
		c.t.Fatalf("client error on %v: %v", req["cmd"], e)
	}
	return res
}

func (c *jsClient) frame(res map[string]any) []byte {
	c.t.Helper()
	b, err := b64.DecodeString(res["frame"].(string))
	if err != nil {
		c.t.Fatal(err)
	}
	return b
}

func (c *jsClient) send(f *fixture, ch uint32, kind string, fields map[string]any) Message {
	c.t.Helper()
	sealed := c.frame(c.call(map[string]any{"cmd": "seal", "kind": kind, "fields": fields}))
	reply, err := f.dev.Receive(ch, sealed)
	if err != nil {
		c.t.Fatalf("%s: %v", kind, err)
	}
	opened := c.call(map[string]any{"cmd": "open", "frame": b64.EncodeToString(reply)})
	raw, _ := json.Marshal(opened["message"])
	var m Message
	if err := json.Unmarshal(raw, &m); err != nil {
		c.t.Fatal(err)
	}
	return m
}

func TestTheJavaScriptClientPairsPausesAndConfirms(t *testing.T) {
	f := newFixture(t, "device-a")
	f.clock.t = time.Now()
	js := startJSClient(t)
	js.call(map[string]any{"cmd": "keys"})

	start, err := f.dev.StartPairing("Example phone")
	if err != nil {
		t.Fatal(err)
	}
	frag := start.Fragment
	pc := f.channel(ChannelPairing)
	first := js.frame(js.call(map[string]any{"cmd": "start", "device": b64.EncodeToString(frag.DeviceStatic), "relay": frag.RelayAddr, "deviceID": frag.DeviceID, "psk": b64.EncodeToString(frag.PSK)}))
	reply, err := f.dev.Receive(pc, first)
	if err != nil {
		t.Fatal(err)
	}
	code := js.call(map[string]any{"cmd": "second", "frame": b64.EncodeToString(reply)})["code"].(string)
	opts := js.send(f, pc, KindPairBegin, nil)
	var co protocol.PublicKeyCredentialCreationOptions
	if err := json.Unmarshal(opts.Body, &co); err != nil {
		t.Fatal(err)
	}
	body, cred, err := newAuthenticator().create(co, testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	var bodyJSON any
	json.Unmarshal(body, &bodyJSON)
	if m := js.send(f, pc, KindPairFinish, map[string]any{"token": b64.EncodeToString(make([]byte, tokenLen)), "body": bodyJSON}); m.Outcome != OutcomeAwaitCode {
		t.Fatalf("pair-finish: %+v", m)
	}
	if _, err := f.dev.ConfirmPairing(code, func() error { return nil }); err != nil {
		t.Fatalf("the code the JavaScript client shows did not match the device's: %v", err)
	}

	sc := f.channel(ChannelSession)
	first = js.frame(js.call(map[string]any{"cmd": "start", "device": b64.EncodeToString(frag.DeviceStatic), "relay": frag.RelayAddr, "deviceID": frag.DeviceID}))
	reply, err = f.dev.Receive(sc, first)
	if err != nil {
		t.Fatal(err)
	}
	js.call(map[string]any{"cmd": "second", "frame": b64.EncodeToString(reply)})
	if m := js.send(f, sc, KindPause, map[string]any{"loop": testLoop}); m.Outcome != OutcomeDone {
		t.Fatalf("pause: %+v", m)
	}
	digest, _ := f.review.get(testLoop, "resume")
	opts = js.send(f, sc, KindPrepare, map[string]any{"loop": testLoop, "action": "resume", "digest": digest})
	var ro protocol.PublicKeyCredentialRequestOptions
	if err := json.Unmarshal(opts.Body, &ro); err != nil {
		t.Fatal(err)
	}
	var assertion any
	json.Unmarshal(cred.assert(ro.Challenge, nil), &assertion)
	if m := js.send(f, sc, KindConfirm, map[string]any{"loop": testLoop, "action": "resume", "challenge": opts.Challenge, "body": assertion}); m.Outcome != OutcomeDone {
		t.Fatalf("confirm: %+v", m)
	}
	a := f.dev.Actions()
	if len(a) != 2 || a[0].Kind != KindPause || a[1].Action != "resume" {
		t.Fatalf("actions: %+v", a)
	}
}
