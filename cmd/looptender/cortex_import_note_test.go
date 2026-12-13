package main

import "fmt"

func importNote(id, kind, claim, prov, words, extra string) string {
	w := ""
	if words != "" {
		w = fmt.Sprintf(`,"verbatimStatement":%q`, words)
	}
	return fmt.Sprintf("# Proposal\n\n```cortex-record\n{\"schemaVersion\":1,\"id\":%q,\"kind\":%q,\"scope\":\"project/example\",\"claim\":%q,\"status\":\"active\",\"observedAt\":\"2030-01-04T00:00:00Z\"%s,\"provenance\":{\"kind\":%q,\"sourceRef\":\"%%s\"%s}}\n```\n", id, kind, claim, extra, prov, w)
}
