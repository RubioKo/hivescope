// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateRestoreACL(t *testing.T) {
	const account = "S-1-5-21-100-200-300-1001"
	const private = "(A;OICI;FA;;;" + account + ")(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
	user, err := windows.StringToSid(account)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, sddl string
		ok         bool
	}{
		{"user profile", "O:" + account + "D:" + private, true},
		{"creator inherits", "O:BAD:(A;;FA;;;BA)(A;OICIIO;FA;;;CO)", true},
		{"denial grants nothing", "O:SYD:(D;;FR;;;BG)" + private, true},
		{"wrong owner", "O:BUD:" + private, false},
		{"public directory", "O:BAD:" + private + "(A;;FR;;;WD)", false},
		{"public children only", "O:BAD:" + private + "(A;OICIIO;FR;;;BU)", false},
		{"file inheritance missing", "O:BAD:(A;CI;FA;;;BA)", false},
		{"directory inheritance missing", "O:BAD:(A;OI;FA;;;BA)", false},
		{"no private inheritance for grandchildren", "O:BAD:(A;OICINP;FA;;;BA)", false},
		{"missing DACL", "O:BA", false},
		{"null DACL", "O:BAD:NO_ACCESS_CONTROL", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkRestoreACL(sd, user); (err == nil) != tc.ok {
				t.Fatalf("expected accepted=%v, got %v", tc.ok, err)
			}
		})
	}
}
