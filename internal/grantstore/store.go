// SPDX-License-Identifier: AGPL-3.0-only

// Package grantstore persists the provider's highest signed grant for one
// locally provisioned agreement. Its caller verifies signatures and scope.
package grantstore

import (
	"errors"
	"time"
)

var ErrUnsupported = errors.New("durable grant storage requires Linux with SQLite and cgo")

// ErrPendingRevocation prevents normal grant use until the owner retries
// the exact signed revocation returned by PendingRevocation.
var ErrPendingRevocation = errors.New("interrupted revocation requires an exact retry")

// Create exclusively provisions a new private directory under an existing
// trusted parent. binding identifies the enrolled store and agreement.
func Create(dir string, binding [32]byte) (*Store, error) {
	return open(dir, binding, true, time.Now())
}

// Open reopens an existing provisioned store. Missing or inconsistent state
// requires reconciliation. It must never be initialized as a new enrollment.
func Open(dir string, binding [32]byte) (*Store, error) { return OpenAt(dir, binding, time.Now()) }

// OpenAt validates startup with the provider's UTC sample. An open agreement
// requires reconciliation if that sample predates its durable high-water mark.
func OpenAt(dir string, binding [32]byte, now time.Time) (*Store, error) {
	return open(dir, binding, false, now)
}
