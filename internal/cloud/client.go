package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MaxResponseBytes = 4 << 10
	MinRetry         = 5 * time.Minute
	MaxRetry         = 24 * time.Hour
	PushFloor        = 5 * time.Minute
	Heartbeat        = time.Hour
	userAgent        = "looptender-cloud-client/1"
)

var (
	ErrFailedResponse = errors.New("the service's answer was refused")
	uuidPattern       = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	userCodePattern   = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4}$`)
	deviceCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	fieldNamePattern  = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)
	matchCodePattern  = regexp.MustCompile(`^[0-9]{3}-[0-9]{3}$`)
	LoginPattern      = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}$`)
)

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  15 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		DisableCompression:     true,
		ForceAttemptHTTP2:      true,
	}
	return &http.Client{
		Transport:     tr,
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type answer struct {
	status  int
	fields  map[string]json.RawMessage
	ignored []string
}

func (c Client) call(ctx context.Context, path string, body []byte, header map[string]string, allowed ...string) (answer, error) {
	if c.HTTP == nil {
		return answer{}, errors.New("no HTTP client")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return answer{}, fmt.Errorf("could not reach the service: %w", errors.Unwrap(err))
	}
	defer resp.Body.Close()
	return readAnswer(resp, allowed)
}

func readAnswer(resp *http.Response, allowed []string) (answer, error) {
	a := answer{status: resp.StatusCode}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return a, fmt.Errorf("%w: a redirect", ErrFailedResponse)
	}
	if resp.ContentLength > MaxResponseBytes {
		return a, fmt.Errorf("%w: over 4 KiB", ErrFailedResponse)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return a, fmt.Errorf("%w: unreadable", ErrFailedResponse)
	}
	if len(raw) > MaxResponseBytes {
		return a, fmt.Errorf("%w: over 4 KiB", ErrFailedResponse)
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt != "application/json" {
		return a, fmt.Errorf("%w: not JSON", ErrFailedResponse)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return a, fmt.Errorf("%w: malformed JSON", ErrFailedResponse)
	}
	a.fields = map[string]json.RawMessage{}
	for k, v := range m {
		if contains(allowed, k) {
			a.fields[k] = v
			continue
		}
		if fieldNamePattern.MatchString(k) {
			a.ignored = append(a.ignored, k)
		} else {
			a.ignored = append(a.ignored, "(unnamed)")
		}
	}
	sort.Strings(a.ignored)
	if len(a.ignored) > 8 {
		a.ignored = a.ignored[:8]
	}
	return a, nil
}

func (a answer) boolean(k string) bool {
	var b bool
	if v, ok := a.fields[k]; ok && json.Unmarshal(v, &b) == nil {
		return b
	}
	return false
}

func (a answer) text(k string) string {
	var s string
	if v, ok := a.fields[k]; ok && json.Unmarshal(v, &s) == nil {
		return s
	}
	return ""
}

func (a answer) seconds(k string) (time.Duration, bool) {
	var n float64
	if v, ok := a.fields[k]; ok && json.Unmarshal(v, &n) == nil && n >= 0 && n < 1e7 {
		return time.Duration(n) * time.Second, true
	}
	return 0, false
}

func ClampRetry(d time.Duration) time.Duration {
	return max(MinRetry, min(d, MaxRetry))
}

type DeviceStart struct {
	DeviceCode      string
	UserCode        string
	MatchCode       string
	VerificationURI string
	ExpiresIn       time.Duration
	Interval        time.Duration
}

func (c Client) StartDevice(ctx context.Context, name, platform string) (DeviceStart, error) {
	req := map[string]string{"platform": platform}
	if name != "" {
		req["name"] = name
	}
	body, _ := json.Marshal(req)
	a, err := c.call(ctx, "/v1/device/start", body, nil, "deviceCode", "userCode", "matchCode", "verificationUri", "expiresIn", "interval")
	if err != nil {
		return DeviceStart{}, err
	}
	if a.status != http.StatusOK {
		return DeviceStart{}, fmt.Errorf("the service refused to start a connection (HTTP %d)", a.status)
	}
	s := DeviceStart{DeviceCode: a.text("deviceCode"), UserCode: a.text("userCode"), MatchCode: a.text("matchCode"), VerificationURI: a.text("verificationUri")}
	exp, _ := a.seconds("expiresIn")
	iv, _ := a.seconds("interval")
	s.ExpiresIn = max(time.Minute, min(exp, 10*time.Minute))
	s.Interval = max(5*time.Second, min(iv, time.Minute))
	if !deviceCodePattern.MatchString(s.DeviceCode) || !userCodePattern.MatchString(s.UserCode) || !matchCodePattern.MatchString(s.MatchCode) || !strings.HasPrefix(s.VerificationURI, c.BaseURL+"/") || len(s.VerificationURI) > 256 || strings.ContainsAny(s.VerificationURI, " \t\r\n\"'<>") {
		return DeviceStart{}, fmt.Errorf("%w: the connection start is malformed or points to another site", ErrFailedResponse)
	}
	return s, nil
}

type DevicePoll struct {
	Status   string
	DeviceID string
	Token    string
	Login    string
}

func (c Client) PollDevice(ctx context.Context, deviceCode string) (DevicePoll, error) {
	body, _ := json.Marshal(map[string]string{"deviceCode": deviceCode})
	a, err := c.call(ctx, "/v1/device/poll", body, nil, "status", "deviceId", "token", "login")
	if err != nil {
		return DevicePoll{}, err
	}
	p := DevicePoll{Status: a.text("status")}
	switch p.Status {
	case "pending", "denied", "expired":
		return DevicePoll{Status: p.Status}, nil
	case "approved":
		p.DeviceID, p.Token, p.Login = a.text("deviceId"), a.text("token"), a.text("login")
		if a.status == http.StatusOK && uuidPattern.MatchString(p.DeviceID) && tokenPattern.MatchString(p.Token) && LoginPattern.MatchString(p.Login) {
			return p, nil
		}
	}
	return DevicePoll{}, fmt.Errorf("%w: unexpected connection status", ErrFailedResponse)
}

func signed(key ed25519.PrivateKey, parts ...string) string {
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(strings.Join(parts, "\n"))))
}

