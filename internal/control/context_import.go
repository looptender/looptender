package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const ContextImportFileName = "context-import.json"

type ContextImportState string

const (
	ContextImportRequested ContextImportState = "requested"
	ContextImportDelivered ContextImportState = "delivered"
	ContextImportDone      ContextImportState = "done"
	ContextImportNotSent   ContextImportState = "not_sent"

	ContextImportConversationChanged = "conversation_changed"
)

type ContextImportRecord struct {
	Version            int                `json:"version"`
	RunID              string             `json:"runId"`
	State              ContextImportState `json:"state"`
	RequestedAt        time.Time          `json:"requestedAt"`
	RequestedBy        string             `json:"requestedBy"`
	DeliveredAt        *time.Time         `json:"deliveredAt,omitempty"`
	Target             string             `json:"target,omitempty"`
	Conversation       string             `json:"conversation,omitempty"`
	NotSentAt          *time.Time         `json:"notSentAt,omitempty"`
	NotSentReason      string             `json:"notSentReason,omitempty"`
	WokenAt            *time.Time         `json:"wokenAt,omitempty"`
	Harness            string             `json:"harness,omitempty"`
	ConversationDigest string             `json:"conversationDigest,omitempty"`
	DoneAt             *time.Time         `json:"doneAt,omitempty"`
	Requests           []time.Time        `json:"requests,omitempty"`
}

var ErrContextImportUnreadable = errors.New("context-import.json could not be read")

const contextImportFileLimit = 8 << 10

var (
	contextImportRunID        = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)
	contextImportConversation = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func validContextImport(r ContextImportRecord) bool {
	if r.Conversation != "" && !contextImportConversation.MatchString(r.Conversation) {
		return false
	}
	if r.Version != 1 || !contextImportRunID.MatchString(r.RunID) || r.RequestedAt.IsZero() || r.RequestedBy == "" || len(r.Requests) > 64 {
		return false
	}
	switch r.State {
	case ContextImportRequested:
		return true
	case ContextImportDelivered:
		return r.DeliveredAt != nil
	case ContextImportDone:
		return r.DoneAt != nil
	case ContextImportNotSent:
		return r.NotSentAt != nil && r.NotSentReason != ""
	}
	return false
}

func LoadContextImport(stateDir string) (*ContextImportRecord, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, ContextImportFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrContextImportUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, contextImportFileLimit+1))
	var r ContextImportRecord
	if err != nil || len(b) > contextImportFileLimit || json.Unmarshal(b, &r) != nil || !validContextImport(r) {
		return nil, ErrContextImportUnreadable
	}
	return &r, nil
}

func SaveContextImport(stateDir string, r ContextImportRecord) error {
	r.Version = 1
	if !validContextImport(r) {
		return errors.New("invalid context import record")
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, ContextImportFileName), append(b, '\n'), 0o600)
}

func ContextImportHarness(adapter string) string {
	switch adapter {
	case "claude":
		return "claude-code"
	case "":
		return "unknown"
	}
	return adapter
}

func ContextImportDigest(conversationID string) string {
	if conversationID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(conversationID))
	return hex.EncodeToString(sum[:])[:8]
}
