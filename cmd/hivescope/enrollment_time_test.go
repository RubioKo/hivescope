// SPDX-License-Identifier: AGPL-3.0-only

package main

import "testing"

func TestEnrollmentTimePreservesNanosecondPrecision(t *testing.T) {
	for _, bad := range []string{
		"2027-01-01T00:00:00.0000000001Z", "2027-01-01T0:00:00.1Z",
		"2027-01-01T00:00:00,123Z", "2027-01-01T00:00:00.Z",
		"2027-01-01T00:00:00+00:00", "2027-02-29T00:00:00Z", "Z",
	} {
		if _, err := parseEnrollmentTime(bad); err == nil {
			t.Errorf("accepted an imprecise or invalid time %q", bad)
		}
	}
	if at, err := parseEnrollmentTime("2027-01-01T00:00:00.123456789Z"); err != nil || at.Nanosecond() != 123456789 {
		t.Fatalf("lost fractional seconds: %v, %v", at, err)
	}
}
