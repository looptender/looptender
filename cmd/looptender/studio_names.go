package main

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
)

const (
	studioCoordinatorNames       = studioCoordinatorPrefix + "names"
	studioCoordinatorNamesRename = studioCoordinatorNames + "/rename"
	studioCoordinatorNamesUndo   = studioCoordinatorNames + "/undo"
)

type studioNamesReply struct {
	SchemaVersion int `json:"schemaVersion"`
	nameTidyList
	Result *studioNamesResult `json:"result,omitempty"`
}

type studioNamesResult struct {
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
	Key     string `json:"key,omitempty"`
	Name    string `json:"name,omitempty"`
}

type studioNamesRequest struct {
	Key  string `json:"key"`
	From string `json:"from"`
	To   string `json:"to,omitempty"`
}

func isStudioNamesChangePath(rest string) bool {
	return rest == studioCoordinatorNamesRename || rest == studioCoordinatorNamesUndo
}

func (c *panelChanges) serveStudioNamesList(w http.ResponseWriter, r *http.Request, session string, remote bool) {
	if remote || !c.isStrictPersonSession(session) {
		http.Error(w, studioWorkNewRefusal, http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	list, err := nameTidyRows(c.registry, r.URL.Query().Get("archived") == "1")
	reply := studioNamesReply{SchemaVersion: studioSchemaVersion, nameTidyList: list}
	if err != nil {
		reply.Result = &studioNamesResult{Outcome: "refused", Text: "The loop list cannot be read, so no names are shown."}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) serveStudioNamesChange(w http.ResponseWriter, r *http.Request, rest, session string) {
	if !c.isStrictPersonSession(session) {
		http.Error(w, studioWorkNewRefusal, http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
	if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	var req studioNamesRequest
	undo := rest == studioCoordinatorNamesUndo
	if !decodeStrictJSON(http.MaxBytesReader(w, r.Body, panelMaxBody), &req) || req.Key == "" || req.From == "" || undo != (req.To == "") || !panelKeyPattern.MatchString(req.Key) {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var row nameTidyRow
	var err error
	result := &studioNamesResult{Key: req.Key}
	if undo {
		row, err = nameTidyUndo(c.registry, req.Key, req.From)
		result.Name = row.Undo
	} else {
		row, err = nameTidyRename(c.registry, req.Key, req.From, req.To, c.now())
		result.Name = req.To
	}
	if err != nil {
		result.Outcome, result.Text, result.Name = "refused", upperFirst(err.Error())+".", ""
	} else if undo {
		result.Outcome, result.Text = "done", "Shown as "+row.Undo+" again. Nothing was sent to the loop."
	} else {
		result.Outcome, result.Text = "done", "Shown as "+req.To+". The loop's name, ID, thread and title are unchanged, and nothing was sent to it. Undo is in the same row."
	}
	list, _ := nameTidyRows(c.registry, r.URL.Query().Get("archived") == "1")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(studioNamesReply{SchemaVersion: studioSchemaVersion, nameTidyList: list, Result: result})
}
