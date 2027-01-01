package supervise

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

type RouteNote struct {
	Source           string `json:"source"`
	Unreadable       bool   `json:"unreadable,omitempty"`
	Problem          string `json:"problem,omitempty"`
	Profile          string `json:"profile,omitempty"`
	CurrentNotInList bool   `json:"currentNotInList,omitempty"`
	ListChanged      bool   `json:"listChanged,omitempty"`
}

func NewRouteNote(list config.RouteStatus) *RouteNote {
	note := &RouteNote{Source: list.Source, Unreadable: list.Unreadable}
	if list.ProfileMissing() {
		note.Problem, note.Profile = list.Problem, list.Profile
	}
	return note
}

func (n RouteNote) UnreadableText() string {
	return config.RouteStatus{Problem: n.Problem, Profile: n.Profile}.UnreadableText()
}

const CurrentRouteName = "route-current.yaml"

const currentRouteLimit = 64 << 10

type currentRoute struct {
	Version int          `yaml:"version"`
	Route   config.Route `yaml:"route"`
}

func LoadCurrentRoute(stateDir string) (config.Route, bool) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, CurrentRouteName))
	if err != nil {
		return config.Route{}, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, currentRouteLimit+1))
	if err != nil || len(raw) > currentRouteLimit {
		return config.Route{}, false
	}
	return decodeCurrentRoute(raw)
}

func decodeCurrentRoute(raw []byte) (config.Route, bool) {
	var rec currentRoute
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if dec.Decode(&rec) != nil || rec.Version != 1 || rec.Route.ID == "" || rec.Route.ID == state.Primary {
		return config.Route{}, false
	}
	if rec.Route.Billing == "" {
		rec.Route.Billing = config.DerivedRouteBilling(rec.Route)
	}
	return rec.Route, true
}

func saveCurrentRoute(stateDir string, rt config.Route) error {
	if billing.Of(rt.Billing) != billing.Metered {
		rt.Billing = ""
	}
	rt.Lanes, rt.LanesReturn = "", ""
	raw, err := yaml.Marshal(currentRoute{Version: 1, Route: rt})
	if err != nil || len(raw) > currentRouteLimit {
		return errors.New("current route record could not be written")
	}
	path := filepath.Join(stateDir, CurrentRouteName)
	if old, err := snapshot.ReadFile(path); err == nil && bytes.Equal(old, raw) {
		return nil
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".route-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(name, path)
}

func EffectiveRoutes(cfg *config.Config, st state.File) (*config.Fallbacks, bool) {
	return effectiveRoutesWith(cfg, st, LoadCurrentRoute)
}

func DiagnosticRoutes(cfg *config.Config, st state.File) *config.Fallbacks {
	fb, _ := effectiveRoutesWith(cfg, st, func(dir string) (config.Route, bool) {
		raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, CurrentRouteName), currentRouteLimit)
		if err != nil {
			return config.Route{}, false
		}
		return decodeCurrentRoute(raw)
	})
	return fb
}

func effectiveRoutesWith(cfg *config.Config, st state.File, load func(string) (config.Route, bool)) (*config.Fallbacks, bool) {
	fb := cfg.FallbackSet
	target := st.Target()
	if !cfg.Loop.FollowsStandard() || target == state.Primary {
		return fb, false
	}
	if c, ok := fb.Find(target); ok && !c.Disabled {
		return fb, false
	}
	rt, ok := load(cfg.Loop.StateDir)
	if !ok || rt.ID != target {
		return fb, false
	}
	c, ok := config.ResolveSaved(cfg.Loop, rt, fb)
	if !ok {
		return fb, false
	}
	return config.WithCurrentRoute(fb, c), true
}

func (t *tick) keepCurrentRoute() {
	if !t.loop.FollowsStandard() {
		return
	}
	fb, outside := EffectiveRoutes(t.cfg, t.st)
	t.fb, t.routeOutsideList = fb, outside
	if outside {
		t.warn("current route %q is no longer in this loop's route list; staying on it until the ordinary rules move the loop", t.st.Target())
	}
}

func (t *tick) saveRouteRecord() {
	if t.opts.DryRun {
		return
	}
	if err := SaveCurrentRoute(t.cfg, t.fb, t.st.Target()); err != nil {
		t.warn("could not save the current route record: %v", err)
	}
}

func SaveCurrentRoute(cfg *config.Config, fb *config.Fallbacks, target string) error {
	if !cfg.Loop.FollowsStandard() || target == state.Primary {
		return nil
	}
	c, ok := fb.Find(target)
	if !ok {
		return nil
	}
	rt, ok := config.RouteOf(cfg.Loop, c)
	if !ok {
		return errors.New("the route cannot be described as a standard route")
	}
	return saveCurrentRoute(cfg.Loop.StateDir, rt)
}

func (t *tick) noteRouteList() {
	list := t.cfg.RouteList
	if list.Source != config.RoutesStandard {
		if !t.opts.DryRun {
			t.st.RoutesUnreadable, t.st.RoutesDigest = false, ""
		}
		return
	}
	for _, w := range list.Warnings {
		t.warn("%s", w)
	}
	changed := !t.opts.DryRun && list.Digest != "" && t.st.RoutesDigest != "" && list.Digest != t.st.RoutesDigest
	if list.Digest != "" && !t.opts.DryRun {
		t.st.RoutesDigest = list.Digest
	}
	t.incidentRouteListChanged = changed
	if list.Unreadable || t.routeOutsideList || changed {
		t.res.Routes = NewRouteNote(list)
		t.res.Routes.CurrentNotInList, t.res.Routes.ListChanged = t.routeOutsideList, changed
	}
	if list.Unreadable {
		t.warn("%s", list.UnreadableText())
	}
	if list.Unreadable == t.st.RoutesUnreadable || t.opts.DryRun {
		return
	}
	key := "routes-readable"
	if list.Unreadable {
		key = "routes-unreadable"
	}
	if !t.reserveReport(key) {
		return
	}
	t.st.RoutesUnreadable = list.Unreadable
	data := map[string]any{"reason": "standard_route_list_unreadable", "target": t.res.Target}
	if list.ProfileMissing() {
		data["reason"], data["profile"] = config.RoutesProfileMissing, list.Profile
	}
	if list.Unreadable {
		t.report("degraded", fmt.Sprintf("%s: %s; the loop stays on its current route and will not hand off", t.loop.Name, list.UnreadableText()), data)
	} else {
		t.report("recovered", fmt.Sprintf("%s: the standard route list can be used again", t.loop.Name), data)
	}
}
