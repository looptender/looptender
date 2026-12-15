package displayname

import (
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/state"
)

func WithRole(label, source string, role *state.LoopRole, provider string) string {
	if role == nil || role.Role != state.RoleCoordinator || role.Project == "" || role.Number < 1 || provider == "" {
		return label
	}
	if source != state.DisplayNameSet && source != state.DisplayNameInherited {
		return label
	}
	shown, ok := coordname.Parse(label)
	if !ok || shown.Number != role.Number || coordname.LooseKey(shown.Project) != coordname.LooseKey(role.Project) {
		return label
	}
	name := coordname.Name(role.Project, coordname.ProviderName(provider, ""), role.Number)
	if masked, _ := MaskIdentifiers(state.CleanDisplayName(name)); masked != "" {
		return masked
	}
	return label
}
