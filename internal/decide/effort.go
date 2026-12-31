package decide

import "slices"

const withWorkflows = "ultracode"

var effortScale = []string{"none", "minimal", "low", "medium", "high", "xhigh", withWorkflows, "max", "ultra", "persistent"}

func EffortRaised(from, to string) bool {
	if from == to || from == "" {
		return false
	}
	i, j := slices.Index(effortScale, from), slices.Index(effortScale, to)
	return i < 0 || j < 0 || j > i
}

func EffortsDownFrom(level string) []string {
	i := slices.Index(effortScale, level)
	if i < 0 {
		return []string{level}
	}
	down := slices.DeleteFunc(slices.Clone(effortScale[:i+1]), func(l string) bool { return l == withWorkflows && l != level })
	slices.Reverse(down)
	return down
}

func EffortToRestore(noted, afterStep, now string) string {
	if noted != "" && now == afterStep {
		return noted
	}
	return now
}
