// Package displayname selects bounded display labels from saved structured
// metadata. Labels never identify a loop for decisions, controls or history.
package displayname

import "github.com/looptender/looptender/internal/state"

// Resolve applies the shared display-name policy. The caller supplies bounded,
// validated state records; nameErr suppresses automatic title selection when
// display-name provenance could not be read safely. A title for another thread
// never supplies the current name. This function performs no I/O.
func Resolve(slug, thread string, name *state.DisplayName, nameErr error, title *state.ThreadTitle) (label, source string) {
	label, source = slug, "slug"
	auto := nameErr == nil && (name == nil || state.AutoDisplayNameSource(name.Source))
	if nameErr == nil && name != nil && (!auto || name.Source == state.DisplayNameInheritedTitle) {
		if masked, _ := MaskIdentifiers(state.CleanDisplayName(name.Name)); masked != "" {
			label, source = masked, name.Source
		}
	}
	if auto && thread != "" && title != nil && title.Thread == thread {
		if masked, _ := MaskIdentifiers(state.CleanDisplayName(title.Title)); masked != "" {
			label, source = masked, state.DisplayNameThreadTitle
		}
	}
	return label, source
}
