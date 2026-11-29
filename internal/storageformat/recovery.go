// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"

	"filippo.io/edwards25519"
)

const recoveryPackageSize = 255

// ErrRecoveryAuthentication covers a wrong passphrase and an unauthenticated
// package body. Neither case yields recovery credentials.
var ErrRecoveryAuthentication = errors.New("recovery package authentication failed")

// RecoveryPackage holds an unlocked HSRP v1 export on the owner's device.
// The endpoint is a hint. A provider connection must authenticate ProviderKey
// before the device requests a read challenge.
type RecoveryPackage struct {
	Catalog      CatalogContext
	Generation   uint64
	ProviderKey  [ed25519.PublicKeySize]byte
	Endpoint     netip.AddrPort
	RecoverySeed [ed25519.SeedSize]byte
}

// SealRecoveryPackage creates a passphrase-protected HSRP v1 export with a
// fresh salt and nonce. The bound snapshot and reader must belong to the same
// confirmed agreement. Only the owner may access the supplied secrets.
func SealRecoveryPackage(pkg *RecoveryPackage, passphrase []byte) ([]byte, error) {
	if pkg == nil || pkg.Generation == 0 || !pkg.Endpoint.Addr().Is4() || pkg.Endpoint.Port() == 0 ||
		!ValidEd25519Key(pkg.ProviderKey[:]) || !ValidEd25519Key(pkg.Catalog.CatalogVerifyKey[:]) {
		return nil, errors.New("invalid recovery scope, provider endpoint or public key")
	}
	reader := ed25519.NewKeyFromSeed(pkg.RecoverySeed[:])
	readerKey := [ed25519.PublicKeySize]byte(reader[ed25519.SeedSize:])
	clear(reader)
	if readerKey == pkg.ProviderKey || readerKey == pkg.Catalog.CatalogVerifyKey {
		return nil, errors.New("recovery signing key must be independent of the provider and catalog signing keys")
	}
	var payload [206]byte
	defer clear(payload[:])
	catalog := &pkg.Catalog
	copy(payload[0:16], catalog.FolderID[:])
	copy(payload[16:32], catalog.AgreementID[:])
	binary.BigEndian.PutUint64(payload[32:40], pkg.Generation)
	copy(payload[40:72], pkg.ProviderKey[:])
	ip := pkg.Endpoint.Addr().As4()
	copy(payload[72:76], ip[:])
	binary.BigEndian.PutUint16(payload[76:78], pkg.Endpoint.Port())
	copy(payload[78:110], pkg.RecoverySeed[:])
	copy(payload[110:142], catalog.FolderReadKey[:])
	copy(payload[142:174], catalog.CatalogVerifyKey[:])
	copy(payload[174:206], catalog.CatalogLocator[:])
	return sealPasswordExport("HSRP", payload[:], passphrase)
}

// WithRecoveryPackage reads exactly one local export and calls use only after
// authenticating and validating it. Put all provider and destination I/O in
// that owner-side continuation. It must not log the package, send its secrets
// to a provider or retain the package after returning.
func WithRecoveryPackage(src io.Reader, passphrase []byte, use func(*RecoveryPackage) error) error {
	if src == nil || use == nil {
		return errors.New("recovery requires a package reader and a local continuation")
	}
	payload, err := openPasswordExport(src, passphrase, "HSRP", recoveryPackageSize, ErrRecoveryAuthentication)
	if err != nil {
		return err
	}
	pkg, err := parseRecoveryPayload(payload)
	clear(payload)
	if err != nil {
		return err
	}
	defer func() { *pkg = RecoveryPackage{} }()
	return use(pkg)
}

// The fixed envelope and full GCM tag guarantee a 206-byte payload here.
func parseRecoveryPayload(payload []byte) (*RecoveryPackage, error) {
	generation := binary.BigEndian.Uint64(payload[32:40])
	port := binary.BigEndian.Uint16(payload[76:78])
	if generation == 0 || port == 0 {
		return nil, errors.New("invalid recovery generation or endpoint port")
	}
	if !ValidEd25519Key(payload[40:72]) || !ValidEd25519Key(payload[142:174]) {
		return nil, errors.New("invalid Ed25519 public key in recovery package")
	}
	return &RecoveryPackage{
		Catalog: CatalogContext{
			FolderID:         [16]byte(payload[0:16]),
			AgreementID:      [16]byte(payload[16:32]),
			CatalogLocator:   [32]byte(payload[174:206]),
			FolderReadKey:    [32]byte(payload[110:142]),
			CatalogVerifyKey: [ed25519.PublicKeySize]byte(payload[142:174]),
		},
		Generation:   generation,
		ProviderKey:  [ed25519.PublicKeySize]byte(payload[40:72]),
		Endpoint:     netip.AddrPortFrom(netip.AddrFrom4([4]byte(payload[72:76])), port),
		RecoverySeed: [ed25519.SeedSize]byte(payload[78:110]),
	}, nil
}

// ValidEd25519Key checks the canonical, non-small-order public keys used by v1.
func ValidEd25519Key(raw []byte) bool {
	point, err := new(edwards25519.Point).SetBytes(raw)
	// SetBytes accepts some noncanonical encodings. A pinned identity has
	// one encoding and cannot be a point of order dividing eight.
	if err != nil || !bytes.Equal(point.Bytes(), raw) {
		return false
	}
	return point.MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 0
}
