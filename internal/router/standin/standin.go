package standin

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type Step struct {
	Status      int
	Header      map[string]string
	Body        string
	Events      int
	Gap         time.Duration
	CutAfter    int
	SilentAfter int
	Hang        bool
}

type Record struct {
	Method     string
	Path       string
	Headers    []string
	Host       string
	Credential Shape
	BodyBytes  int64
}

type Shape struct {
	Carrier   string
	Scheme    string
	Kind      string
	PrefixLen int
	Len       int
}

func ShapeOf(h http.Header) Shape {
	s := Shape{}
	v := ""
	if a := h.Get("Authorization"); a != "" {
		s.Carrier = "authorization"
		s.Scheme, v = "other", a
		if scheme, rest, ok := strings.Cut(a, " "); ok {
			if l := strings.ToLower(scheme); l == "bearer" || l == "basic" {
				s.Scheme, v = l, strings.TrimSpace(rest)
			}
		}
	} else if k := h.Get("X-Api-Key"); k != "" {
		s.Carrier, v = "x-api-key", k
	} else {
		return s
	}
	s.Len = len(v)
	switch {
	case strings.HasPrefix(v, "sk-ant-oat"):
		s.Kind = "oauth_access"
	case strings.HasPrefix(v, "sk-ant-api"):
		s.Kind = "api_key"
	default:
		s.Kind = "other"
	}
	at := 0
	for i := 0; i < 3; i++ {
		j := strings.IndexByte(v[at:], '-')
		if j < 0 {
			return s
		}
		at += j + 1
	}
	s.PrefixLen = at
	return s
}

func (r Record) String() string {
	c := r.Credential
	return fmt.Sprintf("%s %s host=%s body=%d credential=%s/%s/%s prefix=%d len=%d headers=%s",
		r.Method, r.Path, r.Host, r.BodyBytes, c.Carrier, c.Scheme, c.Kind, c.PrefixLen, c.Len, strings.Join(r.Headers, ","))
}

type Upstream struct {
	mu      sync.Mutex
	salt    []byte
	scripts map[string][]Step
	records []Record
	served  map[string]int
}

func (u *Upstream) Script(credential string, steps ...Step) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.scripts == nil {
		u.scripts = map[string][]Step{}
	}
	u.scripts[u.digest(credential)] = steps
}

func (u *Upstream) Records() []Record {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]Record(nil), u.records...)
}

func (u *Upstream) Served(credential string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.served[u.digest(credential)]
}

func (u *Upstream) digest(credential string) string {
	if credential == "" {
		return ""
	}
	if u.salt == nil {
		u.salt = make([]byte, 32)
		if _, err := rand.Read(u.salt); err != nil {
			panic(err)
		}
	}
	mac := hmac.New(sha256.New, u.salt)
	mac.Write([]byte(credential))
	return hex.EncodeToString(mac.Sum(nil))
}

func credentialOf(h http.Header) string {
	if a := h.Get("Authorization"); a != "" {
		if scheme, rest, ok := strings.Cut(a, " "); ok {
			if l := strings.ToLower(scheme); l == "bearer" || l == "basic" {
				return strings.TrimSpace(rest)
			}
		}
		return a
	}
	return h.Get("X-Api-Key")
}

func (u *Upstream) next(r *http.Request, n int64) Step {
	names := make([]string, 0, len(r.Header))
	for name := range r.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	u.mu.Lock()
	defer u.mu.Unlock()
	cred := u.digest(credentialOf(r.Header))
	u.records = append(u.records, Record{Method: r.Method, Path: r.URL.EscapedPath(), Headers: names, Host: r.Host, Credential: ShapeOf(r.Header), BodyBytes: n})
	if u.served == nil {
		u.served = map[string]int{}
	}
	u.served[cred]++
	steps, ok := u.scripts[cred]
	if !ok {
		steps = u.scripts[""]
	}
	if len(steps) == 0 {
		return Step{Events: 3}
	}
	if len(steps) > 1 {
		if _, own := u.scripts[cred]; own {
			u.scripts[cred] = steps[1:]
		} else {
			u.scripts[""] = steps[1:]
		}
	}
	return steps[0]
}

func (u *Upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n, _ := io.Copy(io.Discard, r.Body)
	step := u.next(r, n)
	if step.Hang {
		<-r.Context().Done()
		return
	}
	for name, v := range step.Header {
		w.Header().Set(name, v)
	}
	if step.Status != 0 && step.Status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(step.Status)
		io.WriteString(w, step.Body)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flush := http.NewResponseController(w)
	flush.Flush()
	for i := 1; i <= step.Events; i++ {
		fmt.Fprintf(w, "event: message\ndata: {\"n\":%d}\n\n", i)
		flush.Flush()
		if step.CutAfter > 0 && i == step.CutAfter {
			panic(http.ErrAbortHandler)
		}
		if step.SilentAfter > 0 && i == step.SilentAfter {
			<-r.Context().Done()
			return
		}
		if step.Gap > 0 && i < step.Events {
			select {
			case <-time.After(step.Gap):
			case <-r.Context().Done():
				return
			}
		}
	}
}
