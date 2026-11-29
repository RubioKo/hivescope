// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package lan

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
)

func TestProviderGrantExportUsesExclusiveEnrolledStore(t *testing.T) {
	host, _ := grantTestKey(t)
	authority, signer := grantTestKey(t)
	uploader, _ := grantTestKey(t)
	reader, _ := grantTestKey(t)
	now := time.Now()
	a := CatalogAgreement{ProviderKey: host, AuthorityKey: authority, FolderID: [16]byte{1},
		AgreementID: [16]byte{2}, Start: now.Add(-time.Hour), Expiry: now.Add(time.Hour)}
	dir, id := filepath.Join(t.TempDir(), "store"), [32]byte{1}
	p, err := CreateUploadProvider(dir, id, a, uploader, grantstore.UploadLimits{})
	if err != nil {
		t.Fatal(err)
	}
	unexpected := func([]byte, bool) error {
		t.Fatal("export published evidence for an unavailable store or grant")
		return nil
	}
	if err := WithProviderGrant(dir, id, a, uploader, unexpected); err == nil {
		t.Fatal("export acquired the active provider's store")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := WithProviderGrant(dir, id, a, uploader, unexpected); err == nil {
		t.Fatal("fresh store exported a grant before issuance")
	}
	for _, record := range [][]byte{grantTestRecord(a, reader, 1, signer), grantTestRecord(a, [32]byte{}, 2, signer)} {
		p, err := OpenRecoveryProvider(dir, id, a, uploader)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(p.LoadGrant(record), p.Close()); err != nil {
			t.Fatal(err)
		}
		if err := WithProviderGrant(dir, id, a, reader, unexpected); err == nil {
			t.Fatal("export accepted a different enrolled uploader")
		}
		sentinel := errors.New("publication failed")
		err = WithProviderGrant(dir, id, a, uploader, func(got []byte, pending bool) error {
			if pending || !bytes.Equal(got, record) {
				t.Fatal("export changed the settled record or marked it pending")
			}
			if err := WithProviderGrant(dir, id, a, uploader, unexpected); err == nil {
				t.Fatal("another exporter acquired the store during publication")
			}
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("lost publication error: %v", err)
		}
	}
}
