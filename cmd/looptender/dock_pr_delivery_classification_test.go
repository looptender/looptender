package main

import (
	"fmt"
	"os"
	"reflect"
)

type dockPRWindowsMetadata struct {
	Path                                    string
	At                                      string
	Type, Mode                              uint32
	Size, Mtime                             int64
	Attributes, Volume, IndexHigh, IndexLow uint32
}
type dockPRWindowsPhase struct {
	Name, Started, Finished, Digest string
	Inventory                       []treeDigestRecord
	RegistryDigest                  string
	RegistryInventory               []treeDigestRecord
	Handles                         []dockPRWindowsMetadata
	Lstat                           []treeDigestRecord
}

// Legacy enumeration remains explicit evidence, not the corrected endpoint
// acceptance comparator. Only the observed directory-time pattern is admitted.
func dockPRClassifyLegacy(e0, e1, e2 dockPRWindowsPhase, h0, h1 []dockPRWindowsMetadata) (string, error) {
	bad := func() (string, error) { return "unqualified", fmt.Errorf("unexplained enumeration/handle discrepancy") }
	if len(h0) != 2 || len(h1) != 2 || e0.Digest == "" || e1.Digest == "" || e1.Digest != e2.Digest || !reflect.DeepEqual(e1.Inventory, e2.Inventory) {
		return bad()
	}
	if e0.RegistryDigest == "" || e0.RegistryDigest != e1.RegistryDigest || e1.RegistryDigest != e2.RegistryDigest || !reflect.DeepEqual(e0.RegistryInventory, e1.RegistryInventory) || !reflect.DeepEqual(e1.RegistryInventory, e2.RegistryInventory) {
		return bad()
	}
	handles := map[string]dockPRWindowsMetadata{}
	for n, a := range h0 {
		b := h1[n]
		a.At = ""
		b.At = ""
		if !reflect.DeepEqual(a, b) || a.Type != uint32(os.ModeDir) || a.Mode&uint32(os.ModeDir) == 0 || a.IndexHigh == 0 && a.IndexLow == 0 {
			return bad()
		}
		if a.Path != "state/targets" && a.Path != "state/targets/primary" {
			return bad()
		}
		if _, ok := handles[a.Path]; ok {
			return bad()
		}
		handles[a.Path] = a
	}
	if len(e0.Inventory) != len(e1.Inventory) {
		return bad()
	}
	changed := false
	seen := map[string]bool{}
	for n, a := range e0.Inventory {
		b := e1.Inventory[n]
		if a.Path != b.Path || a.Ordinal != b.Ordinal || seen[a.Path] {
			return bad()
		}
		seen[a.Path] = true
		if h, ok := handles[b.Path]; ok {
			if uint32(b.Type) != h.Type || uint32(b.Mode) != h.Mode || b.Size != h.Size || b.Mtime != h.Mtime {
				return bad()
			}
			if a.Mtime != b.Mtime {
				if a.Mtime >= b.Mtime {
					return bad()
				}
				changed = true
				a.Mtime = b.Mtime
			}
		}
		if !reflect.DeepEqual(a, b) {
			return bad()
		}
	}
	for path := range handles {
		if !seen[path] {
			return bad()
		}
	}
	if changed {
		if e0.Digest == e1.Digest {
			return bad()
		}
		return "directory-enumeration-divergence-observed", nil
	}
	if e0.Digest != e1.Digest {
		return bad()
	}
	return "stable-unreproduced", nil
}
