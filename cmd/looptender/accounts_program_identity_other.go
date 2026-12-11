//go:build !unix

package main

func accountProgramIdentity(string) (string, bool) { return "", false }
