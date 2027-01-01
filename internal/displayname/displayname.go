package displayname

import "github.com/looptender/looptender/internal/state"

func Resolve(slug, thread string, name *state.DisplayName, nameErr error, title *state.ThreadTitle) (label, source string) {
	label, source = slug, "slug"
	auto := nameErr == nil && (name == nil || state.AutoDisplayNameSource(name.Source))
	if nameErr == nil && name != nil && (!auto || name.Source == state.DisplayNameInheritedTitle) {
		if masked, _ := MaskIdentifiers(state.CleanDisplayName(WithoutContinuation(name.Name))); masked != "" {
			label, source = masked, name.Source
		}
	}
	if auto && thread != "" && title != nil && title.Thread == thread {
		if masked, _ := MaskIdentifiers(state.CleanDisplayName(WithoutContinuation(title.Title))); masked != "" {
			label, source = masked, state.DisplayNameThreadTitle
		}
	}
	return label, source
}
