package testaccess

import (
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	addFile         = 0x2
	addSubdirectory = 0x4
	deleteChild     = 0x40
)

func acl(path string) (*windows.ACL, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	dacl, _, err := sd.DACL()
	return dacl, err
}

type grant struct {
	sid  string
	mask windows.ACCESS_MASK
}

func grants(path string) ([]grant, error) {
	dacl, err := acl(path)
	if err != nil {
		return nil, err
	}
	if dacl == nil {
		return nil, fmt.Errorf("%s has no access list, so everyone has full access", path)
	}
	var out []grant
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return nil, err
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return nil, fmt.Errorf("%s has an access rule of type %d", path, ace.Header.AceType)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		out = append(out, grant{sid.String(), ace.Mask})
	}
	return out, nil
}

func privateProblem(path string) string {
	folder, err := grants(filepath.Dir(path))
	if err != nil {
		return err.Error()
	}
	allowed := map[string]windows.ACCESS_MASK{}
	for _, g := range folder {
		allowed[g.sid] |= g.mask
	}
	own, err := grants(path)
	if err != nil {
		return err.Error()
	}
	for _, g := range own {
		if g.mask&^allowed[g.sid] != 0 {
			return fmt.Sprintf("it grants %s access %#x, and its folder grants %#x", g.sid, g.mask, allowed[g.sid])
		}
	}
	return ""
}

func ruleFor(who windows.WELL_KNOWN_SID_TYPE, mode windows.ACCESS_MODE, mask windows.ACCESS_MASK, inheritance uint32) (windows.EXPLICIT_ACCESS, error) {
	sid, err := windows.CreateWellKnownSid(who)
	if err != nil {
		return windows.EXPLICIT_ACCESS{}, err
	}
	return windows.EXPLICIT_ACCESS{
		AccessPermissions: mask,
		AccessMode:        mode,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}, nil
}

func setACL(path string, dacl *windows.ACL) error {
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

func addRules(path string, rules ...windows.EXPLICIT_ACCESS) (func() error, error) {
	before, err := acl(path)
	if err != nil {
		return nil, err
	}
	after, err := windows.ACLFromEntries(rules, before)
	if err != nil {
		return nil, err
	}
	return func() error { return setACL(path, before) }, setACL(path, after)
}

func withoutRestorePrivilege() (func() error, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString("SeRestorePrivilege")
	if err != nil {
		token.Close()
		return nil, err
	}
	off := windows.Tokenprivileges{PrivilegeCount: 1}
	if err := windows.LookupPrivilegeValue(nil, name, &off.Privileges[0].Luid); err != nil {
		token.Close()
		return nil, err
	}
	var before windows.Tokenprivileges
	var size uint32
	if err := windows.AdjustTokenPrivileges(token, false, &off, uint32(unsafe.Sizeof(before)), &before, &size); err != nil {
		token.Close()
		return nil, err
	}
	return func() error {
		defer token.Close()
		if before.PrivilegeCount == 0 {
			return nil
		}
		return windows.AdjustTokenPrivileges(token, false, &before, 0, nil, nil)
	}, nil
}

func denyWrites(dir string) (func() error, error) {
	folder, err := ruleFor(windows.WinWorldSid, windows.DENY_ACCESS, addFile|addSubdirectory|deleteChild, windows.NO_INHERITANCE)
	if err != nil {
		return nil, err
	}
	entries, err := ruleFor(windows.WinAuthenticatedUserSid, windows.DENY_ACCESS, windows.DELETE, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT|windows.INHERIT_ONLY|windows.INHERIT_NO_PROPAGATE)
	if err != nil {
		return nil, err
	}
	giveBack, err := withoutRestorePrivilege()
	if err != nil {
		return nil, err
	}
	undo, err := addRules(dir, folder, entries)
	if err != nil {
		return nil, errors.Join(err, giveBack())
	}
	return func() error { return errors.Join(undo(), giveBack()) }, nil
}
