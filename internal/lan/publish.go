// SPDX-License-Identifier: AGPL-3.0-only

package lan

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/netip"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"github.com/libp2p/go-libp2p/core/crypto"
)

// PublishSnapshot submits or resumes a saved manifest with the same uploader.
// Each sealed input starts at byte zero. An already staged item is never read.
// A successful return includes durable local storage of the verified receipt.
func PublishSnapshot(ctx context.Context, endpoint netip.AddrPort, agreement CatalogAgreement,
	uploader crypto.PrivKey, manifest [uploadManifestSize]byte, object, catalog io.Reader, receiptDir string) error {
	if [16]byte(manifest[84:100]) != agreement.FolderID || [16]byte(manifest[100:116]) != agreement.AgreementID {
		return ErrUploadDenied
	}
	if object == nil || catalog == nil || receiptDir == "" {
		return errors.New("publication requires both saved items and a private receipt directory")
	}
	terms := UploadTerms{Expiry: agreement.Expiry.Unix()}
	pin := agreement.ProviderKey
	state, err := UploadStatus(ctx, endpoint, pin, uploader, manifest, terms.Expiry)
	if err != nil {
		return err
	}
	if state.Code == 0 {
		state, err = terms.Reserve(ctx, endpoint, pin, uploader, manifest)
		if err != nil {
			return err
		}
	}
	for _, item := range []struct {
		kind   byte
		source io.Reader
	}{{UploadObject, object}, {UploadCatalog, catalog}} {
		if state.Code == 1 && state.Mask&item.kind == 0 {
			state, err = terms.Put(ctx, endpoint, pin, uploader, manifest, item.kind, item.source)
			if err != nil {
				return err
			}
		}
	}
	if state.Code == 1 && state.Mask == UploadObject|UploadCatalog {
		state, err = FinalizeUpload(ctx, endpoint, pin, uploader, manifest, terms.Expiry)
		if err != nil {
			return err
		}
	}
	switch state.Code {
	case 2:
		// Every operation authenticates a returned receipt against the
		// same pinned provider, manifest fingerprint and local expiry.
		return storageformat.SaveVerifiedReceipt(receiptDir, sha256.Sum256(manifest[:]), state.Receipt)
	case 3:
		return errors.New("snapshot reservation expired")
	case 4:
		return errors.New("snapshot reservation was cancelled")
	case 5:
		return grantstore.ErrPublicationUnavailable
	default:
		return errors.New("provider has not committed both snapshot items")
	}
}
