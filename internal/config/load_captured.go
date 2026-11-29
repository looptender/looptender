package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/textfile"
)

// CaptureMaxBytes is the per-source admission ceiling for this inspection API,
// not a new limit on ordinary Load. A loop has at most two config sources:
// its own file plus either its fallback file or a standard list.
const CaptureMaxBytes int64 = 1 << 20

// CaptureOptions selects a bounded acquisition. MaxBytes zero uses the ceiling;
// positive values may lower it. StandardRoutesPath must be explicitly selected
// (absolute) when a loop follows standard routes. Empty means selection unknown,
// not permission to inspect ambient user configuration. No prompt, WORK, account,
// credential, executable or runtime file is opened.
type CaptureOptions struct {
	MaxBytes           int64
	StandardRoutesPath string
	// PrivateNoFollow opts primary/fallback acquisition into setup admission.
	// Standard routes retain their separate approved link/ownership policy.
	PrivateNoFollow bool
}

type SourceKind string

const (
	SourceConfig         SourceKind = "config"
	SourceFallbacks      SourceKind = "fallbacks"
	SourceStandardRoutes SourceKind = "standard_routes"
)

// SourceCapture describes the bytes used for parsing, not current filesystem
// identity or authority. Paths and hashes are private and excluded from JSON.
// Problem is a fixed reason; invalid captures never expose YAML/parser errors.
type SourceCapture struct {
	Kind    SourceKind `json:"kind"`
	Path    string     `json:"-"`
	SHA256  string     `json:"-"`
	Bytes   int64      `json:"bytes"`
	Problem string     `json:"problem,omitempty"`
}

// CapturedConfig is an inspection result, not upgrade or runtime permission.
// Complete means every selected configuration source was acquired and parsed;
// it says nothing about unrelated files, WORK, inventory, or snapshot atomicity.
// An unusable standard list preserves normal warning-only config validity but
// leaves Complete false. Config is private and deliberately not serialized.
// For later freshness comparison, call LoadCaptured again with the same options;
// do not substitute the ordinary CheckSources/SourcesUnavailable filesystem APIs.
type CapturedConfig struct {
	Config   *Config         `json:"-"`
	Sources  []SourceCapture `json:"sources"`
	Complete bool            `json:"complete"`
}

var (
	ErrCaptureOptions     = errors.New("invalid configuration capture options")
	ErrCaptureUnavailable = errors.New("configuration source capture unavailable")
	ErrCapturedInvalid    = errors.New("captured configuration is invalid")
)

// LoadCaptured parses, hashes and resolves each source from one bounded read.
// By default regular-target symlinks are supported; their spelling is the base for
// relative paths. Standard lists retain their ownership/private-mode rules.
// This does not authenticate parents or provide a filesystem I/O deadline or a
// multi-file transaction. A changing source must be reconciled by its caller.
func LoadCaptured(path string, options CaptureOptions) (CapturedConfig, error) {
	return loadCaptured(path, options, captureReader(options))
}

// One acquisition policy shared with immutable edit captures.
func captureReader(options CaptureOptions) captureRead {
	read := readConfigCapture
	if options.PrivateNoFollow {
		read = func(kind SourceKind, path string, limit int64) ([]byte, error) {
			if kind == SourceStandardRoutes {
				return readConfigCapture(kind, path, limit)
			}
			raw, _, err := textfile.ReadPrivateRegularNoFollow(path, limit)
			return raw, err
		}
	}
	return read
}

type captureRead func(SourceKind, string, int64) ([]byte, error)

