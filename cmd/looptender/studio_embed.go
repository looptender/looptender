package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/looptender/looptender-studio/studio"
)

const studioDefaultRefresh = 15 * time.Second

var (
	errStudioChangesViaAPI = errors.New("changes go through api/v2 with a person-opened session")
	errStudioStreamsFull   = errors.New("too many open streams")
)

type studioBackend struct {
	*studioMemory
	api     *studioAPI
	handler *panelHandler
}

func (s *studioAPI) mount(h *panelHandler) {
	s.memory = newStudioMemory(s.reader.directory, s.reader.clock)
	s.ask = newStudioAsk(s, s.reader.accountsDir, s.reader.panelDir, s.reader.clock)
	s.work = newStudioWorkReader(s.reader.directory, s.reader.clock)
	s.touch = h.state.touch
	refresh := s.refresh
	if refresh <= 0 {
		refresh = studioDefaultRefresh
	}
	s.pages = studio.New(studioBackend{studioMemory: s.memory, api: s, handler: h}, studio.WithRefresh(refresh))
}

func (b studioBackend) Info(_ context.Context, session string) (json.RawMessage, error) {
	return json.Marshal(studioInfoFor(b.handler, session))
}

func (b studioBackend) Skills(ctx context.Context, identifiers bool) (json.RawMessage, error) {
	body, err := b.api.skillsBody(ctx, identifiers)
	return json.RawMessage(body), err
}

func (b studioBackend) Schedules(ctx context.Context, identifiers bool) (json.RawMessage, error) {
	body, err := b.api.schedulesBody(ctx, identifiers)
	return json.RawMessage(body), err
}

func (b studioBackend) Routes(ctx context.Context, identifiers bool) (json.RawMessage, error) {
	body, err := b.api.routesBody(ctx, identifiers)
	return json.RawMessage(body), err
}

func (b studioBackend) Snapshot(ctx context.Context) (json.RawMessage, error) {
	return b.api.snapshotFor(ctx, true)
}

func (b studioBackend) Subscribe(ctx context.Context) (<-chan json.RawMessage, error) {
	return b.api.subscribe(ctx, true)
}

func (s *studioAPI) subscribe(ctx context.Context, identifiers bool) (<-chan json.RawMessage, error) {
	s.mu.Lock()
	if s.streams >= studioMaxStreams {
		s.mu.Unlock()
		return nil, errStudioStreamsFull
	}
	s.streams++
	s.mu.Unlock()
	every := s.refresh
	if every <= 0 {
		every = studioDefaultRefresh
	}
	out := make(chan json.RawMessage)
	go func() {
		defer func() {
			s.mu.Lock()
			s.streams--
			s.mu.Unlock()
			close(out)
		}()
		tick := time.NewTicker(every)
		defer tick.Stop()
		var last []byte
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if s.touch != nil {
				s.touch()
			}
			body, err := s.snapshotFor(ctx, identifiers)
			if err != nil || studioSameApartFromReadAt(last, body) {
				continue
			}
			last = body
			select {
			case out <- body:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (studioBackend) Prepare(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func (studioBackend) Confirm(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func (s *studioAPI) serveEmbedded(w http.ResponseWriter, r *http.Request, rest string) {
	inner := *r.URL
	inner.Path = strings.TrimPrefix(rest, "studio")
	inner.RawPath = ""
	if q := inner.Query(); panelAccountID.MatchString(q.Get("account")) {
		q.Set("account", panelAccountHandle(s.reader.accountsDir, q.Get("account")))
		inner.RawQuery = q.Encode()
	}
	req := r.Clone(r.Context())
	req.URL = &inner
	s.pages.ServeHTTP(w, req)
}

func (s *studioAPI) serveMemory(w http.ResponseWriter, r *http.Request, rest string) bool {
	if s.memory == nil {
		return false
	}
	body, handled, err := s.memory.serve(r.Context(), rest, r.URL.Query())
	if !handled {
		return false
	}
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(studioMemoryErrorStatus(err))
		_, _ = w.Write([]byte(err.Error() + "\n"))
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(append(body, '\n'))
	return true
}
