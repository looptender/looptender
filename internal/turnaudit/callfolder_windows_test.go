package turnaudit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func accessList(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func TestCallFolderIsPrivateInASharedTempFolder(t *testing.T) {
	const everyone = ";;;WD)"
	temp := t.TempDir()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA" + everyone)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(temp, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMP", temp)
	plain := filepath.Join(temp, "plain")
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	if list := accessList(t, plain); !strings.Contains(list, everyone) {
		t.Fatalf("an ordinary folder there is not shared: %s", list)
	}
	f, err := newCallFolder(SystemPrompt)
	if err != nil {
		t.Fatal(err)
	}
	defer f.remove()
	for _, path := range []string{f.root, f.work, f.instructions} {
		if list := accessList(t, path); filepath.Dir(f.root) != temp || strings.Contains(list, everyone) || strings.Count(list, "(") != 3 {
			t.Errorf("%s has the access list %s", path, list)
		}
	}
}
