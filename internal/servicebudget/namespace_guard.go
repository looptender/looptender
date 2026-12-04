package servicebudget

import (
	"strconv"
	"strings"
)

// Namespace correspondence guard for the sampling OS thread.
// The anchor handles stay open across all brackets, preventing their identity
// from being recycled while comparing later handles in a cooperative namespace.
type namespaceID struct{ Dev, Ino uint64 }
type namespacePair struct {
	current, children namespaceID
	close             func() error
}
type namespaceOps struct {
	pin     func() func()
	pair    func() (namespacePair, error)
	offsets func() (string, error)
	clock   func() (Sample, error)
}

func coherent(p namespacePair) bool {
	return p.current.Ino != 0 && p.children.Ino != 0 && p.current == p.children && p.close != nil
}
func namespaceSample(ops namespaceOps) (result Sample, err error) {
	unpin := ops.pin()
	defer unpin()
	anchor, e := ops.pair()
	if e != nil {
		return Sample{}, unknown
	}
	defer func() {
		if anchor.close != nil && anchor.close() != nil {
			result = Sample{}
			err = unknown
		}
	}()
	if !coherent(anchor) {
		return Sample{}, unknown
	}
	check := func() error {
		p, e := ops.pair()
		if e != nil {
			return unknown
		}
		good := coherent(p) && p.current == anchor.current
		if p.close == nil {
			return unknown
		}
		ce := p.close()
		if !good || ce != nil {
			return unknown
		}
		return nil
	}
	before, e := ops.offsets()
	if e != nil || zeroOffsets(before) != nil {
		return Sample{}, unknown
	}
	if check() != nil {
		return Sample{}, unknown
	}
	s, e := ops.clock()
	if e != nil || !s.Known {
		return Sample{}, unknown
	}
	if check() != nil {
		return Sample{}, unknown
	}
	after, e := ops.offsets()
	if e != nil || zeroOffsets(after) != nil {
		return Sample{}, unknown
	}
	if check() != nil {
		return Sample{}, unknown
	}
	return s, nil
}

// thread-self uses the procfs mount's PID namespace coordinates. The top-level
// TID lookup exposes tgid_base_stuff for that exact task, including offsets.
func offsetsPath(link string) (string, error) {
	if len(link) > 64 {
		return "", unknown
	}
	parts := strings.Split(link, "/")
	if len(parts) != 3 || parts[1] != "task" {
		return "", unknown
	}
	for _, v := range []string{parts[0], parts[2]} {
		n, e := strconv.ParseUint(v, 10, 32)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != v {
			return "", unknown
		}
	}
	return "/proc/" + parts[2] + "/timens_offsets", nil
}
