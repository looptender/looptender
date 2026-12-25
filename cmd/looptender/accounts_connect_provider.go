package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/winbatch"
	"golang.org/x/text/unicode/norm"
)

var errConnectProtocol = errors.New("provider sign-in protocol unavailable")

func accountConnectDigest(ctx context.Context, e accounts.Entry) (string, error) {
	path := accounts.ProgramPath(e)
	f, err := accountClaudeQuotaOpen(path)
	if err != nil {
		return "", errConnectProtocol
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 512<<20 {
		return "", errConnectProtocol
	}
	h := sha256.New()
	buf := make([]byte, 64<<10)
	total := int64(0)
	first := true
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, re := f.Read(buf)
		total += int64(n)
		if total > 512<<20 {
			return "", errConnectProtocol
		}
		if first {
			first = false
			if n < 4 || !accountConnectNativeMagic(buf[:n]) {
				return "", errConnectProtocol
			}
		}
		if n > 0 {
			h.Write(buf[:n])
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return "", errConnectProtocol
		}
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if e.Provider == "claude-code" && accountClaudeSignature(ctx, path) != nil {
		return "", errConnectProtocol
	}
	return digest, nil
}

type accountConnectVerifier func(ctx context.Context, e accounts.Entry, image string, env []string) error

func accountConnectStage(ctx context.Context, e accounts.Entry, digest string) (string, func(), error) {
	return accountClaudeQuotaStage(ctx, accounts.ProgramPath(e), digest)
}

func accountConnectVerify(ctx context.Context, e accounts.Entry, image string, env []string) error {
	if e.Provider != "claude-code" {
		return nil
	}
	if err := accountClaudeSignature(ctx, image); err != nil {
		return errConnectProtocol
	}
	raw, err := accountExec(ctx, image, []string{"--version"}, env, e.Workdir)
	if err != nil || !accountClaudeVersionSupported(doctorAgentVersion("claude", raw)) {
		return errConnectProtocol
	}
	return nil
}
func accountConnectNativeMagic(b []byte) bool {
	return len(b) >= 4 && (bytes.Equal(b[:4], []byte{0x7f, 'E', 'L', 'F'}) || bytes.Equal(b[:4], []byte{0xcf, 0xfa, 0xed, 0xfe}) || bytes.Equal(b[:4], []byte{0xfe, 0xed, 0xfa, 0xcf}))
}
func accountConnectProvider(ctx context.Context, e accounts.Entry, env []string, progress func(string)) error {
	if !accountConnectEnvironmentAllowed(env) {
		return errConnectProtocol
	}
	if e.Provider == "claude-code" {
		return accountConnectClaude(ctx, e, env, progress)
	}
	if e.Provider == "codex" {
		return accountConnectCodex(ctx, e, env, progress)
	}
	return errConnectProtocol
}

var (
	errConnectAddress       = errors.New("sign-in address not from the provider's sign-in")
	accountConnectOpenerFor = accountConnectOpener
	accountConnectListening = accountConnectPortListening
)

func accountConnectProviderLinked(ctx context.Context, e accounts.Entry, env []string, progress func(string)) error {
	if e.Provider != "claude-code" || !accountConnectEnvironmentAllowed(env) {
		return accountConnectProvider(ctx, e, env, progress)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	show := func(u string) {
		if progress != nil {
			progress(u)
		}
	}
	var mu sync.Mutex
	pid := 0
	running := make(chan struct{})
	first, rejected := "", false
	reject := func() {
		rejected = true
		show("")
		cancel()
	}
	linked, stop, ok := accountConnectOpenerFor(env, func(u string) {
		select {
		case <-running:
		case <-ctx.Done():
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case rejected, first != "" && u == first:
		case first != "" || pid == 0 || !accountConnectClaudeAuthorizationURL(u):
			reject()
		case !accountConnectListening(ctx, pid, accountConnectCallbackPort(u)):
			reject()
		default:
			first = u
			show(u)
		}
	})
	if !ok {
		return accountConnectClaude(ctx, e, env, progress)
	}
	err := accountConnectClaudeStarted(ctx, e, linked, nil, func(p int) {
		mu.Lock()
		pid = p
		mu.Unlock()
		close(running)
	})
	cancel()
	stop()
	mu.Lock()
	defer mu.Unlock()
	if rejected {
		return errConnectAddress
	}
	return err
}

func accountConnectCallbackPort(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	back, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(back.Port())
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

func accountConnectPathFirst(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	path := "/usr/bin:/bin"
	for _, pair := range env {
		k, v, _ := strings.Cut(pair, "=")
		if k == "PATH" {
			path = v
			continue
		}
		out = append(out, pair)
	}
	return append(out, "PATH="+dir+string(os.PathListSeparator)+path)
}

func accountConnectClaudeAuthorizationURL(raw string) bool {
	if !validateSignInURL(raw) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Port() != "" || u.Fragment != "" || (u.Host != "claude.com" && u.Host != "claude.ai") {
		return false
	}
	if p := u.EscapedPath(); p != "/oauth/authorize" && p != "/cai/oauth/authorize" {
		return false
	}
	q := u.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("response_type") != "code" || back.Scheme != "http" || back.Port() == "" || back.Path != "/callback" || back.User != nil {
		return false
	}
	return back.Hostname() == "localhost" || back.Hostname() == "127.0.0.1"
}

func validateSignInURL(raw string) bool {
	if len(raw) == 0 || len(raw) > 8192 || strings.ContainsAny(raw, "\r\n\x00 \t") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return false
	}
	return true
}

func extractSignInURL(text string) (string, bool) {
	for _, field := range strings.Fields(text) {
		idx := strings.Index(field, "https://")
		if idx < 0 {
			continue
		}
		candidate := field[idx:]
		candidate = strings.TrimRight(candidate, ".,;)]}>'\"")
		if validateSignInURL(candidate) {
			return candidate, true
		}
	}
	return "", false
}

type signInURLScanner struct {
	mu        sync.Mutex
	remaining int
	exceeded  bool
	found     bool
	buf       bytes.Buffer
	progress  func(string)
}

func (s *signInURLScanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exceeded {
		return len(p), nil
	}
	if len(p) > s.remaining {
		s.exceeded = true
		s.remaining = 0
		return len(p), nil
	}
	s.remaining -= len(p)
	if s.found || s.progress == nil {
		return len(p), nil
	}
	for _, b := range p {
		if b == '\n' || b == '\r' {
			s.checkLineLocked()
			continue
		}
		if s.buf.Len() < 8192 {
			s.buf.WriteByte(b)
		}
	}
	return len(p), nil
}

func (s *signInURLScanner) checkLineLocked() {
	if s.found || s.buf.Len() == 0 {
		s.buf.Reset()
		return
	}
	line := s.buf.String()
	s.buf.Reset()
	if u, ok := extractSignInURL(line); ok {
		s.found = true
		s.progress(u)
	}
}

func (s *signInURLScanner) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkLineLocked()
}

func accountConnectClaude(ctx context.Context, e accounts.Entry, env []string, progress func(string)) error {
	return accountConnectClaudeStarted(ctx, e, env, progress, nil)
}

func accountConnectClaudeStarted(ctx context.Context, e accounts.Entry, env []string, progress func(string), started func(int)) error {
	cmd := exec.CommandContext(ctx, e.CLI, "--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "auth", "login", "--claudeai")
	cmd.Env, cmd.Dir = env, e.Workdir
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return errConnectProtocol
	}
	defer in.Close()
	output := &signInURLScanner{remaining: 64 << 10, progress: progress}
	cmd.Stdout = output
	cmd.Stderr = output
	winbatch.Quote(cmd)
	if err = cmd.Start(); err != nil {
		return errConnectProtocol
	}
	if started != nil {
		started(cmd.Process.Pid)
	}
	if err = cmd.Wait(); err != nil {
		return errConnectProtocol
	}
	output.flush()
	if output.exceeded {
		return errConnectProtocol
	}
	raw, err := accountExec(ctx, e.CLI, []string{"--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "auth", "status", "--json"}, env, e.Workdir)
	if err != nil || !accountConnectJSON(raw) {
		return errConnectProtocol
	}
	var status struct {
		LoggedIn        bool   `json:"loggedIn"`
		AuthMethod      string `json:"authMethod"`
		ConfigDirectory string `json:"configDirectory"`
	}
	if json.Unmarshal(raw, &status) != nil || !status.LoggedIn || status.AuthMethod != "claude.ai" || !accountConnectClaudeDirectory(e.Directory, status.ConfigDirectory) {
		return errConnectProtocol
	}
	return nil
}

func accountConnectAuthorizationURL(raw string) bool {
	if len(raw) > 8192 || strings.ContainsAny(raw, "\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return false
	}
	return u.Host == "auth.openai.com" && u.EscapedPath() == "/oauth/authorize"
}

func accountConnectCodex(ctx context.Context, e accounts.Entry, env []string, progress func(string)) error {
	config := []byte("cli_auth_credentials_store = \"file\"\n")
	f, err := os.OpenFile(filepath.Join(e.Directory, "config.toml"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errConnectProtocol
	}
	_, err = f.Write(config)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errConnectProtocol
	}
	cmd := exec.CommandContext(ctx, e.CLI, "app-server", "-c", `cli_auth_credentials_store="file"`)
	cmd.Env, cmd.Dir, cmd.Stderr = env, e.Workdir, io.Discard
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return errConnectProtocol
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return errConnectProtocol
	}
	winbatch.Quote(cmd)
	if err = cmd.Start(); err != nil {
		return errConnectProtocol
	}
	defer func() { cmd.Process.Kill(); out.Close(); cmd.Wait() }()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			out.Close()
		case <-done:
		}
	}()
	return accountConnectCodexExchange(out, in, progress)
}
func accountConnectCodexExchange(out io.Reader, in io.Writer, progress func(string)) error {
	lines := bufio.NewScanner(io.LimitReader(out, 128<<10))
	lines.Buffer(make([]byte, 4096), 64<<10)
	send := func(id int, method string, params any) error {
		return json.NewEncoder(in).Encode(map[string]any{"id": id, "method": method, "params": params})
	}
	type frame struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
		Params json.RawMessage `json:"params"`
	}
	next := func() (frame, error) {
		var f frame
		if !lines.Scan() || !accountConnectJSON(lines.Bytes()) || json.Unmarshal(lines.Bytes(), &f) != nil {
			return f, errConnectProtocol
		}
		return f, nil
	}
	await := func(id string) (json.RawMessage, error) {
		for {
			f, err := next()
			if err != nil {
				return nil, err
			}
			if len(f.ID) == 0 && f.Method != "" {
				if f.Method == "account/updated" {
					continue
				}
				return nil, errConnectProtocol
			}
			if string(f.ID) != id || f.Method != "" || (len(f.Error) > 0 && string(f.Error) != "null") || len(f.Result) == 0 {
				return nil, errConnectProtocol
			}
			return f.Result, nil
		}
	}
	if send(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "looptender", "version": "1"}}) != nil {
		return errConnectProtocol
	}
	if _, err := await("1"); err != nil {
		return err
	}
	if json.NewEncoder(in).Encode(map[string]string{"method": "initialized"}) != nil {
		return errConnectProtocol
	}
	if send(2, "config/read", map[string]bool{"includeLayers": false}) != nil {
		return errConnectProtocol
	}
	raw, err := await("2")
	if err != nil {
		return err
	}
	var cfg struct {
		Config struct {
			Store string `json:"cli_auth_credentials_store"`
		} `json:"config"`
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Config.Store != "file" {
		return errConnectProtocol
	}
	if send(3, "account/login/start", map[string]string{"type": "chatgpt"}) != nil {
		return errConnectProtocol
	}
	raw, err = await("3")
	if err != nil {
		return err
	}
	var start struct {
		Type    string `json:"type"`
		LoginID string `json:"loginId"`
		URL     string `json:"authUrl"`
	}
	if json.Unmarshal(raw, &start) != nil || start.Type != "chatgpt" || len(start.LoginID) > 128 || start.LoginID == "" || !accountConnectAuthorizationURL(start.URL) {
		return errConnectProtocol
	}
	progress(start.URL)
	for {
		f, err := next()
		if err != nil {
			return err
		}
		if len(f.ID) > 0 {
			return errConnectProtocol
		}
		if f.Method == "account/updated" {
			continue
		}
		if f.Method != "account/login/completed" {
			return errConnectProtocol
		}
		var complete struct {
			LoginID string `json:"loginId"`
			Success *bool  `json:"success"`
		}
		if json.Unmarshal(f.Params, &complete) != nil || complete.LoginID != start.LoginID || complete.Success == nil || !*complete.Success {
			return errConnectProtocol
		}
		break
	}
	if send(4, "account/read", map[string]bool{"refreshToken": false}) != nil {
		return errConnectProtocol
	}
	raw, err = await("4")
	if err != nil {
		return err
	}
	var result struct {
		Account *struct {
			Type string `json:"type"`
		} `json:"account"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Account == nil || result.Account.Type != "chatgpt" {
		return errConnectProtocol
	}
	return nil
}

func accountConnectJSON(raw []byte) bool {
	if !accounts.QuotaJSONUnique(raw) {
		return false
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	keys := []string{"id", "method", "result", "error", "params", "config", "cli_auth_credentials_store", "type", "loginId", "authUrl", "success", "account", "loggedIn", "authMethod", "configDirectory"}
	var valid func(any) bool
	valid = func(v any) bool {
		switch m := v.(type) {
		case map[string]any:
			for k, x := range m {
				for _, canonical := range keys {
					if k != canonical && strings.EqualFold(k, canonical) {
						return false
					}
				}
				if !valid(x) {
					return false
				}
			}
		case []any:
			for _, x := range m {
				if !valid(x) {
					return false
				}
			}
		}
		return true
	}
	return valid(value)
}

func accountConnectClaudeDirectory(expected, reported string) bool {
	if expected == "" || reported == "" || norm.NFC.String(expected) != reported {
		return false
	}
	real, err := filepath.EvalSymlinks(reported)
	if err != nil || real != reported {
		return false
	}
	want, err := snapshot.Lstat(expected)
	if err != nil || !want.IsDir() || want.Mode()&os.ModeSymlink != 0 {
		return false
	}
	got, err := snapshot.Lstat(reported)
	return err == nil && got.IsDir() && got.Mode()&os.ModeSymlink == 0 && os.SameFile(want, got)
}
