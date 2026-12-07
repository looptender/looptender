//go:build !linux && !darwin

package userdir

func exchange(a, b string) error { return errNoExchange }
