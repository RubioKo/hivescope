// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package grantstore

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// AgreementClosed reports the irreversible decision for this enrolled store.
// An uncertain commit disables admission until the next successful reopen.
func (s *Store) AgreementClosed() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return false, os.ErrClosed
	}
	return s.agreementClosed, s.fault
}

// CloseAgreement records the caller's verified observation of the final
// boundary. The shared UTC high-water mark has second precision, so it
// cannot by itself distinguish the sides of a fractional-second boundary.
// Terminal schema 5 also prevents an older binary from reopening this store.
func (s *Store) CloseAgreement(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return os.ErrClosed
	}
	if s.fault != nil || s.agreementClosed {
		return s.fault
	}
	utc := now.Unix()
	if utc < s.lastUTC {
		return errors.New("clock behind persisted grant state")
	}
	verify := s.checkBacking
	if s.pending != nil {
		verify = s.checkPending
	}
	if err := verify(utc); err != nil {
		s.fault = err
		return err
	}
	s.fault = s.db.exec(fmt.Sprintf(`BEGIN IMMEDIATE;
		ALTER TABLE enrollment ADD COLUMN closed_utc INTEGER NOT NULL DEFAULT 0;
		UPDATE enrollment SET closed_utc=%d,last_utc=%d WHERE id=1;
		PRAGMA user_version=5;
		COMMIT`, utc, utc))
	if s.fault != nil {
		_ = s.db.exec("ROLLBACK")
		return s.fault
	}
	s.agreementClosed = true
	s.lastUTC = utc
	return nil
}
