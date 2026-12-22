package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	PolicyUnavailable = "unavailable"
	PolicyFollowing   = "following"
	PolicyGenerated   = "generated_not_following"
	PolicyCustom      = "custom"
	PolicyInline      = "inline"
)

func CurrentPolicyVersion() int { return len(policyHeads) }

func PolicyHead(prefix, configPath string) string {
	return renderHead(len(policyHeads), prefix, configPath)
}

func GeneratedPrompt(prefix, configPath, task string) string {
	return PolicyHead(prefix, configPath) + task + "\n"
}

func GeneratedPromptVersion(version int, prefix, configPath, task string) string {
	return renderHead(version, prefix, configPath) + task + "\n"
}

func renderHead(version int, prefix, configPath string) string {
	return fmt.Sprintf(policyHeads[version-1], prefix, configPath, prefix, configPath)
}

type PolicyMatch struct {
	Version            int
	Prefix, ConfigPath string
	Task               string
}

func MatchPolicy(text string) (PolicyMatch, bool) {
	text = strings.TrimSpace(text)
	for v := len(policyHeads); v >= 1; v-- {
		if m, ok := matchHead(v, text); ok {
			return m, true
		}
	}
	return PolicyMatch{}, false
}

func matchHead(version int, text string) (PolicyMatch, bool) {
	parts := strings.Split(policyHeads[version-1], "%s")
	if len(parts) != 5 || !strings.HasPrefix(text, parts[0]) {
		return PolicyMatch{}, false
	}
	rest := text[len(parts[0]):]
	i := strings.Index(rest, parts[1])
	if i <= 0 {
		return PolicyMatch{}, false
	}
	prefix := rest[:i]
	rest = rest[i+len(parts[1]):]
	j := strings.Index(rest, parts[2])
	if j <= 0 {
		return PolicyMatch{}, false
	}
	configPath := rest[:j]
	head := renderHead(version, prefix, configPath)
	if !strings.HasPrefix(text, head) {
		return PolicyMatch{}, false
	}
	return PolicyMatch{Version: version, Prefix: prefix, ConfigPath: configPath, Task: text[len(head):]}, true
}

func CurrentWording(text string) (string, PolicyMatch, bool) {
	m, ok := MatchPolicy(text)
	if !ok {
		return text, m, false
	}
	if m.Version == CurrentPolicyVersion() {
		return strings.TrimSpace(text), m, true
	}
	return PolicyHead(m.Prefix, m.ConfigPath) + m.Task, m, true
}

type WakeFacts struct {
	NoChildren bool
}

const reconcileChildrenParagraph = "For a coordinator, reconcile existing direct children before concluding work is finished or only person-blocked. Separate idle-but-complete, idle-with-unfinished-work, execution errors, superseded or archived lanes, and pending person gates using structured status and explicit handoffs. A newer owner instruction can reactivate previously parked work; review that assignment against the current instruction rather than treating the old park as permanent. An actual runtime hold still wins. Where assignment lifecycle is enabled, use assignment inventory/review and exact-revision handoff acknowledgements; never infer completion or authority from status or transcript wording.\n\n"

func CurrentWakeText(raw string, facts WakeFacts) string {
	text, m, ok := CurrentWording(raw)
	if !ok || !facts.NoChildren {
		return text
	}
	return strings.Replace(PolicyHead(m.Prefix, m.ConfigPath), reconcileChildrenParagraph, "", 1) + m.Task
}

type PolicyState struct {
	Source         string `json:"source"`
	PromptProblem  string `json:"promptProblem,omitempty"`
	RecordState    string `json:"recordState"`
	RecordProblem  string `json:"recordProblem,omitempty"`
	FileVersion    int    `json:"fileVersion,omitempty"`
	Recorded       bool   `json:"recorded"`
	CurrentVersion int    `json:"currentVersion"`
}

func DescribePolicy(loop config.Loop) (PolicyState, error) {
	s, _, err := ReadPolicy(loop)
	return s, err
}

