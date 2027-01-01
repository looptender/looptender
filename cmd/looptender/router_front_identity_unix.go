//go:build unix

package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/loopcert"
)

const ownFrontLimit = 2 * time.Second

var frontPortWords = map[frontVerdict]string{
	frontUnknown:      "unknown",
	frontAnswers:      "own",
	frontNotAnswering: "not_answering",
	frontHeldByOther:  "other_program",
	frontOtherFolder:  "other_folder",
	frontUnidentified: "unknown",
	frontPlain:        "no_certificate",
	frontUnproven:     "unproven",
}

func checkFront(ctx context.Context, dir string, t frontTarget, limit time.Duration) frontVerdict {
	v, _ := identifyFront(ctx, dir, t, limit)
	return v
}

func identifyFront(ctx context.Context, dir string, t frontTarget, limit time.Duration) (frontVerdict, front.Health) {
	v, health := askFront(ctx, t, limit)
	if v == frontAnswers {
		v = ownFront(dir, t, health)
	}
	return v, health
}

func ownFront(dir string, t frontTarget, health front.Health) frontVerdict {
	if !strings.HasPrefix(t.url, "https://") {
		if own, err := channel.FolderIdentity(dir); err == nil && health.Folder != "" && health.Folder != own {
			return frontOtherFolder
		}
		return frontPlain
	}
	if _, err := channel.CheckDirectory(dir); err != nil || health.Front != front.Protocol || canonicalDir(t.trust) != filepath.Join(canonicalDir(dir), routerFrontCertName) {
		return frontUnidentified
	}
	return frontAnswers
}

func foreignFrontAdvice(dir string, t frontTarget, v frontVerdict) (problem, fix string) {
	switch v {
	case frontOtherFolder:
		return "port " + t.port() + " is answered by the account router of another router folder, which does not use the settings of this one",
			"Stop that router, with `looptender router service remove --dir` and its folder or by ending its `looptender router front`, or give this one a free port with `looptender router service install --port`, then turn switching on again"
	case frontPlain:
		return plainFrontAdvice(dir)
	case frontUnproven:
		install := "looptender router service install"
		if rec, recorded, err := readRouterServiceRecord(dir); err == nil && recorded {
			install = routerServiceInstallCommand(rec)
		}
		return unprovenFront(t), "Install the router service again, in Terminal, which makes the file again: " + install
	case frontUnidentified:
		restart := "restart that `looptender router front`"
		if rec, recorded, err := readRouterServiceRecord(dir); err == nil && recorded {
			command := routerServiceInstallCommand(rec)
			if rec.Backend == "systemd" {
				command = "systemctl --user restart " + rec.FrontLabel
			}
			restart = "restart it yourself, in Terminal: " + command
		}
		return "it is unknown whether the front on port " + t.port() + " belongs to this router folder",
			"If an earlier looptender started it, it cannot say; " + restart
	}
	return "", ""
}

func unprovenFront(t frontTarget) string {
	return "the front's certificate on port " + t.port() + " cannot be checked, because " + filepath.Join(filepath.Dir(t.trust), routerFrontKeyName) + " is missing, cannot be read, or can be read by others"
}

func plainFrontAdvice(dir string) (problem, fix string) {
	install := "looptender router service install"
	if rec, recorded, err := readRouterServiceRecord(dir); err == nil && recorded {
		install = routerServiceInstallCommand(rec)
	}
	return "the router's front is set up without TLS, so it has no certificate that shows it belongs to this router folder",
		"Turn switching off and on again in Studio, which sets the router service up with its certificate, or run these yourself, in Terminal, one after the other: looptender router off; " + install + "; looptender router on"
}

func plainServiceFront(dir string) (foreignFront, bool) {
	rec, recorded, err := readRouterServiceRecord(dir)
	if err != nil || !recorded || rec.TLS {
		return foreignFront{}, false
	}
	problem, fix := plainFrontAdvice(dir)
	return foreignFront{problem, fix}, true
}

func plainPointers(dir string) bool {
	ps, err := readPointerState(dir)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(pointedTargets(ps), func(t frontTarget) bool { return strings.HasPrefix(t.url, "http://") })
}

func portTaken(ctx context.Context, port int) bool {
	c, err := (&net.Dialer{Timeout: pointerProbeLimit}).DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func heldFrontAdvice(t frontTarget) string {
	return frontProblem(t, frontHeldByOther) + ". Stop that program, or give the router a free port with `looptender router service install --port`"
}

func routerServiceFront(rec routerServiceRecord) (frontTarget, bool) {
	scheme := "http"
	if rec.TLS {
		scheme = "https"
	}
	return frontTarget{url: scheme + "://127.0.0.1:" + strconv.Itoa(rec.Port), trust: filepath.Join(rec.Dir, routerFrontCertName)}, rec.Port > 0
}

func foreignServiceFront(ctx context.Context, dir string) (foreignFront, bool) {
	rec, recorded, err := readRouterServiceRecord(dir)
	target, ok := routerServiceFront(rec)
	if err != nil || !recorded || !ok {
		return foreignFront{}, false
	}
	v := checkFront(ctx, dir, target, pointerProbeLimit)
	if plain, ok := plainServiceFront(dir); ok && v != frontOtherFolder {
		return plain, true
	}
	problem, fix := foreignFrontAdvice(dir, target, v)
	return foreignFront{problem, fix}, problem != ""
}

func frontCertificateNotRenewed(ctx context.Context, dir string) (foreignFront, bool) {
	rec, recorded, err := readRouterServiceRecord(dir)
	target, ok := routerServiceFront(rec)
	if err != nil || !recorded || !ok || !rec.TLS {
		return foreignFront{}, false
	}
	pem, err := os.ReadFile(target.trust)
	if err != nil {
		return foreignFront{}, false
	}
	leaf, err := loopcert.Parse(pem)
	now := pointerClock()
	if err != nil || !now.Add(loopcert.Renew).After(leaf.NotAfter) {
		return foreignFront{}, false
	}
	ends := "ends on "
	if now.After(leaf.NotAfter) {
		ends = "ended on "
	}
	if v := checkFront(ctx, dir, target, pointerProbeLimit); v != frontAnswers && v != frontHeldByOther {
		return foreignFront{}, false
	}
	return foreignFront{"the front's certificate " + ends + leaf.NotAfter.Local().Format("Jan 2 2006") + ", and the front has not renewed it",
		"Sessions refuse the front once it has ended. Check that " + dir + " can be written and its disk has room; the front tries again every few minutes"}, true
}

func ownFrontRefusal(ctx context.Context, dir, frontURL string) string {
	target := frontTarget{url: strings.TrimSuffix(frontURL, "/"), trust: filepath.Join(dir, routerFrontCertName)}
	v := checkFront(ctx, dir, target, ownFrontLimit)
	if v == frontAnswers {
		return ""
	}
	if problem, fix := foreignFrontAdvice(dir, target, v); problem != "" {
		return problem + ". " + fix
	}
	if v == frontHeldByOther {
		return heldFrontAdvice(target)
	}
	return "the router service is installed but its front does not answer at " + target.url + ". Check it with `looptender router service status`"
}
