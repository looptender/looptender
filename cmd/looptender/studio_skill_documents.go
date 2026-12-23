package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/cortexskills"
)

const skillDocumentMaxBody = 6*cortexskills.MaxFileBytes + 8192

type skillDocumentMatch struct {
	name, location, digest, home string
	routes                       studioSkillRouteRead
	past                         studioSkillPast
	roots                        []cortexskills.Root
	count                        int
	group                        *studioSkillGroup
	visible                      bool
	install                      studioSkillInstall
	observation                  cortexskills.Observation
}

type skillDocument struct {
	SchemaVersion int    `json:"schemaVersion"`
	Content       string `json:"content"`
	Revision      string `json:"revision"`
	Editable      bool   `json:"editable"`
	Reason        string `json:"reason,omitempty"`
}

type skillDocumentRequest struct {
	Action, Name, Content, Folder, Location, Digest, Revision string
}

var personalSkillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func writableSkillName(name string) bool {
	return len(name) <= 64 && personalSkillName.MatchString(name) && name != "synced" && name != "managed"
}

func personalSkillFolder(folder string) bool {
	return folder == "~/.agents/skills" || folder == "~/.codex/skills" || folder == "~/.claude/skills"
}

func decodeSkillDocument(body io.Reader, read bool) (skillDocumentRequest, bool) {
	var q skillDocumentRequest
	raw, err := io.ReadAll(body)
	if err != nil || !utf8.Valid(raw) {
		return q, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return q, false
	}
	fields := map[string]*string{"name": &q.Name, "action": &q.Action, "content": &q.Content, "folder": &q.Folder, "location": &q.Location, "digest": &q.Digest, "revision": &q.Revision}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok || fields[key] == nil {
			return q, false
		}
		v, err := d.Token()
		value, ok := v.(string)
		if err != nil || !ok || value == "" || strings.ContainsRune(value, 0) || strings.ContainsRune(value, utf8.RuneError) {
			return q, false
		}
		*fields[key] = value
		delete(fields, key)
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || d.Decode(new(any)) != io.EOF || q.Name == "" {
		return q, false
	}
	if read {
		return q, q.Action == "" && q.Content == "" && q.Folder == "" && q.Revision == "" && q.Location != "" && q.Digest != ""
	}
	if q.Action == "create" {
		if !personalSkillFolder(q.Folder) || q.Location != "" || q.Digest != "" || q.Revision != "" {
			return q, false
		}
	} else if q.Action != "edit" || q.Folder != "" || q.Location == "" || q.Digest == "" || q.Revision == "" {
		return q, false
	}
	return q, q.Content != ""
}

func validSkillDocument(q skillDocumentRequest) bool {
	data := []byte(q.Content)
	name, code := cortexskills.Metadata(data)
	if code != "supplied_name" || name != q.Name || !writableSkillName(name) || cortexskills.Description(data) == "" {
		return false
	}
	return skillInstructions(q.Content) != ""
}

func skillInstructions(content string) string {
	_, rest, _ := strings.Cut(content, "\n")
	for rest != "" {
		line, tail, _ := strings.Cut(rest, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			return strings.TrimSpace(tail)
		}
		rest = tail
	}
	return ""
}

func (h *panelHandler) skillDocumentsAllowed(session string) bool {
	return skillDocumentsSupported && h.studio != nil && h.studio.skills != nil && h.changes.isPersonStudioSession(session) && !h.changes.controlsOnly
}

func skillDocumentResult(outcome, text string) panelChangeReply {
	return panelChangeReply{SchemaVersion: studioSchemaVersion, Result: &panelResult{Outcome: outcome, Text: text, Retry: outcome == "review_again"}}
}

func (h *panelHandler) serveSkillDocument(w http.ResponseWriter, r *http.Request, step, session string) {
	if step != "read" && step != "prepare" && step != "confirm" {
		http.NotFound(w, r)
		return
	}
	c := h.changes
	token := r.Header.Get(panelFormHeader)
	if !h.skillDocumentsAllowed(session) || (step != "confirm" && subtle.ConstantTimeCompare([]byte(token), []byte(c.prepareValue(session))) != 1) {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	var f panelForm
	if step == "confirm" {
		f, _ = c.take(token)
	}
	limit := int64(skillDocumentMaxBody)
	if step == "read" {
		limit = panelMaxBody
	}
	q, ok := decodeSkillDocument(http.MaxBytesReader(w, r.Body, limit), step == "read")
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.studio.skills.document(c, session, step, q, f))
}

func (s *studioSkillSource) document(c *panelChanges, session, step string, q skillDocumentRequest, f panelForm) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	again := skillDocumentResult("review_again", "This review expired or the skill changed. Read the inventory and review again.")
	if step == "confirm" && (f.key != "studio-skill-document" || f.session != session || f.action != q.Action || !c.now().Before(f.expires)) {
		return again
	}
	if step != "read" && !validSkillDocument(q) {
		return skillDocumentResult("refused", "Use a matching lowercase skill name, a description and instructions in a UTF-8 SKILL.md of at most 64 KiB.")
	}
	m := skillDocumentMatch{name: q.Name, location: q.Location, digest: q.Digest}
	_, err := s.inventory(false, &m)
	if err != nil {
		return skillDocumentResult("unavailable", "Skills could not be read.")
	}
	target, ok := resolveSkillDocument(q, m)
	if !ok {
		if step == "confirm" {
			return again
		}
		return skillDocumentResult("refused", "This copy is unavailable, changed or cannot be saved here. Refresh Skills and check the folder.")
	}
	if step == "read" {
		return target.doc
	}
	encoded, _ := json.Marshal([]any{q, target.path, target.doc.Revision})
	digest := fmt.Sprintf("%x", sha256.Sum256(encoded))
	if step == "confirm" {
		if f.digest != digest || !c.isPersonStudioSession(session) || c.controlsOnly || !c.now().Before(f.expires) {
			return again
		}
		s.cache = nil
		if !target.save(q) {
			return skillDocumentResult("failed", "Could not save the skill. Refresh Skills before trying again.")
		}
		return skillDocumentResult("done", "Saved SKILL.md.")
	}
	token, err := panelRandom(32)
	if err != nil {
		return skillDocumentResult("unavailable", "Could not create a review.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	c.keep(token, panelForm{key: "studio-skill-document", session: session, action: q.Action, digest: digest, expires: expires})
	label, confirm, folder := "Create", "Create skill", q.Folder
	if q.Action == "edit" {
		label, confirm, folder = "Edit", "Save changes", m.install.Folder
	}
	return panelChangeReply{
		SchemaVersion: studioSchemaVersion,
		Preview: &panelPreview{
			Action: q.Action, Key: "skills", Title: label + " " + q.Name,
			Lines: []dockText{
				txt(folder + "/" + q.Name + "/SKILL.md"),
				txt(fmt.Sprintf("Save %d bytes. Your agent may load these instructions.", len(q.Content))),
			},
			Confirm: confirm, Form: token, ExpiresAt: expires,
			Lost:    "Refresh Skills to check whether the file was saved.",
			Refused: "Review the skill again.",
		},
	}
}
