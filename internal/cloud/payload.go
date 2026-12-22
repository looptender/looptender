package cloud

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	PayloadVersion  = 1
	MaxPayloadBytes = 32 << 10
	maxLoops        = 200
	maxLanes        = 20
	maxLabelRunes   = 120
	needWakeLimit   = "wake_limit"
)

type Masking string

const (
	MaskCounts  Masking = "counts"
	MaskOrdinal Masking = "masked"
	MaskNames   Masking = "names"
)

func (m Masking) Valid() bool { return m == MaskCounts || m == MaskOrdinal || m == MaskNames }

type Snapshot struct {
	ReadAt   time.Time      `json:"readAt"`
	Complete bool           `json:"complete"`
	Build    string         `json:"build"`
	Summary  SnapshotCounts `json:"summary"`
	NeedsYou []SnapshotNeed `json:"needsYou"`
	Loops    []SnapshotLoop `json:"loops"`
}

type SnapshotCounts struct {
	Loops    int `json:"loops"`
	Working  int `json:"working"`
	NeedsYou int `json:"needsYou"`
	AtLimit  int `json:"atLimit"`
	Lanes    int `json:"lanes"`
	Inactive int `json:"inactive"`
	Archived int `json:"archived"`
}

type SnapshotNeed struct {
	Key     string     `json:"key"`
	Kind    string     `json:"kind"`
	Waiting string     `json:"waiting"`
	By      string     `json:"by"`
	Since   *time.Time `json:"since"`
}

type SnapshotLoop struct {
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	State      string         `json:"state"`
	NeedsYou   bool           `json:"needsYou"`
	Supervisor string         `json:"supervisor"`
	Provider   string         `json:"provider"`
	Model      string         `json:"model"`
	CheckedAt  *time.Time     `json:"checkedAt"`
	Sends      *SnapshotSends `json:"sends"`
	Inactive   bool           `json:"inactive"`
	Archived   bool           `json:"archived"`
	Lanes      struct {
		Items []SnapshotLane `json:"items"`
	} `json:"lanes"`
}

type SnapshotSends struct {
	Used int64 `json:"used"`
	Max  int64 `json:"max"`
}

type SnapshotLane struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Title  string `json:"title"`
}

func ParseSnapshot(body []byte) (Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(body, &s); err != nil {
		return Snapshot{}, fmt.Errorf("studio snapshot: %w", err)
	}
	return s, nil
}

type Device struct {
	ID         string
	Name       string
	Build      string
	OS         string
	LoopSecret []byte
	Numbers    *LoopNumbers
}

type LoopNumbers struct {
	Next  int            `json:"next"`
	ByRef map[string]int `json:"byRef,omitempty"`
}

func (n *LoopNumbers) number(ref string) int {
	if v, ok := n.ByRef[ref]; ok && v > 0 {
		return v
	}
	if n.ByRef == nil {
		n.ByRef = map[string]int{}
	}
	for _, v := range n.ByRef {
		n.Next = max(n.Next, v+1)
	}
	n.Next = max(n.Next, 1)
	v := n.Next
	n.ByRef[ref] = v
	n.Next++
	return v
}

func (n *LoopNumbers) keepOnly(refs map[string]bool) {
	for ref := range n.ByRef {
		if !refs[ref] {
			delete(n.ByRef, ref)
		}
	}
}

type Payload struct {
	SchemaVersion int            `json:"schemaVersion"`
	PushedAt      string         `json:"pushedAt"`
	ReadAt        string         `json:"readAt"`
	Complete      bool           `json:"complete"`
	Device        PayloadDevice  `json:"device"`
	Summary       SnapshotCounts `json:"summary"`
	Loops         []PayloadLoop  `json:"loops,omitempty"`
}

type PayloadDevice struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	Build      string `json:"build"`
	OS         string `json:"os"`
}

type PayloadHold struct {
	Kind    string `json:"kind"`
	Waiting string `json:"waiting,omitempty"`
	By      string `json:"by,omitempty"`
	Since   string `json:"since,omitempty"`
}

type PayloadSends struct {
	Used int64 `json:"used"`
	Max  int64 `json:"max"`
}

type PayloadLoop struct {
	LoopRef    string        `json:"loopRef"`
	Name       string        `json:"name"`
	State      string        `json:"state"`
	NeedsYou   bool          `json:"needsYou"`
	Supervisor string        `json:"supervisor"`
	Hold       *PayloadHold  `json:"hold,omitempty"`
	CheckedAt  string        `json:"checkedAt,omitempty"`
	Provider   string        `json:"provider,omitempty"`
	Model      string        `json:"model,omitempty"`
	Sends      *PayloadSends `json:"sends,omitempty"`
	Lanes      []PayloadLane `json:"lanes"`
}

type PayloadLane struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Title  string `json:"title"`
}

