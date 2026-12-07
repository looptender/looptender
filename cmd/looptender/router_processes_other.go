//go:build !unix

package main

func routerRunCommand(e env, _ []string) int {
	e.errf("router: not supported on this system yet")
	return exitFailed
}

func routerFrontCommand(e env, _ []string) int {
	e.errf("front: not supported on this system yet")
	return exitFailed
}
