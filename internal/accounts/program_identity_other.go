//go:build !unix

package accounts

func ProgramIdentity(string) (string, bool) { return "", false }
