package displayname

import (
	"regexp"

	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/state"
)

const continuedMark = " · continued "

var continuedTitles = []*regexp.Regexp{
	regexp.MustCompile(`^(.+)` + continuedMark + `[a-f0-9]{8}$`),
	regexp.MustCompile(`^From “(.+)” · keepgoing: .+ \(continued, [a-f0-9]{8}\)$`),
}

func ContinuedTitle(name, provider, token string) string {
	return forProvider(name, provider) + continuedMark + token
}

func WithoutContinuation(title string) string {
	for _, form := range continuedTitles {
		if m := form.FindStringSubmatch(title); m != nil {
			return m[1]
		}
	}
	return title
}

func forProvider(name, provider string) string {
	if p, ok := coordname.Parse(name); ok {
		return coordname.Name(p.Project, coordname.ProviderName(provider, ""), p.Number)
	}
	plain, _ := state.DisplayNameFromTitle(name, nil)
	return plain
}
