package main

import (
	"errors"
	"flag"

	"github.com/looptender/looptender/internal/config"
)

func configFlagHelp(what string) string { return what + " (" + config.DefaultHelp + ")" }

var errEmptyConfig = errors.New("-c was given an empty path; name the configuration file, or leave -c out to use the one in this directory")

func configPath(fs *flag.FlagSet, given string) (string, error) {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == "c" })
	switch {
	case set && given == "":
		return "", errEmptyConfig
	case set:
		return given, nil
	}
	return config.DefaultPath()
}

func configDefault(e env, name string, fs *flag.FlagSet, path *string) bool {
	p, err := configPath(fs, *path)
	if err != nil {
		e.errf("%s: %v", name, err)
		return false
	}
	*path = p
	return true
}
