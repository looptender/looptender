package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestCapturedConfigPrivateAdmission(t *testing.T) {
	for _, target := range []string{"primary", "fallback"} {
		for _, admission := range []string{"private", "public", "link"} {
			t.Run(target+"/"+admission, func(t *testing.T) {
				dir := t.TempDir()
				p := filepath.Join(dir, "loop.yaml")
				body := valid
				altered := p
				sourceIndex := 0
				if target == "fallback" {
					body += "  fallbacks: fallback.yaml\n"
					altered = filepath.Join(dir, "fallback.yaml")
					sourceIndex = 1
					if e := os.WriteFile(altered, []byte(validFallbacks), 0600); e != nil {
						t.Fatal(e)
					}
				}
				if e := os.WriteFile(p, []byte(body), 0600); e != nil {
					t.Fatal(e)
				}
				if admission == "public" {
					if e := os.Chmod(altered, 0644); e != nil {
						t.Fatal(e)
					}
				}
				if admission == "link" {
					if e := os.Rename(altered, altered+"-target"); e != nil {
						t.Fatal(e)
					}
					if e := os.Symlink(altered+"-target", altered); e != nil {
						t.Skipf("regular symlink unavailable: %v", e)
					}
				}
				ordinary, e := Load(p)
				if e != nil {
					t.Fatal(e)
				}
				defaultCapture, e := LoadCaptured(p, CaptureOptions{})
				if e != nil || !defaultCapture.Complete {
					t.Fatalf("default changed: %v", e)
				}
				ordinary.readAt = defaultCapture.Config.readAt
				if !reflect.DeepEqual(ordinary, defaultCapture.Config) {
					t.Fatal("ordinary/default config semantics differ")
				}
				got, e := LoadCaptured(p, CaptureOptions{PrivateNoFollow: true})
				unsupported := runtime.GOOS != "darwin" && runtime.GOOS != "linux"
				if unsupported {
					sourceIndex = 0
				}
				if admission == "private" && !unsupported {
					if e != nil || !got.Complete || got.Config == nil || len(got.Sources) != len(defaultCapture.Sources) {
						t.Fatalf("private control: %+v %v", got, e)
					}
					got.Config.readAt = defaultCapture.Config.readAt
					if !reflect.DeepEqual(got, defaultCapture) {
						t.Fatal("private policy changed parsed fields or source evidence")
					}
				} else {
					if !errors.Is(e, ErrCaptureUnavailable) || got.Complete || got.Config != nil || len(got.Sources) != sourceIndex+1 {
						t.Fatalf("strict refusal: %+v %v", got, e)
					}
					failed := got.Sources[sourceIndex]
					if failed.Bytes != 0 || failed.SHA256 != "" || failed.Problem == "" {
						t.Fatal("failed acquisition leaked evidence")
					}
					if unsupported && failed.Problem != "unsupported" {
						t.Fatal("Windows privacy presented as POSIX proof")
					}
				}
			})
		}
	}
}

func TestCapturedConfigPrivateStandardPolicy(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("strict primary admission unsupported")
	}
	p := loopFile(t, bbLoop)
	routes := writeRoutes(t, capturedStandardList(t))
	link := filepath.Join(filepath.Dir(routes), "linked.yaml")
	if e := os.Symlink(routes, link); e != nil {
		t.Fatal(e)
	}
	for _, selected := range []string{"", link, filepath.Join(filepath.Dir(routes), "missing.yaml")} {
		ordinary, e := LoadCaptured(p, CaptureOptions{StandardRoutesPath: selected})
		if e != nil {
			t.Fatal(e)
		}
		strict, e := LoadCaptured(p, CaptureOptions{StandardRoutesPath: selected, PrivateNoFollow: true})
		if e != nil || strict.Config == nil {
			t.Fatal("standard policy changed", e)
		}
		strict.Config.readAt = ordinary.Config.readAt
		if !reflect.DeepEqual(strict, ordinary) {
			t.Fatal("approved standard-link/missing-source semantics changed")
		}
		if strict.Complete != (selected == link) {
			t.Fatal("unselected/missing standard source must remain incomplete")
		}
	}
}