func loadCaptured(path string, o CaptureOptions, read captureRead) (CapturedConfig, error) {
	out := CapturedConfig{Sources: []SourceCapture{}}
	if o.MaxBytes == 0 {
		o.MaxBytes = CaptureMaxBytes
	}
	if o.MaxBytes < 1 || o.MaxBytes > CaptureMaxBytes || path == "" || (o.StandardRoutesPath != "" && !filepath.IsAbs(o.StandardRoutesPath)) {
		return out, ErrCaptureOptions
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return out, ErrCaptureOptions
	}
	acquire := func(kind SourceKind, path string) ([]byte, error) {
		raw, err := read(kind, path, o.MaxBytes)
		s := SourceCapture{Kind: kind, Path: path}
		// Enforce the seam's contract even for an injected acquisition: errors may
		// never produce a parsed prefix, and a size violation cannot be hidden.
		if err == nil && int64(len(raw)) > o.MaxBytes {
			err = textfile.ErrTooLarge
		}
		if err != nil {
			raw = nil
			s.Problem = captureProblem(err)
		} else {
			s.Bytes = int64(len(raw))
			s.SHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		out.Sources = append(out.Sources, s)
		return raw, err
	}
	raw, err := acquire(SourceConfig, path)
	if err != nil {
		return out, ErrCaptureUnavailable
	}
	cfg, err := parseResolvedConfig(path, raw)
	if err != nil {
		out.Sources[0].Problem = "invalid"
		return out, ErrCapturedInvalid
	}
	if cfg.Loop.Fallbacks != "" {
		raw, err = acquire(SourceFallbacks, cfg.Loop.Fallbacks)
		if err != nil {
			return out, ErrCaptureUnavailable
		}
		fb, e := parseResolvedFallbacks(cfg.Loop.Fallbacks, raw)
		if e != nil {
			out.Sources[1].Problem = "invalid"
			return out, ErrCapturedInvalid
		}
		cfg.FallbackSet = fb
		cfg.RouteList = RouteStatus{Source: "own"}
		if cfg.Loop.fitTickTimeout(fb.Probe.Timeout.Duration) != nil {
			return out, ErrCapturedInvalid
		}
	} else if cfg.Loop.FollowsStandard() {
		cfg.RouteList = RouteStatus{Source: RoutesStandard}
		if o.StandardRoutesPath == "" {
			out.Sources = append(out.Sources, SourceCapture{Kind: SourceStandardRoutes, Problem: "selection_unavailable"})
			cfg.acceptStandardRoutes(nil, routesRefusal(RoutesUnreadableFile, "standard route source was not selected"))
		} else {
			selected := filepath.Clean(o.StandardRoutesPath)
			raw, err = acquire(SourceStandardRoutes, selected)
			cfg.routesSource = sourceSnapshot{path: selected, absent: true}
			var routes *Routes
			if err == nil {
				cfg.routesSource = snapshot(selected, raw)
				routes, err = ParseRoutes(raw)
				if err != nil {
					err = routesRefusal(RoutesInvalid, err.Error())
					out.Sources[len(out.Sources)-1].Problem = RoutesInvalid
				} else {
					routes.source = cfg.routesSource
				}
			}
			cfg.acceptStandardRoutes(routes, standardCaptureError(err))
		}
	}
	if err := cfg.checkTimingSteps(); err != nil {
		if !cfg.Loop.FollowsStandard() {
			return out, ErrCapturedInvalid
		}
		cfg.TimingStepsUnavailable = err.Error()
		cfg.RouteList.Warnings = append(cfg.RouteList.Warnings, "timing preview unavailable: "+err.Error())
	}
	out.Config = cfg
	out.Complete = true
	for _, s := range out.Sources {
		if s.Problem != "" {
			out.Complete = false
		}
	}
	return out, nil
}

func captureProblem(err error) string {
	var route *RoutesFileError
	switch {
	case errors.As(err, &route):
		return route.Code
	case errors.Is(err, textfile.ErrClose):
		return "close_failed"
	case errors.Is(err, textfile.ErrNotExist), errors.Is(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, textfile.ErrTooLarge):
		return "too_large"
	case errors.Is(err, textfile.ErrNotRegular):
		return "not_regular"
	case errors.Is(err, textfile.ErrUnsupported):
		return "unsupported"
	default:
		return "unreadable"
	}
}

func standardCaptureError(err error) error {
	if err == nil {
		return nil
	}
	if captureProblem(err) == "missing" {
		return os.ErrNotExist
	}
	var route *RoutesFileError
	if errors.As(err, &route) {
		return err
	}
	code := captureProblem(err)
	if code != "too_large" && code != "not_regular" {
		code = RoutesUnreadableFile
	}
	return routesRefusal(code, "standard route source unavailable")
}

func readConfigCapture(kind SourceKind, path string, limit int64) ([]byte, error) {
	if kind != SourceStandardRoutes {
		return textfile.ReadRegular(path, limit)
	}
	// Keep the normal standard-list privacy rules, including an owned symlink.
	// Metadata checks are not content reads. The final target descriptor supplies
	// both the private-file metadata and bytes; there is no LoadRoutes reread.
	if insideCheckout(path) {
		return nil, routesRefusal(RoutesInsideCheckout, "standard route source inside checkout")
	}
	link, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if link.Mode()&os.ModeSymlink != 0 && !ownedByUser(link) {
		return nil, routesRefusal(RoutesNotOwned, "standard route link not owned")
	}
	// Refuse a known non-private target before acquiring its contents, then
	// repeat the policy on the descriptor metadata returned with the capture.
	before, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if err := checkRoutesFile(before); err != nil {
		return nil, err
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	raw, info, err := textfile.ReadRegularNoFollow(target, limit)
	if err != nil {
		return nil, err
	}
	if err := checkRoutesFile(info); err != nil {
		return nil, err
	}
	return raw, nil
}
