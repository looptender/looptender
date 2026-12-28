//go:build unix

package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/front"
)

const ownFrontLimit = 2 * time.Second

var frontPortWords = map[frontVerdict]string{
	frontUnknown:      "unknown",
	frontAnswers:      "own",
	frontNotAnswering: "not_answering",
	frontHeldByOther:  "other_program",
	frontOtherFolder:  "other_folder",
	frontUnidentified: "unknown",
}

func checkFront(ctx context.Context, dir string, t frontTarget, limit time.Duration) frontVerdict {
	v, health := askFront(ctx, t, limit)
	if v != frontAnswers {
		return v
	}
	own, err := channel.FolderIdentity(dir)
	switch {
	case err != nil || health.Front != front.Protocol:
		return frontUnidentified
	case health.Folder == own:
		return frontAnswers
	case health.Folder != "":
		return frontOtherFolder
	case strings.HasPrefix(t.url, "https://") && canonicalDir(t.trust) == filepath.Join(canonicalDir(dir), routerFrontCertName):
		return frontAnswers
	}
	return frontUnidentified
}

func foreignFrontAdvice(dir string, t frontTarget, v frontVerdict) (problem, fix string) {
	switch v {
	case frontOtherFolder:
		return "port " + t.port() + " is answered by the account router of another router folder, which does not use the settings of this one",
			"Stop that router, with `looptender router service remove --dir` and its folder or by ending its `looptender router front`, or give this one a free port with `looptender router service install --port`, then turn switching on again"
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
	problem, fix := foreignFrontAdvice(dir, target, checkFront(ctx, dir, target, pointerProbeLimit))
	return foreignFront{problem, fix}, problem != ""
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
	return "the router service is installed but its front does not answer at " + target.url + ". Check it with `looptender router service status`"
}
