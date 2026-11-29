// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"errors"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func checkPrivateRestoreDir(dir *os.File) error {
	sd, err := windows.GetSecurityInfo(windows.Handle(dir.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	runtime.KeepAlive(dir)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	return checkRestoreACL(sd, user.User.Sid)
}

func checkRestoreACL(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID) error {
	if sd == nil || !sd.IsValid() {
		return errors.New("could not verify the destination folder's security descriptor")
	}
	trusted := func(sid *windows.SID) bool {
		return sid.Equals(user) || sid.IsWellKnown(windows.WinLocalSystemSid) ||
			sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if owner == nil || !trusted(owner) {
		return errors.New("choose a destination folder owned by your account, SYSTEM or Administrators")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if dacl == nil {
		return errors.New("destination folder has a null access control list")
	}
	var inherited uint8
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			// Denials grant no access.
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			// In a standard allow ACE, the variable-length SID starts here.
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !sid.IsValid() || !(trusted(sid) || sid.IsWellKnown(windows.WinCreatorOwnerSid) ||
				sid.IsWellKnown(windows.WinCreatorOwnerRightsSid)) {
				return errors.New("choose a private destination folder accessible only to your account, SYSTEM and Administrators")
			}
		default:
			return errors.New("destination folder has an unsupported access control entry")
		}
		if ace.Header.AceFlags&windows.NO_PROPAGATE_INHERIT_ACE == 0 {
			inherited |= ace.Header.AceFlags
		}
	}
	// Without inheritable entries, new files or directories can fall back to
	// the process token's default DACL, which this check has not established.
	const needed = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
	if inherited&needed != needed {
		return errors.New("destination folder must pass private permissions to files and subfolders")
	}
	return nil
}
