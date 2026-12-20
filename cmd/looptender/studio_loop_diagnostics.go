package main

import (
	"net/http"
	"strings"
)

type studioLoopDiagnostics struct {
	SchemaVersion int             `json:"schemaVersion"`
	Loop          string          `json:"loop"`
	ReadAt        string          `json:"readAt"`
	Usage         studioLoopUsage `json:"usage"`
	PR            studioLoopPR    `json:"pr"`
}

func (s *dockServer) serveStudioLoopDiagnostics(w http.ResponseWriter, r *http.Request, rest string) bool {
	tail, ok := strings.CutPrefix(rest, studioWorkPrefix)
	key, leaf, _ := strings.Cut(tail, "/")
	if !ok || leaf != "diagnostics" {
		return false
	}
	if r.Method != http.MethodGet {
		http.Error(w, "diagnostics_get_required", http.StatusMethodNotAllowed)
		return true
	}
	if !dockPRDeliveryKey.MatchString(key) || r.URL.RawQuery != "identifiers=1" {
		http.Error(w, "diagnostics_selection_required", http.StatusBadRequest)
		return true
	}
	s.serveSelectedLoopRead(w, r, key, true)
	return true
}
