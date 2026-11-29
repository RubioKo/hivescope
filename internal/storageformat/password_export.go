// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const exportHeaderSize = 33

// HSRP and HSAB v1 have the same fixed KDF, 16-byte salt and 12-byte nonce.
// Each authenticates its complete header, including the export type.
func passwordExportGCM(passphrase, header []byte) (cipher.AEAD, error) {
	if !utf8.Valid(passphrase) {
		return nil, errors.New("passphrase must be valid UTF-8")
	}
	key := argon2.IDKey(passphrase, header[5:21], 3, 64*1024, 4, 32)
	defer clear(key)
	return newGCM([32]byte(key))
}

func openPasswordExport(src io.Reader, passphrase []byte, magic string, size int, authErr error) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(src, int64(size+1)))
	if err != nil {
		return nil, fmt.Errorf("read %s export: %w", magic, err)
	}
	if len(raw) != size {
		return nil, fmt.Errorf("invalid %s export length", magic)
	}
	if string(raw[:4]) != magic || raw[4] != 1 {
		return nil, fmt.Errorf("unsupported %s export format", magic)
	}
	header := raw[:exportHeaderSize]
	gcm, err := passwordExportGCM(passphrase, header)
	if err != nil {
		return nil, err
	}
	payload, err := gcm.Open(nil, header[21:], raw[exportHeaderSize:], header)
	if err != nil {
		return nil, authErr
	}
	return payload, nil
}
