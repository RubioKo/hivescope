// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
	"testing/iotest"
)

// Synthetic reference vectors generated independently with Python
// cryptography's Argon2id and AESGCM. The provider key is RFC 8032 test 2.
// Whitespace and the exact UTF-8 spelling are significant passphrase bytes.
const authorityTestPhrase = "  clave de prueba ñ  "

const authorityTestCiphertext = "1de9fe355cd41a2485a63306bec1a1d85e981d3c4061c8c33f2b3f553dab7859" +
	"30b58542cdf81a39fa1223314e061f8b7c8850722efe4a5697190748c6e0a7b5" +
	"8d954dbd3c7fec95554f05badc152ee26421dbe943a57d9a01ce6686bd1f8d51" +
	"7503c2d3fbd53201468e52cf1fffb392"

func authorityVector(t *testing.T, saltStart byte, sealed string) []byte {
	t.Helper()
	body, err := hex.DecodeString(sealed)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("HSAB\x01")
	for i := range byte(28) {
		raw = append(raw, saltStart+i)
	}
	return append(raw, body...)
}

func authorityTestBackup(t *testing.T) AuthorityBackup {
	t.Helper()
	key, err := hex.DecodeString("3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c")
	if err != nil {
		t.Fatal(err)
	}
	b := AuthorityBackup{
		FolderID: [16]byte(bytes.Repeat([]byte{0xa1}, 16)), AgreementID: [16]byte(bytes.Repeat([]byte{0xb2}, 16)),
		ProviderKey: [32]byte(key),
	}
	for i := range b.AuthoritySeed {
		b.AuthoritySeed[i] = byte(0x20 + i)
	}
	return b
}

func TestAuthorityBackupReferenceVector(t *testing.T) {
	raw := authorityVector(t, 0, authorityTestCiphertext)
	expected := authorityTestBackup(t)
	wantErr := errors.New("continuation result")
	var borrowed *AuthorityBackup
	err := WithAuthorityBackup(iotest.OneByteReader(bytes.NewReader(raw)), []byte(authorityTestPhrase), func(b *AuthorityBackup) error {
		if *b != expected {
			t.Fatal("reference HSAB payload does not match the documented fields")
		}
		borrowed = b
		return wantErr
	})
	if !errors.Is(err, wantErr) || borrowed == nil || borrowed.AuthoritySeed != [32]byte{} {
		t.Fatal("restore must propagate the continuation result and clear the borrowed authority seed")
	}
}

func TestSealAuthorityBackupUsesFreshSaltAndNonce(t *testing.T) {
	b := authorityTestBackup(t)
	var previous []byte
	for range 2 {
		raw, err := SealAuthorityBackup(&b, []byte(authorityTestPhrase))
		if err != nil || len(raw) != 145 || string(raw[:5]) != "HSAB\x01" {
			t.Fatalf("invalid authority export: %v", err)
		}
		if previous != nil && (bytes.Equal(raw[5:21], previous[5:21]) || bytes.Equal(raw[21:33], previous[21:33])) {
			t.Fatal("two exports reused a salt or nonce")
		}
		if err := WithAuthorityBackup(bytes.NewReader(raw), []byte(authorityTestPhrase), func(got *AuthorityBackup) error {
			if *got != b {
				t.Fatal("export and restore did not preserve the scope and authority key")
			}
			return nil
		}); err != nil {
			t.Fatalf("open fresh authority export: %v", err)
		}
		previous = raw
	}
	for _, phrase := range [][]byte{nil, {0xff}} {
		if raw, err := SealAuthorityBackup(&b, phrase); err == nil || raw != nil {
			t.Fatal("invalid passphrase produced an export")
		}
	}
}

func TestAuthorityBackupRejectsInvalidExportsBeforeUse(t *testing.T) {
	raw := authorityVector(t, 0, authorityTestCiphertext)
	wrongType, wrongVersion, damaged := bytes.Clone(raw), bytes.Clone(raw), bytes.Clone(raw)
	copy(wrongType, "HSRP")
	wrongVersion[4]++
	damaged[len(damaged)-1] ^= 1
	// Second reference vector, a valid tag over an invalid provider key
	// (32 zero bytes), with a distinct salt and nonce.
	invalidKey := authorityVector(t, 0x20, "1e2d0d2df5ec11113a23543670cead6ce492b91065128a6905af598d5e94d3b6"+
		"f7a508fc0bc866f6f54004f1f04a6619bcd72c9e35e5aa302ee9abd458ad19fb"+
		"7e0057de9fc0da11cea0b310108de830bd1fc17783db56704e84bad19f303e6aa"+
		"e53645e162f591114bf78973f49c42c")
	for _, tc := range []struct {
		name, phrase string
		raw          []byte
		authFailure  bool
	}{
		{"changed passphrase", "clave de prueba ñ", raw, true},
		{"damaged tag", authorityTestPhrase, damaged, true},
		{"wrong type", authorityTestPhrase, wrongType, false},
		{"wrong version", authorityTestPhrase, wrongVersion, false},
		{"truncated", authorityTestPhrase, raw[:len(raw)-1], false},
		{"trailing byte", authorityTestPhrase, append(bytes.Clone(raw), 0), false},
		{"invalid provider", authorityTestPhrase, invalidKey, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := WithAuthorityBackup(bytes.NewReader(tc.raw), []byte(tc.phrase), func(*AuthorityBackup) error {
				t.Fatal("rejected backup released an authority seed")
				return nil
			})
			if err == nil || errors.Is(err, ErrAuthorityAuthentication) != tc.authFailure {
				t.Fatalf("unexpected rejection reason: %v", err)
			}
		})
	}
	if err := WithRecoveryPackage(bytes.NewReader(raw), []byte(authorityTestPhrase), func(*RecoveryPackage) error {
		t.Fatal("authority backup reached file recovery")
		return nil
	}); err == nil {
		t.Fatal("file recovery accepted an authority backup")
	}
}
