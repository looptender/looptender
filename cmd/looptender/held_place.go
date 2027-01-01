package main

import "strings"

func hasCreationTime(identity string) bool {
	return identity != "" && !strings.HasSuffix(identity, ":")
}
