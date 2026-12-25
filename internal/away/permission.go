package away

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	PermissionsName      = "permissions.jsonl"
	PermissionDetailsDir = "permission-details"
	MaxPermissionAsks    = 24
	MaxPermissionDetails = 16 << 10

	PermissionAsked   = "asked"
	PermissionClaimed = "claimed"
	PermissionDone    = "answered"
	PermissionUnknown = "unknown"

	AnswerAllow     = "allow"
	AnswerAllowTurn = "allow_turn"
	AnswerDeny      = "deny"

	ByPersonPhone = "person_phone"
	HarnessBB     = "bb"
)

var (
	ErrPermissionCap      = fmt.Errorf("this absence has already asked about %d permission prompts", MaxPermissionAsks)
	ErrPermissionAnswered = errors.New("this permission prompt was already answered from here")
	ErrPermissionUnknown  = errors.New("no such permission prompt in this absence")
	ErrPermissionsDamaged = errors.New(PermissionsName + " has a damaged line or is empty, so what was asked and answered is unknown")
)

var permissionRef = regexp.MustCompile(`^[0-9a-f]{10}$`)

var absenceField = regexp.MustCompile(`"absence":"([^"]*)"`)

var permissionEvents = []string{PermissionAsked, PermissionClaimed, PermissionDone, PermissionUnknown}

type PermissionEntry struct {
	Event   string    `json:"event"`
	Ref     string    `json:"ref"`
	Absence string    `json:"absence"`
	Loop    string    `json:"loop"`
	Thread  string    `json:"thread"`
	Harness string    `json:"harness"`
	Prompt  string    `json:"prompt"`
	Kind    string    `json:"kind"`
	Class   int       `json:"class"`
	Shown   bool      `json:"shown,omitempty"`
	Allow   bool      `json:"allow,omitempty"`
	Answer  string    `json:"answer,omitempty"`
	By      string    `json:"by,omitempty"`
	Details string    `json:"details"`
	At      time.Time `json:"at"`
	Tracked bool      `json:"tracked,omitempty"`
	RetryAt time.Time `json:"retryAt,omitzero"`
}

func (p PermissionEntry) valid() bool {
	notice := slices.Contains(noticeEvents, p.Event)
	if (!notice && !slices.Contains(permissionEvents, p.Event)) || !permissionRef.MatchString(p.Ref) || !ValidID(p.Absence) || !config.ValidLoopName(p.Loop) {
		return false
	}
	if p.Thread == "" || len(p.Thread) > 128 || p.Prompt == "" || len(p.Prompt) > 128 || p.Harness != HarnessBB || p.Kind == "" || len(p.Kind) > 32 {
		return false
	}
	if (p.Class != 2 && p.Class != 3) || !strings.HasPrefix(p.Details, "sha256:") || p.At.IsZero() || (p.Allow && !p.Shown) {
		return false
	}
	if notice || p.Event == PermissionAsked {
		return p.Answer == "" && p.By == ""
	}
	return slices.Contains([]string{AnswerAllow, AnswerAllowTurn, AnswerDeny}, p.Answer) && p.By == ByPersonPhone
}

func PermissionDetailsPath(dir string, p PermissionEntry) string {
	return filepath.Join(dir, PermissionDetailsDir, p.Absence+"_"+p.Ref+".json")
}

func AskPermission(dir string, ask PermissionEntry, details []byte, now time.Time) (PermissionEntry, bool, error) {
	if len(details) == 0 || len(details) > MaxPermissionDetails {
		return PermissionEntry{}, false, errors.New("permission details must be 1 to 16 KiB")
	}
	if err := checkDir(dir, true); err != nil {
		return PermissionEntry{}, false, err
	}
	l, err := acquire(dir)
	if err != nil {
		return PermissionEntry{}, false, err
	}
	defer l.Release()
	all, err := Permissions(dir, ask.Absence)
	if err != nil {
		return PermissionEntry{}, false, err
	}
	asked := 0
	for _, p := range all {
		if p.Event != PermissionAsked {
			continue
		}
		if p.Thread == ask.Thread && p.Prompt == ask.Prompt {
			return p, false, nil
		}
		asked++
	}
	if asked >= MaxPermissionAsks {
		return PermissionEntry{}, false, ErrPermissionCap
	}
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return PermissionEntry{}, false, err
	}
	ask.Event, ask.Ref, ask.Answer, ask.By, ask.At, ask.Tracked = PermissionAsked, hex.EncodeToString(b), "", "", now, true
	if !ask.valid() {
		return PermissionEntry{}, false, errors.New("refusing to record an invalid permission prompt")
	}
	if err := os.MkdirAll(filepath.Join(dir, PermissionDetailsDir), 0o700); err != nil {
		return PermissionEntry{}, false, err
	}
	pruneDetails(dir, PermissionDetailsDir, ask.Absence, now)
	if err := snapshot.WriteFileAtomic(PermissionDetailsPath(dir, ask), details, 0o600, false); err != nil {
		return PermissionEntry{}, false, err
	}
	if err := appendPermission(dir, ask); err != nil {
		return PermissionEntry{}, false, err
	}
	return ask, true, nil
}

