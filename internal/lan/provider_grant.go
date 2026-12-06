// SPDX-License-Identifier: AGPL-3.0-only

package lan

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"sync"
	"time"

	"github.com/RubioKo/hivescope/internal/storageformat"
)

// CatalogAgreement is the provider's independently provisioned enrollment.
type CatalogAgreement struct {
	ProviderKey, AuthorityKey [32]byte
	FolderID, AgreementID     [16]byte
	Start, Expiry             time.Time
}

func (a CatalogAgreement) graceEnd() time.Time { return a.Expiry.Add(7 * 24 * time.Hour) }

func (a CatalogAgreement) readable(now time.Time) bool {
	return !now.Before(a.Start) && now.Before(a.graceEnd())
}

// CommittedItem refers to sealed bytes in the provider's local committed index.
// Digest is the expected SHA-256 from that index, independent of Sealed.
type CommittedItem struct {
	Locator, Digest [32]byte
	Sealed          []byte
}

type CommittedCatalog = CommittedItem
type CommittedObject = CommittedItem

// An invalid committed item keeps its membership but cannot be served.
func (item CommittedItem) owned(minSize, maxSize int) CommittedItem {
	if len(item.Sealed) < minSize || len(item.Sealed) > maxSize {
		item.Sealed = nil
		return item
	}
	item.Sealed = bytes.Clone(item.Sealed)
	if sha256.Sum256(item.Sealed) != item.Digest {
		item.Sealed = nil
	}
	return item
}

// The system provides both readings in one time.Now call. Keep them paired
// so an adjustment to wall time can be compared with monotonic elapsed time.
type clockSample struct {
	wall      time.Time
	monotonic time.Time
}

// ReadProvider serves sealed items for one enrolled agreement. Persistent
// providers serialize durable updates and read admission under the same lock.
type ReadProvider struct {
	agreement   CatalogAgreement
	opened      clockSample        // baseline at durable store open
	policyClock func() clockSample // nil uses the system clock for agreement and storage policy
	catalog     CommittedCatalog
	object      *CommittedObject // absent on catalog-only providers
	upload      *uploadAdmission // when present, the store indexes the published pairs

	mu                sync.RWMutex     // a grant change excludes writes of individual frames
	store             grantPersistence // nil on an in-memory provider
	offline           bool             // closed or awaiting reconciliation after a storage error
	pendingRevocation bool             // record is the only update that may complete the interrupted write
	record            [grantRecordSize]byte
	generation        uint64
	recovery          [32]byte // zero for missing or revoked grant
}

type CatalogProvider = ReadProvider

func (p *ReadProvider) policyTime() clockSample {
	if p.policyClock != nil {
		return p.policyClock()
	}
	now := time.Now()
	return clockSample{wall: now, monotonic: now}
}

// An already recorded closure is independent of the clock. A new terminal
// decision needs a trusted sample and a durable commit before returning DENIED.
func (p *ReadProvider) agreementAccess(now clockSample) byte {
	if p.store != nil {
		closed, err := p.store.AgreementClosed()
		if err != nil {
			return 7
		}
		if closed {
			return 2
		}
		elapsed := now.monotonic.Sub(p.opened.monotonic)
		drift := (now.wall.Unix() - p.opened.wall.Unix()) - int64(elapsed/time.Second)
		if drift < -2 || drift > 2 {
			return 7
		}
	}
	if p.agreement.readable(now.wall) {
		return 0
	}
	if p.store != nil && !now.wall.Before(p.agreement.graceEnd()) {
		if err := p.store.CloseAgreement(now.wall); err != nil {
			return 7
		}
	}
	return 2
}

// NewCatalogProvider provisions only a catalog. An object request still
// receives a fresh challenge and cannot disclose object membership.
func NewCatalogProvider(agreement CatalogAgreement, catalog CommittedCatalog) (*CatalogProvider, error) {
	if err := agreement.validate(); err != nil {
		return nil, err
	}
	return &ReadProvider{agreement: agreement, catalog: catalog.owned(catalogMinSize, catalogMaxSize)}, nil
}

func (a CatalogAgreement) validate() error {
	if !storageformat.ValidEd25519Key(a.ProviderKey[:]) || !storageformat.ValidEd25519Key(a.AuthorityKey[:]) {
		return errors.New("invalid provider or folder authority public key")
	}
	if a.Start.IsZero() || !a.Expiry.After(a.Start) {
		return errors.New("invalid enrolled agreement term")
	}
	return nil
}

// NewReadProvider provisions an immutable committed catalog and object. Their
// opaque locators and digests come from the provider's own index.
func NewReadProvider(agreement CatalogAgreement, catalog CommittedCatalog, object CommittedObject) (*ReadProvider, error) {
	if catalog.Locator == object.Locator {
		return nil, errors.New("committed catalog and object must have distinct locators")
	}
	p, err := NewCatalogProvider(agreement, catalog)
	if err != nil {
		return nil, err
	}
	// At most 64 MiB of plaintext, plus one 16-byte tag per 4 MiB block.
	owned := object.owned(16, (64<<20)+16*16)
	p.object = &owned
	return p, nil
}

// LoadGrant verifies a locally supplied signed record. On a persistent
// provider it uses the same commit path as a network update.
func (p *ReadProvider) LoadGrant(record []byte) error {
	return p.applyGrant(record, false)
}

func (p *ReadProvider) applyGrant(raw []byte, requireDurable bool) error {
	grant, err := p.agreement.verifyGrant(raw)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline || (requireDurable && p.store == nil) {
		return ErrGrantUnavailable
	}
	switch p.agreementAccess(p.policyTime()) {
	case 2:
		return ErrGrantDenied
	case 7:
		return ErrGrantUnavailable
	}
	if p.pendingRevocation {
		if grant.record != p.record {
			return ErrGrantConflict
		}
		if err := p.store.CompleteRevocation(grant.record[:]); err != nil {
			p.offline = true
			return errors.Join(ErrGrantUnavailable, err)
		}
		p.pendingRevocation = false
		return nil
	}
	if grant.generation < p.generation || (grant.generation == p.generation && grant.record != p.record) {
		return ErrGrantConflict
	}
	if grant.generation == p.generation {
		if p.store != nil {
			current, err := p.store.Record()
			if err != nil || !bytes.Equal(current, grant.record[:]) {
				p.offline = true
				return errors.Join(ErrGrantUnavailable, err)
			}
		}
		return nil
	}
	if p.store != nil {
		var previous []byte
		if p.generation != 0 {
			previous = p.record[:]
		}
		if err := p.store.Replace(previous, grant.record[:]); err != nil {
			// The durable outcome can be uncertain. No cached grant may
			// authorize another frame until a new provider reconciles it.
			p.offline = true
			return errors.Join(ErrGrantUnavailable, err)
		}
	}
	p.record, p.generation, p.recovery = grant.record, grant.generation, grant.key
	return nil
}
