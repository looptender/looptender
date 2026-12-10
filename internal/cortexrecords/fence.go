package cortexrecords

import (
	"bytes"
	"strings"
)

func HasRecordFence(content []byte) bool {
	var other byte
	otherLen := 0
	for _, raw := range bytes.Split(content, []byte{'\n'}) {
		trimmed := strings.TrimLeft(strings.TrimSuffix(string(raw), "\r"), " \t")
		run := 0
		if len(trimmed) > 0 && (trimmed[0] == '`' || trimmed[0] == '~') {
			for run < len(trimmed) && trimmed[run] == trimmed[0] {
				run++
			}
		}
		if other != 0 {
			if run >= otherLen && trimmed[0] == other && strings.TrimSpace(trimmed[run:]) == "" {
				other = 0
			}
			continue
		}
		if run < 3 {
			continue
		}
		if strings.Contains(trimmed[run:], "cortex-record") {
			return true
		}
		other = trimmed[0]
		otherLen = run
	}
	return false
}
