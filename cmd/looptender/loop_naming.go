package main

import (
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/state"
)

type loopNaming struct {
	DisplayName       string     `json:"displayName"`
	NameSource        string     `json:"nameSource"`
	ShortName         string     `json:"shortName,omitempty"`
	Slug              string     `json:"slug,omitempty"`
	Project           string     `json:"project,omitempty"`
	TitleDiffers      bool       `json:"titleDiffers,omitempty"`
	ThreadTitle       string     `json:"threadTitle,omitempty"`
	ThreadTitleReadAt *time.Time `json:"threadTitleReadAt,omitempty"`
}

const shortNameMax = 32

func shortName(name string) string {
	if utf8.RuneCountInString(name) <= shortNameMax {
		return name
	}
	r := []rune(name)[:shortNameMax-1]
	for i := len(r) - 1; i >= len(r)-8 && i > 0; i-- {
		if strings.ContainsRune("-_.: ", r[i]) {
			r = r[:i]
			break
		}
	}
	return strings.TrimRight(string(r), "-_.: ") + "…"
}

func namingOf(l config.Loop, thread, provider string) loopNaming {
	n := namingFallback(l.Name)
	n.ShortName = ""
	if len(l.Progress.Repositories) > 0 {
		if p := filepath.Base(filepath.Clean(l.Progress.Repositories[0])); p != "." && p != string(filepath.Separator) {
			n.Project = state.CleanLaneTitle(p)
		}
	}
	dn, nameErr := state.LoadDisplayName(l.StateDir)
	var title *state.ThreadTitle
	if thread != "" {
		title, _ = state.LoadThreadTitle(l.StateDir)
	}
	n.DisplayName, n.NameSource = displayname.Resolve(l.Name, thread, dn, nameErr, title)
	if role, err := state.LoadLoopRole(l.StateDir); err == nil {
		n.DisplayName = displayname.WithRole(n.DisplayName, n.NameSource, role, provider)
	}
	if thread != "" {
		if t := title; t != nil && t.Thread == thread {
			at := t.ReadAt
			n.ThreadTitle, n.ThreadTitleReadAt = t.Title, &at
			masked, _ := dockMaskNote(displayname.WithoutContinuation(t.Title))
			n.TitleDiffers = masked != n.DisplayName
		}
	}
	if s := shortName(n.DisplayName); s != n.DisplayName {
		n.ShortName = s
	}
	return n
}

func (n loopNaming) withoutPrivate() loopNaming {
	n.ThreadTitle, n.ThreadTitleReadAt = "", nil
	return n
}

func (n loopNaming) nameLine() string {
	if n.DisplayName == n.Slug {
		return n.Slug
	}
	return n.DisplayName + " (loop " + n.Slug + ")"
}

func namingFallback(slug string) loopNaming {
	n := loopNaming{DisplayName: slug, NameSource: "slug", Slug: slug}
	if s := shortName(slug); s != slug {
		n.ShortName = s
	}
	return n
}

func (n loopNaming) withSlug(slug string) loopNaming {
	n.Slug = slug
	return n
}

func listNaming(name string, n *loopNaming, private bool) *loopNaming {
	if n == nil || n.DisplayName == "" {
		return nil
	}
	c := *n
	if !private {
		c = c.withoutPrivate()
	}
	c.Slug = ""
	if c.DisplayName == name && (c.NameSource == "slug" || c.NameSource == "") && c.Project == "" && c.ShortName == "" && !c.TitleDiffers && c.ThreadTitle == "" {
		return nil
	}
	return &c
}

func listNameLine(name string, n *loopNaming) string {
	if n == nil {
		return name
	}
	return n.withSlug(name).nameLine()
}

func namingForConfig(cfg *config.Config) loopNaming {
	thread, provider := currentThreadAndProvider(cfg)
	return namingOf(cfg.Loop, thread, provider)
}

func currentThreadAndProvider(cfg *config.Config) (thread, provider string) {
	if st, err := state.Load(cfg.Loop.StateDir); err == nil {
		if a, known := currentAgent(cfg, st); known {
			provider = a.Provider
			if a.Adapter == "bb" && a.BB != nil {
				thread = a.BB.Thread
			}
		}
	}
	return thread, provider
}

func recordedCoordinatorRole(stateDir string) (coordinator bool, project string, number int) {
	role, err := state.LoadLoopRole(stateDir)
	if err != nil || role == nil || role.Role != state.RoleCoordinator {
		return false, "", 0
	}
	return true, role.Project, role.Number
}

func shownNameWith(cfg *config.Config, dn *state.DisplayName) string {
	thread, provider := currentThreadAndProvider(cfg)
	var title *state.ThreadTitle
	if thread != "" {
		title, _ = state.LoadThreadTitle(cfg.Loop.StateDir)
	}
	label, source := displayname.Resolve(cfg.Loop.Name, thread, dn, nil, title)
	if role, err := state.LoadLoopRole(cfg.Loop.StateDir); err == nil {
		label = displayname.WithRole(label, source, role, provider)
	}
	return label
}

func currentAgent(cfg *config.Config, st state.File) (config.Agent, bool) {
	if st.Target() == state.Primary {
		return cfg.Loop.Agent, true
	}
	if c, ok := effectiveRoutes(cfg, st).Find(st.Target()); ok && !c.Disabled {
		return st.CandidateAgent(c)
	}
	return config.Agent{}, false
}