func ReadPolicy(loop config.Loop) (PolicyState, []byte, error) {
	return readPolicy(loop, config.ReadPromptFile, LoadPolicyRecord)
}

func readPolicy(loop config.Loop, readPrompt func(string) ([]byte, error), readRecord func(string) (*PolicyRecord, error)) (PolicyState, []byte, error) {
	s := PolicyState{Source: PolicyInline, CurrentVersion: CurrentPolicyVersion(), RecordState: "not_applicable"}
	if loop.PromptFile == "" {
		return s, []byte(loop.Prompt), nil
	}
	raw, err := readPrompt(loop.PromptFile)
	if err != nil {
		s.Source = PolicyUnavailable
		s.PromptProblem = config.PromptFileProblem(err)
		s.RecordState = "not_checked"
		return s, nil, err
	}
	r, err := readRecord(loop.PromptFile)
	s.RecordState = "absent"
	if err != nil {
		s.RecordState = "unavailable"
		s.RecordProblem = config.PromptFileProblem(err)
		if errors.Is(err, errPolicyRecord) {
			s.RecordProblem = "malformed"
		}
		r = nil
	}
	s.Recorded = r != nil
	if r != nil {
		s.RecordState = "valid"
	}
	m, ok := MatchPolicy(string(raw))
	switch {
	case !ok:
		s.Source = PolicyCustom
	case r != nil && r.SHA256 == policyDigest(raw):
		s.Source = PolicyFollowing
		s.FileVersion = m.Version
	default:
		s.Source = PolicyGenerated
		s.FileVersion = m.Version
	}
	return s, raw, nil
}

func PolicyRecordPath(promptFile string) string { return promptFile + ".wake-policy.json" }

type PolicyRecord struct {
	Version       int    `json:"version"`
	PolicyVersion int    `json:"policyVersion"`
	SHA256        string `json:"sha256"`
}

func policyDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

const PolicyRecordMaxBytes = 16 << 10

var errPolicyRecord = errors.New("wake policy record unreadable")

func LoadPolicyRecord(promptFile string) (*PolicyRecord, error) {
	b, err := textfile.ReadRegular(PolicyRecordPath(promptFile), PolicyRecordMaxBytes)
	if errors.Is(err, textfile.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r PolicyRecord
	if err := json.Unmarshal(b, &r); err != nil || r.Version != 1 || len(r.SHA256) != 64 {
		return nil, errPolicyRecord
	}
	return &r, nil
}

func ValidatePolicyOutput(raw []byte) error {
	_, err := policyRecordBytes(raw)
	return err
}

func policyRecordBytes(raw []byte) ([]byte, error) {
	if err := config.ValidatePromptFileBytes(raw); err != nil {
		return nil, err
	}
	b, err := json.Marshal(PolicyRecord{Version: 1, PolicyVersion: CurrentPolicyVersion(), SHA256: policyDigest(raw)})
	if err != nil {
		return nil, err
	}
	if len(b) > PolicyRecordMaxBytes {
		return nil, textfile.ErrTooLarge
	}
	return b, nil
}

func RecordPolicy(promptFile string, promptBytes []byte) error {
	b, err := policyRecordBytes(promptBytes)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(promptFile), ".wake-policy-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(b); err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, PolicyRecordPath(promptFile))
}

func RecordPolicyWithCreation(promptFile string, raw []byte, g snapshot.CreationGuard) error {
	if g == nil {
		return snapshot.ErrCreation
	}
	b, err := policyRecordBytes(raw)
	if err != nil {
		return err
	}
	if g.Written(promptFile, sha256.Sum256(raw), int64(len(raw))) != nil || g.Check(snapshot.BeforeValidate, promptFile) != nil {
		return snapshot.ErrCreation
	}
	return snapshot.WriteFileNewScoped(PolicyRecordPath(promptFile), ".wake-policy-*", b, 0600, (*os.File).Sync, g)
}
