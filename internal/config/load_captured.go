package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/textfile"
)

const CaptureMaxBytes int64 = 1 << 20

type CaptureOptions struct {
	MaxBytes           int64
	StandardRoutesPath string
	PrivateNoFollow    bool
}

type SourceKind string

const (
	SourceConfig         SourceKind = "config"
	SourceFallbacks      SourceKind = "fallbacks"
	SourceStandardRoutes SourceKind = "standard_routes"
)

type SourceCapture struct {
	Kind    SourceKind `json:"kind"`
	Path    string     `json:"-"`
	SHA256  string     `json:"-"`
	Bytes   int64      `json:"bytes"`
	Problem string     `json:"problem,omitempty"`
}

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

func LoadCaptured(path string, options CaptureOptions) (CapturedConfig, error) {
	return loadCaptured(path, options, captureReader(options))
}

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
		if cfg.Loop.fitTickTimeout(fb.Probe.Timeout.Duration) != nil || cfg.Loop.checkInPlace(fb) != nil {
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
	cfg.leaveOutBillingMismatches()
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
