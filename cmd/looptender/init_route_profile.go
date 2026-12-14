package main

import (
	"fmt"
	"io"

	"github.com/looptender/looptender/internal/config"
)

type initRouteProfileReport struct {
	Name string `json:"name"`
	From string `json:"from"`
}

type routeProfileMissingError struct {
	loop    string
	profile string
}

func (e *routeProfileMissingError) Error() string {
	return fmt.Sprintf("loop %s keeps to route profile %s, which is not in the standard route list (%s); put the profile back in routes.yaml, or remove loop.route_profile from that loop, then run this again", e.loop, e.profile, config.RoutesProfileMissing)
}

func predecessorRouteProfile(path string) (profile, loop string, err error) {
	if path == "" {
		return "", "", nil
	}
	pred, err := config.Load(path)
	if err != nil {
		return "", "", err
	}
	return pred.Loop.RouteProfile, pred.Loop.Name, nil
}

func (o *initOptions) carryRouteProfile(standard *config.Routes) error {
	profile, from, err := predecessorRouteProfile(o.succeeds)
	o.routeProfile, o.routeProfileFrom = "", ""
	if standard == nil {
		if profile != "" {
			o.routeProfileFrom = from
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("--routes standard: the earlier loop's configuration could not be read, so whether it keeps to a route profile is unknown: %w", err)
	}
	if profile == "" {
		return nil
	}
	if _, ok := standard.ForProfile(profile); !ok {
		return &routeProfileMissingError{loop: from, profile: profile}
	}
	o.routeProfile, o.routeProfileFrom = profile, from
	return nil
}

func printInitRouteProfile(w io.Writer, cfg *config.Config, o initOptions) {
	switch {
	case cfg == nil || o.routeProfileFrom == "":
	case cfg.Loop.RouteProfile == "":
		fmt.Fprintf(w, "Route profile: loop %s keeps to a profile of the standard route list; this loop does not follow that list, so no profile is carried over.\n", o.routeProfileFrom)
	default:
		fmt.Fprintf(w, "Route profile: %s, carried over from loop %s; this loop uses only that profile's routes.\n", cfg.Loop.RouteProfile, o.routeProfileFrom)
	}
}
