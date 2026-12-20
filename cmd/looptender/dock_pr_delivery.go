package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

const dockPRDeliveryPath = "api/v1/pr-delivery"
const dockPRDeliveryMax = 256 << 10

var dockPRDeliveryKey = regexp.MustCompile(`^l[0-9a-f]{12}$`)
var errDockPRDelivery = errors.New("saved_observation_unavailable")

type dockPRDeliveryOps struct {
	load   func() (registry.File, error)
	config func(registry.Entry) (*config.Config, bool)
	read   func(*config.Config, time.Time) *deliveryView
	key    func(string) string
}

func (s *dockServer) deliveryOps() dockPRDeliveryOps {
	if s.prDeliveryOps != nil {
		return *s.prDeliveryOps
	}
	return dockPRDeliveryOps{
		load: func() (registry.File, error) {
			dir, err := registryDirectory(s.reader.directory)
			if err != nil {
				return registry.File{}, err
			}
			return registry.Load(dir)
		}, config: clientConfig, read: readDeliveryStatus, key: dockKey,
	}
}
func dockPRDeliveryEntry(f registry.File, key string, keyOf func(string) string) (registry.Entry, bool) {
	var found registry.Entry
	count := 0
	for _, e := range f.Entries {
		if keyOf(e.ID) == key {
			found = e
			count++
		}
	}
	return found, count == 1
}
func (s *dockServer) servePRDelivery(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, code string) { http.Error(w, code, status) }
	if r.Method != http.MethodGet {
		fail(http.StatusMethodNotAllowed, "saved_observation_get_required")
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 2 || len(q["loop"]) != 1 || len(q["identifiers"]) != 1 || q.Get("identifiers") != "1" || !dockPRDeliveryKey.MatchString(q.Get("loop")) {
		fail(http.StatusBadRequest, "saved_observation_selection_required")
		return
	}
	s.serveSelectedLoopRead(w, r, q.Get("loop"), false)
}

func (s *dockServer) serveSelectedLoopRead(w http.ResponseWriter, r *http.Request, key string, diagnostics bool) {
	fail := func(status int, code string) { http.Error(w, code, status) }
	if !s.prDeliveryGate.TryLock() {
		fail(http.StatusConflict, "saved_observation_busy")
		return
	}
	defer s.prDeliveryGate.Unlock()
	if s.reader == nil || r.Context().Err() != nil {
		fail(http.StatusServiceUnavailable, "saved_observation_unavailable")
		return
	}
	ops := s.deliveryOps()
	first, err := ops.load()
	if err != nil {
		fail(http.StatusServiceUnavailable, "saved_observation_unavailable")
		return
	}
	entry, ok := dockPRDeliveryEntry(first, key, ops.key)
	if !ok {
		fail(http.StatusConflict, "saved_observation_binding_changed")
		return
	}
	cfg, ok := ops.config(entry)
	if !ok || cfg.CheckSources() != nil {
		fail(http.StatusServiceUnavailable, "saved_observation_unavailable")
		return
	}
	at := s.reader.clock()
	view := ops.read(cfg, at)
	var usage studioLoopUsage
	if diagnostics {
		usage = studioLoopUsageOf(cfg, at)
	}
	second, err := ops.load()
	current, unique := dockPRDeliveryEntry(second, key, ops.key)
	if err != nil || !unique || current != entry || cfg.CheckSources() != nil {
		fail(http.StatusConflict, "saved_observation_binding_changed")
		return
	}
	if r.Context().Err() != nil {
		fail(http.StatusServiceUnavailable, "saved_observation_unavailable")
		return
	}
	projected, err := dockPRDeliveryProject(view)
	if err != nil {
		projected = dockPRDeliveryEmpty("unavailable", "unknown")
	}
	stamp, ok := dockPRDeliveryTime(at)
	if !ok {
		fail(http.StatusServiceUnavailable, "saved_observation_unavailable")
		return
	}
	var body []byte
	if diagnostics {
		body, err = dockPRDeliveryJSON(studioLoopDiagnostics{
			SchemaVersion: studioSchemaVersion,
			Loop:          key,
			ReadAt:        stamp,
			Usage:         usage,
			PR:            studioLoopPROf(projected),
		}, 16<<10, true)
	} else {
		body, err = dockPRDeliveryJSON(dockPRDeliveryResponse{1, key, stamp, projected}, dockPRDeliveryMax, true)
	}
	if err != nil {
		fail(http.StatusServiceUnavailable, "saved_observation_unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func dockPRDeliveryJSON(v any, limit int, newline bool) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, errDockPRDelivery
	}
	if newline {
		b = append(b, '\n')
	}
	if len(b) > limit {
		return nil, errDockPRDelivery
	}
	return b, nil
}
func dockPRDeliveryTime(t time.Time) (string, bool) {
	t = t.UTC()
	if t.Year() < 2000 || t.Year() > 9999 {
		return "", false
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return s, len(s) <= 30
}
