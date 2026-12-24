package cut

import (
	"os/exec"
	"strings"
	"testing"
)

func TestOnlyAMacVirtualMachineCounts(t *testing.T) {
	for _, tc := range []struct {
		present uint32
		model   string
		want    bool
	}{
		{0, "Mac17,8", false},
		{1, "Mac17,8", false},
		{0, "VirtualMac2,1", false},
		{1, "VirtualMac2,1", true},
	} {
		if got := isVirtual(tc.present, tc.model); got != tc.want {
			t.Errorf("%d %s: %t", tc.present, tc.model, got)
		}
	}
}

func TestMachineHasAnIdentifier(t *testing.T) {
	if id, err := Host().MachineID(); err != nil || len(id) != 36 {
		t.Fatalf("identifier of %d bytes: %v", len(id), err)
	}
}

func TestRestoreJobIsAValidPropertyList(t *testing.T) {
	cmd := exec.Command("/usr/bin/plutil", "-lint", "-")
	cmd.Stdin = strings.NewReader(watchJob("looptender.networkcut.1", "/private/var/run/looptender-networkcut/networkcut"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
