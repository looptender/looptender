package cortexrecords

import (
	"bytes"
	"strings"
)

func HasRecordFence(content []byte) bool {
	for _, raw := range bytes.Split(content, []byte{'\n'}) {
		trimmed := strings.TrimLeft(strings.TrimSuffix(string(raw), "\r"), " \t")
		if len(trimmed) == 0 || (trimmed[0] != '`' && trimmed[0] != '~') {
			continue
		}
		run := 0
		for run < len(trimmed) && trimmed[run] == trimmed[0] {
			run++
		}
		if run >= 3 && strings.Contains(trimmed[run:], "cortex-record") {
			return true
		}
	}
	return false
}