func FindPermission(dir, absence, ref string) (PermissionEntry, string, error) {
	all, err := Permissions(dir, absence)
	if err != nil {
		return PermissionEntry{}, "", err
	}
	var asked *PermissionEntry
	state := ""
	for i, p := range all {
		if p.Ref != ref {
			continue
		}
		if p.Event == PermissionAsked {
			asked = &all[i]
			continue
		}
		state = p.Event
	}
	if asked == nil {
		return PermissionEntry{}, "", ErrPermissionUnknown
	}
	return *asked, state, nil
}

func ClaimPermission(dir, absence, ref, answer string, now time.Time) (PermissionEntry, error) {
	if err := checkDir(dir, false); err != nil {
		return PermissionEntry{}, err
	}
	l, err := acquire(dir)
	if err != nil {
		return PermissionEntry{}, err
	}
	defer l.Release()
	asked, state, err := FindPermission(dir, absence, ref)
	if err != nil {
		return PermissionEntry{}, err
	}
	if state != "" {
		return PermissionEntry{}, ErrPermissionAnswered
	}
	if answer != AnswerDeny && !asked.Allow {
		return PermissionEntry{}, errors.New("Allow was not offered for this prompt")
	}
	claim := asked
	claim.Event, claim.Answer, claim.By, claim.At = PermissionClaimed, answer, ByPersonPhone, now
	if err := appendPermission(dir, claim); err != nil {
		return PermissionEntry{}, err
	}
	return claim, nil
}

func SettlePermission(dir string, claim PermissionEntry, known bool, now time.Time) error {
	if err := checkDir(dir, false); err != nil {
		return err
	}
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	claim.Event, claim.At = PermissionDone, now
	if !known {
		claim.Event = PermissionUnknown
	}
	return appendPermission(dir, claim)
}

func appendPermission(dir string, p PermissionEntry) error {
	if !p.valid() {
		return errors.New("refusing to record an invalid permission entry")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return snapshot.AppendLineSync(filepath.Join(dir, PermissionsName), append(b, '\n'), 0o600)
}

func Permissions(dir, absence string) ([]PermissionEntry, error) {
	all, err := permissionLines(dir, absence)
	return slices.DeleteFunc(all, func(p PermissionEntry) bool { return slices.Contains(noticeEvents, p.Event) }), err
}

func permissionLines(dir, absence string) ([]PermissionEntry, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	data, err := readTail(filepath.Join(dir, PermissionsName))
	if data == nil || err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrPermissionsDamaged
	}
	var out []PermissionEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), maxBytes)
	for sc.Scan() {
		var p PermissionEntry
		if json.Unmarshal(sc.Bytes(), &p) != nil || !p.valid() {
			if !fromLaterBuild(sc.Bytes()) && !ofAnotherAbsence(sc.Bytes(), absence) {
				return nil, ErrPermissionsDamaged
			}
			continue
		}
		if absence == "" || p.Absence == absence {
			out = append(out, p)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPermissionsDamaged, err)
	}
	return out, nil
}

func fromLaterBuild(line []byte) bool {
	var p struct {
		Event string `json:"event"`
	}
	return json.Unmarshal(line, &p) == nil && p.Event != "" && !slices.Contains(permissionEvents, p.Event) && !slices.Contains(noticeEvents, p.Event)
}

func ofAnotherAbsence(line []byte, absence string) bool {
	named := absenceField.FindAllSubmatch(line, -1)
	return absence != "" && len(named) > 0 && !slices.ContainsFunc(named, func(m [][]byte) bool { return string(m[1]) == absence || !ValidID(string(m[1])) })
}

func pruneDetails(dir, sub, current string, now time.Time) {
	entries, err := os.ReadDir(filepath.Join(dir, sub))
	if err != nil {
		return
	}
	all, err := History(dir, 0)
	if err != nil {
		return
	}
	keep := map[string]bool{current: true}
	for _, r := range all {
		if now.Sub(r.ChangedAt) < KeepQuestionsFor {
			keep[r.ID] = true
		}
	}
	for _, e := range entries {
		id, _, ok := strings.Cut(e.Name(), "_")
		if ok && ValidID(id) && !keep[id] && e.Type().IsRegular() {
			_ = os.Remove(filepath.Join(dir, sub, e.Name()))
		}
	}
}
