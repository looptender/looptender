package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

const (
	newRouteName       = "the new route"
	routeEffortRefused = "effort_refused"
)

func routeEffortRefusal(provider, effort string) error {
	if effort == "" {
		return nil
	}
	levels := config.RouteEfforts(provider)
	name := studioProviderName(provider)
	if len(levels) == 0 {
		return fmt.Errorf("Looptender does not set an effort on a %s route. Leave the effort out.", name)
	}
	if !slices.Contains(levels, effort) {
		return fmt.Errorf("%q is not an effort Looptender knows for a %s route; choose one of %s.", bbLabel(effort, 40), name, strings.Join(levels, ", "))
	}
	ceiling, err := loadCeiling()
	if err != nil {
		return errors.New(ceilingUnreadProblem(newRouteName, err) + ".")
	}
	if problem := ceilingEffortProblem(newRouteName, effort, ceiling); problem != "" {
		return errors.New(problem + ".")
	}
	return nil
}

func routeEffortsOffered(provider string) []string {
	out := []string{}
	for _, level := range config.RouteEfforts(provider) {
		if routeEffortRefusal(provider, level) == nil {
			out = append(out, level)
		}
	}
	return out
}