var (
	ErrPayloadTooLarge = errors.New("payload is over 32 KiB and is not sent")
	ErrNoLoopSecret    = errors.New("no per-device loop secret")
	modelPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,79}$`)
	buildPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
)

func Build(s Snapshot, d Device, m Masking, pushedAt time.Time) (Payload, error) {
	if !m.Valid() {
		return Payload{}, fmt.Errorf("unknown masking level %q", m)
	}
	if len(d.LoopSecret) < 32 {
		return Payload{}, ErrNoLoopSecret
	}
	f := PushFields()
	p := Payload{
		SchemaVersion: PayloadVersion,
		PushedAt:      stamp(pushedAt),
		ReadAt:        stamp(s.ReadAt),
		Complete:      s.Complete,
		Device: PayloadDevice{
			DeviceID:   d.ID,
			DeviceName: "Device 1",
			Build:      "other",
			OS:         pick(f.Enum("device", "os"), d.OS, "darwin"),
		},
		Summary: clampCounts(s.Summary),
	}
	if m == MaskNames {
		if n := label(d.Name); n != "" {
			p.Device.DeviceName = n
		}
	}
	if b := strings.TrimSpace(s.Build); buildPattern.MatchString(b) {
		p.Device.Build = b
	}
	if m == MaskCounts {
		return p, nil
	}
	numbers := d.Numbers
	if numbers == nil {
		numbers = &LoopNumbers{}
	}
	present := map[string]bool{}
	for _, l := range s.Loops {
		present[LoopRef(d.LoopSecret, l.Key)] = true
	}
	numbers.keepOnly(present)
	holds := map[string]SnapshotNeed{}
	for _, n := range s.NeedsYou {
		if n.Kind == needWakeLimit {
			continue
		}
		if _, seen := holds[n.Key]; !seen {
			holds[n.Key] = n
		}
	}
	p.Loops = []PayloadLoop{}
	for _, l := range s.Loops {
		if len(p.Loops) >= maxLoops {
			break
		}
		if !Listed(l) {
			continue
		}
		ref := LoopRef(d.LoopSecret, l.Key)
		row := PayloadLoop{
			LoopRef:    ref,
			Name:       fmt.Sprintf("Loop %d", numbers.number(ref)),
			State:      pick(f.Enum("loops", "[]", "state"), l.State, "other"),
			NeedsYou:   l.NeedsYou,
			Supervisor: pick(f.Enum("loops", "[]", "supervisor"), l.Supervisor, "other"),
			Lanes:      []PayloadLane{},
		}
		if m == MaskNames {
			if n := label(l.Name); n != "" {
				row.Name = n
			}
		}
		if l.CheckedAt != nil {
			row.CheckedAt = stamp(*l.CheckedAt)
		}
		if l.Provider != "" {
			row.Provider = pick(f.Enum("loops", "[]", "provider"), canonicalProvider(l.Provider), "other")
		}
		if model := strings.ToLower(strings.TrimSpace(l.Model)); m == MaskNames && modelPattern.MatchString(model) {
			row.Model = model
		}
		if l.Sends != nil && l.Sends.Used >= 0 && l.Sends.Max >= 0 {
			row.Sends = &PayloadSends{Used: min(l.Sends.Used, 100000), Max: min(l.Sends.Max, 100000)}
		}
		if n, ok := holds[l.Key]; ok {
			h := &PayloadHold{Kind: pick(f.Enum("loops", "[]", "hold", "kind"), n.Kind, "other")}
			if n.Waiting != "" {
				h.Waiting = pick(f.Enum("loops", "[]", "hold", "waiting"), n.Waiting, "other")
			}
			if n.By != "" {
				h.By = pick(f.Enum("loops", "[]", "hold", "by"), n.By, "other")
			}
			if n.Since != nil {
				h.Since = stamp(*n.Since)
			}
			row.Hold = h
		}
		for j, ln := range l.Lanes.Items {
			if j >= maxLanes {
				break
			}
			lane := PayloadLane{
				Number: max(0, min(ln.Number, 100000)),
				State:  pick(f.Enum("loops", "[]", "lanes", "[]", "state"), ln.State, "other"),
				Title:  fmt.Sprintf("Lane %d", max(0, min(ln.Number, 100000))),
			}
			if m == MaskNames {
				if t := label(ln.Title); t != "" {
					lane.Title = t
				}
			}
			row.Lanes = append(row.Lanes, lane)
		}
		p.Loops = append(p.Loops, row)
	}
	return p, nil
}

func Listed(l SnapshotLoop) bool {
	if l.Archived || l.State == "archived" {
		return false
	}
	return !l.Inactive || l.NeedsYou
}

func Encode(p Payload) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	body := bytes.TrimRight(buf.Bytes(), "\n")
	if len(body) > MaxPayloadBytes {
		return nil, ErrPayloadTooLarge
	}
	if err := PushFields().Check(body); err != nil {
		return nil, err
	}
	return body, nil
}

func LoopRef(secret []byte, key string) string {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("looptender-cloud-loopref-v1\n" + key))
	return hex.EncodeToString(h.Sum(nil))
}

func stamp(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05Z")
}

func pick(allowed []string, v, fallback string) string {
	if contains(allowed, v) {
		return v
	}
	return fallback
}

func canonicalProvider(p string) string {
	p = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p)), "acp-")
	if p == "claude" {
		return "claude-code"
	}
	return p
}

func label(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s))
	if utf8.RuneCountInString(s) > maxLabelRunes {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:maxLabelRunes]))
	}
	return s
}

func clampCounts(c SnapshotCounts) SnapshotCounts {
	f := func(n int) int { return max(0, min(n, 100000)) }
	return SnapshotCounts{Loops: f(c.Loops), Working: f(c.Working), NeedsYou: f(c.NeedsYou), AtLimit: f(c.AtLimit), Lanes: f(c.Lanes), Inactive: f(c.Inactive), Archived: f(c.Archived)}
}
