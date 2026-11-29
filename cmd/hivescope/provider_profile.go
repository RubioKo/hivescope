// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/RubioKo/hivescope/internal/lan"
)

type providerProfile struct {
	storeID, uploader [32]byte
	agreement         lan.CatalogAgreement
}

var errProfile = errors.New("cannot read provider.json; check the enrollment, ownership and permissions of the private profile")

// Seven public fields travel from owner to provider. The provider adds its
// own two fields in the reply. The owner also binds this canonical seven-field
// encoding (sorted JSON keys and a final newline) to its private keyring entry.
func encodeEnrollment(p providerProfile, local bool) ([]byte, error) {
	a := p.agreement
	fields := map[string]any{
		"version":       1,
		"authority_key": hex.EncodeToString(a.AuthorityKey[:]),
		"uploader_key":  hex.EncodeToString(p.uploader[:]),
		"folder_id":     hex.EncodeToString(a.FolderID[:]),
		"agreement_id":  hex.EncodeToString(a.AgreementID[:]),
		"start":         a.Start.UTC().Format(time.RFC3339Nano),
		"expiry":        a.Expiry.UTC().Format(time.RFC3339Nano),
	}
	if local {
		fields["store_id"] = hex.EncodeToString(p.storeID[:])
		fields["provider_key"] = hex.EncodeToString(a.ProviderKey[:])
	}
	var out bytes.Buffer
	err := json.NewEncoder(&out).Encode(fields)
	return out.Bytes(), err
}

// The store binds instants at nanosecond precision. time.Parse alone also
// accepts a comma, single-digit hours and silently truncates extra digits.
func parseEnrollmentTime(stamp string) (time.Time, error) {
	const whole = len("2006-01-02T15:04:05")
	if !strings.HasSuffix(stamp, "Z") || len(stamp) < whole+1 || len(stamp) > whole+11 ||
		stamp[13] != ':' || (len(stamp) != whole+1 && (stamp[whole] != '.' || len(stamp) == whole+2)) {
		return time.Time{}, errProfile
	}
	return time.Parse(time.RFC3339Nano, stamp)
}

// This record is public enrollment data. Unknown, duplicate and missing fields
// are errors so a misspelled binding or a second interpretation cannot win.
// The owner's offline enrollment omits the provider key and store ID. Only
// the provider generates those fields and adds them to its local record.
func decodeEnrollment(data []byte, local bool) (providerProfile, error) {
	var p providerProfile
	fields := map[string][]byte{
		"authority_key": p.agreement.AuthorityKey[:], "uploader_key": p.uploader[:],
		"folder_id": p.agreement.FolderID[:], "agreement_id": p.agreement.AgreementID[:],
	}
	if local {
		fields["store_id"] = p.storeID[:]
		fields["provider_key"] = p.agreement.ProviderKey[:]
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return p, errProfile
	}
	seen := make(map[string]bool)
	for dec.More() {
		t, err := dec.Token()
		name, ok := t.(string)
		if err != nil || !ok || seen[name] {
			return p, errProfile
		}
		seen[name] = true
		switch name {
		case "version":
			var version int
			if dec.Decode(&version) != nil || version != 1 {
				return p, errProfile
			}
		case "start", "expiry":
			var stamp string
			if dec.Decode(&stamp) != nil {
				return p, errProfile
			}
			at, err := parseEnrollmentTime(stamp)
			if err != nil {
				return p, errProfile
			}
			if name == "start" {
				p.agreement.Start = at
			} else {
				p.agreement.Expiry = at
			}
		default:
			dst, ok := fields[name]
			var value string
			if !ok || dec.Decode(&value) != nil || len(value) != 2*len(dst) || value != strings.ToLower(value) {
				return p, errProfile
			}
			if _, err := hex.Decode(dst, []byte(value)); err != nil {
				return p, errProfile
			}
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') || len(seen) != len(fields)+3 {
		return p, errProfile
	}
	if _, err := dec.Token(); err != io.EOF || !p.agreement.Expiry.After(p.agreement.Start) {
		return p, errProfile
	}
	return p, nil
}
