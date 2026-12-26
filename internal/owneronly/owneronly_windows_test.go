package owneronly

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func setAccess(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

func access(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func TestAFolderInASharedPlaceIsForItsOwner(t *testing.T) {
	shared := t.TempDir()
	setAccess(t, shared, "D:P(A;OICI;FA;;;WD)")
	t.Setenv("TMP", shared)
	dir, err := Folder("example-")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "example.txt")
	if err := os.WriteFile(file, []byte("example"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, file} {
		if list := access(t, path); filepath.Dir(dir) != shared || strings.Contains(list, ";;;WD)") || strings.Count(list, "(") != 3 {
			t.Errorf("%s has the access list %s", path, list)
		}
	}
	Remove(dir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}

func TestAProgramOthersCanChangeIsSeen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.cmd")
	if err := os.WriteFile(path, []byte("@exit /b 0\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const own = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
	for name, tc := range map[string]struct {
		access string
		want   bool
	}{
		"only administrators":        {own, true},
		"everyone may read and run":  {own + "(A;;0x1200a9;;;WD)", true},
		"everyone may write":         {own + "(A;;0x2;;;WD)", false},
		"signed-in users may change": {own + "(A;;0x1301bf;;;AU)", false},
		"users may delete":           {own + "(A;;SD;;;BU)", false},
		"users may set permissions":  {own + "(A;;WD;;;BU)", false},
		"no access list":             {"D:NO_ACCESS_CONTROL", false},
	} {
		setAccess(t, path, tc.access)
		if got := OthersCannotChange(path); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if OthersCannotChange(path + ".missing") {
		t.Error("a missing program was accepted")
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, installed := range []string{system, filepath.Join(system, "cmd.exe"), os.Getenv("ProgramFiles")} {
		if !OthersCannotChange(installed) {
			t.Errorf("%s was refused: %s", installed, access(t, installed))
		}
	}
}
