// SPDX-License-Identifier: AGPL-3.0-only

package conformance

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestVerifySavedFileRequiresReadableIntactVersion(t *testing.T) {
	// The system temp directory can grant access to additional accounts. Give
	// only this disposable child the inheritable user ACL required by recover.
	parent := filepath.Join(t.TempDir(), "private")
	name, err := windows.UTF16PtrFromString(parent)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	if err := windows.CreateDirectory(name, &attrs); err != nil {
		t.Fatal(err)
	}
	checkSavedFileEvidence(t, parent)
}
