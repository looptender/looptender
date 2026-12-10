package main

import (
	"regexp"
	"strings"
	"testing"
)

func dockUIText(t *testing.T, name string) string {
	t.Helper()
	b, err := dockUI.ReadFile("dockui/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cssRule(t *testing.T, css, sel string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(sel) + ` \{([^}]*)\}`).FindStringSubmatch(css)
	if m == nil {
		t.Fatalf("dock.css has no rule %q", sel)
	}
	return m[1]
}

func TestDockHeaderButtonLabelsStayOnOneLineH1(t *testing.T) {
	css, html := dockUIText(t, "dock.css"), dockUIText(t, "index.html")
	for sel, wants := range map[string][]string{
		".tools .btn":         {"white-space: nowrap", "min-height: 2.25rem"},
		".tools":              {"flex: none"},
		".status":             {"flex: 1 1 0", "min-width: 0", "min-height: 2.25rem"},
		".readline":           {"max-height: 2.25rem", "line-height: 1.125rem", "-webkit-line-clamp: 2"},
		".tools .btn::before": {"inset: -0.25rem 0"},
	} {
		rule := cssRule(t, css, sel)
		for _, want := range wants {
			if !strings.Contains(rule, want) {
				t.Errorf("%s lacks %q", sel, want)
			}
		}
	}
	stack, phone := strings.Index(css, "@media (max-width: 60rem)"), strings.Index(css, "@media (max-width: 34rem)")
	if stack < 0 || phone < 0 || !strings.Contains(css[stack:], ".status { order: 3; flex-basis: 100%;") || !strings.Contains(css[phone:], ".tools .btn span { position: absolute;") {
		t.Error("the status line must take its own row before the button labels are hidden")
	}
	if !strings.Contains(cssRule(t, css, `.tools .btn[aria-pressed="true"]`), "box-shadow: inset 0 -2px 0") ||
		!strings.Contains(css, `.tools .btn[aria-pressed="true"] { background: Highlight;`) {
		t.Error("a pressed header toggle must be shown by more than colour, and in forced colours")
	}
	if !strings.Contains(html, `id="identifiers" aria-pressed="false" aria-label="Show identifiers, lane titles and notes" title="Show identifiers, lane titles and notes">`) ||
		!strings.Contains(html, `<span>Identifiers</span></button>`) {
		t.Error("the identifiers toggle must show a short label and keep its full name")
	}
}
