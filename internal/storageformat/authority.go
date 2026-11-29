// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"crypto/rand"
	"errors"
	"io"
)

const authorityBackupSize = exportHeaderSize + 96 + 16

// ErrAuthorityAuthentication covers an incorrect passphrase or an invalid tag.
var ErrAuthorityAuthentication = errors.New("authority backup authentication failed")

// AuthorityBackup contains the administrative credential and its scope.
// Verify that scope and the derived authority key against the independent
// confirmed enrollment before restoring it to the local keyring.
type AuthorityBackup struct {
	FolderID, AgreementID      [16]byte
	ProviderKey, AuthoritySeed [32]byte
}

// SealAuthorityBackup writes only HSAB v1 ciphertext and its public header.
// Each invocation uses a fresh salt and nonce, including retries.
func SealAuthorityBackup(b *AuthorityBackup, passphrase []byte) ([]byte, error) {
	if b == nil || !ValidEd25519Key(b.ProviderKey[:]) {
		return nil, errors.New("authority backup requires a valid provider key")
	}
	if len(passphrase) == 0 {
		return nil, errors.New("authority backup requires a nonempty passphrase")
	}
	header := make([]byte, exportHeaderSize, authorityBackupSize)
	copy(header, "HSAB\x01")
	rand.Read(header[5:])
	gcm, err := passwordExportGCM(passphrase, header)
	if err != nil {
		return nil, err
	}
	var payload [96]byte
	defer clear(payload[:])
	copy(payload[0:16], b.FolderID[:])
	copy(payload[16:32], b.AgreementID[:])
	copy(payload[32:64], b.ProviderKey[:])
	copy(payload[64:96], b.AuthoritySeed[:])
	return gcm.Seal(header, header[21:], payload[:], header), nil
}

// WithAuthorityBackup lends the decrypted credential to use after full
// authentication. The caller must not retain the credential after use returns.
func WithAuthorityBackup(src io.Reader, passphrase []byte, use func(*AuthorityBackup) error) error {
	if src == nil || use == nil || len(passphrase) == 0 {
		return errors.New("authority restore requires a backup reader, a nonempty passphrase and a local continuation")
	}
	payload, err := openPasswordExport(src, passphrase, "HSAB", authorityBackupSize, ErrAuthorityAuthentication)
	if err != nil {
		return err
	}
	b := AuthorityBackup{
		FolderID:      [16]byte(payload[0:16]),
		AgreementID:   [16]byte(payload[16:32]),
		ProviderKey:   [32]byte(payload[32:64]),
		AuthoritySeed: [32]byte(payload[64:96]),
	}
	clear(payload)
	defer clear(b.AuthoritySeed[:])
	if !ValidEd25519Key(b.ProviderKey[:]) {
		return errors.New("invalid provider public key in authority backup")
	}
	return use(&b)
}