func digest(body []byte) string {
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:])
}

func (c Client) BindKey(ctx context.Context, s DeviceSecrets, deviceID string) error {
	pub := PublicKeyText(s.SigningKey)
	body, _ := json.Marshal(map[string]string{"publicKey": pub, "proof": signed(s.SigningKey, "looptender-cloud-key-v1", deviceID, pub)})
	a, err := c.call(ctx, "/v1/device/key", body, map[string]string{"Authorization": "Bearer " + s.Token}, "accepted")
	if err != nil {
		return err
	}
	if a.status != http.StatusOK || !a.boolean("accepted") {
		return fmt.Errorf("the service did not accept this device's key (HTTP %d)", a.status)
	}
	return nil
}

type PushResult struct {
	Accepted   bool
	Revoked    bool
	Paused     bool
	RetryAfter time.Duration
	Ignored    []string
	HTTPStatus int
}

func (c Client) Push(ctx context.Context, s DeviceSecrets, deviceID string, seq uint64, body []byte) (PushResult, error) {
	n := strconv.FormatUint(seq, 10)
	h := map[string]string{
		"Authorization":        "Bearer " + s.Token,
		"Looptender-Seq":       n,
		"Looptender-Signature": signed(s.SigningKey, "looptender-cloud-push-v1", deviceID, n, digest(body)),
	}
	a, err := c.call(ctx, "/v1/push", body, h, "accepted", "retryAfter", "revoked")
	r := PushResult{HTTPStatus: a.status, Ignored: a.ignored}
	if err != nil {
		return r, err
	}
	r.Revoked = a.boolean("revoked")
	if r.Revoked {
		return r, nil
	}
	retry, hasRetry := a.seconds("retryAfter")
	switch {
	case a.status == http.StatusOK && a.boolean("accepted"):
		r.Accepted = true
	case a.status == http.StatusServiceUnavailable || a.status == http.StatusPaymentRequired:
		r.Paused = true
		r.RetryAfter = ClampRetry(retry)
	case hasRetry:
		r.RetryAfter = ClampRetry(retry)
	default:
		r.RetryAfter = MinRetry
	}
	return r, nil
}

type OffResult struct {
	Accepted   bool
	Revoked    bool
	HTTPStatus int
}

func OffNote(at time.Time) []byte {
	b, _ := json.Marshal(struct {
		SchemaVersion int    `json:"schemaVersion"`
		OffAt         string `json:"offAt"`
	}{PayloadVersion, stamp(at)})
	return b
}

func (c Client) Off(ctx context.Context, s DeviceSecrets, deviceID string, seq uint64, body []byte) (OffResult, error) {
	n := strconv.FormatUint(seq, 10)
	h := map[string]string{
		"Authorization":        "Bearer " + s.Token,
		"Looptender-Seq":       n,
		"Looptender-Signature": signed(s.SigningKey, "looptender-cloud-off-v1", deviceID, n, digest(body)),
	}
	a, err := c.call(ctx, "/v1/device/off", body, h, "accepted", "revoked")
	r := OffResult{HTTPStatus: a.status}
	if err != nil {
		return r, err
	}
	r.Revoked = a.boolean("revoked")
	r.Accepted = !r.Revoked && a.status == http.StatusOK && a.boolean("accepted")
	return r, nil
}

func (c Client) Disconnect(ctx context.Context, s DeviceSecrets) error {
	a, err := c.call(ctx, "/v1/device/disconnect", []byte("{}"), map[string]string{"Authorization": "Bearer " + s.Token}, "accepted")
	if err != nil {
		return err
	}
	if a.status != http.StatusOK {
		return fmt.Errorf("the service answered HTTP %d", a.status)
	}
	return nil
}
