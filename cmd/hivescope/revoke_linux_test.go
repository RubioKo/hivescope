// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/RubioKo/hivescope/internal/lan"
)

type revokeFixture struct {
	t                 *testing.T
	dir               *os.File
	profile           providerProfile
	authority         ed25519.PrivateKey
	owner, provider   string
	unlocks           int
	authorityUnlocked bool
	deliveries        [][]byte
}

func newRevokeFixture(t *testing.T) *revokeFixture {
	t.Helper()
	p := testReturnedRecord(t, testOwnerTerms(t))
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{17}, ed25519.SeedSize))
	p.agreement.AuthorityKey = [32]byte(key.Public().(ed25519.PublicKey))
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	inputs := t.TempDir()
	return &revokeFixture{t: t, dir: dir, profile: p, authority: key,
		owner: filepath.Join(inputs, "owner.grant"), provider: filepath.Join(inputs, "provider.grant")}
}

// A zero reader selects the signed revocation. Other values select distinct
// synthetic recovery public keys for a correctly signed active grant.
func (f *revokeFixture) grant(generation uint64, reader byte) []byte {
	f.t.Helper()
	raw, err := f.profile.agreement.SignRevocation(generation, [32]byte(f.authority.Seed()))
	if err != nil {
		f.t.Fatal(err)
	}
	if reader != 0 {
		key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{reader}, ed25519.SeedSize))
		raw[100] = 1
		copy(raw[102:134], key.Public().(ed25519.PublicKey))
		copy(raw[134:], ed25519.Sign(f.authority, raw[:134]))
	}
	return raw
}

func (f *revokeFixture) write(path string, record []byte) {
	f.t.Helper()
	if err := os.WriteFile(path, record, 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *revokeFixture) revoke(submit func([]byte) ([32]byte, error)) error {
	f.t.Helper()
	return revokeWithEvidence(f.t.Context(), f.dir, f.profile, f.owner, f.provider,
		func(_ context.Context, p providerProfile, use func([]byte) error) error {
			if p != f.profile {
				f.t.Fatal("unexpected profile")
			}
			f.unlocks++
			f.authorityUnlocked = true
			defer func() { f.authorityUnlocked = false }()
			return use(f.authority.Seed())
		}, func(_ context.Context, pin [32]byte, record []byte) ([32]byte, error) {
			if pin != f.profile.agreement.ProviderKey || f.authorityUnlocked {
				f.t.Fatal("wrong provider pin or authority still unlocked during delivery")
			}
			saved, err := os.ReadFile(filepath.Join(f.dir.Name(), savedRevocation))
			if err != nil {
				f.t.Fatal("attempted delivery before saving the target revocation")
			}
			if !bytes.Equal(saved, record) {
				provider, err := os.ReadFile(f.provider)
				if err != nil || !bytes.Equal(provider, record) {
					f.t.Fatal("sent a different record from the saved target or the provider's previous revocation")
				}
			}
			_, revoked, err := f.profile.agreement.InspectGrant(record)
			if err != nil || !revoked {
				f.t.Fatal("sent a record that could restore read access")
			}
			f.deliveries = append(f.deliveries, bytes.Clone(record))
			return submit(record)
		})
}

func acknowledgeRecord(record []byte) ([32]byte, error) { return sha256.Sum256(record), nil }

func TestRevokeCompletesInterruptedProviderIntentBeforeConfirmingNewerTarget(t *testing.T) {
	for _, tc := range []struct {
		name     string
		oldAck   bool
		finalAck bool
		network  bool
	}{
		{"both acknowledgements", true, true, true},
		{"wrong old digest", false, true, true},
		{"old digest returned for new record", true, false, true},
		{"network loss after old acknowledgement", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRevokeFixture(t)
			r8, r11 := f.grant(8, 0), f.grant(11, 0)
			f.write(f.provider, r8)
			f.write(f.owner, f.grant(10, 2))
			// A reopened provider cannot accept any other record until
			// the exact interrupted revocation has completed.
			err := f.revoke(func(record []byte) ([32]byte, error) {
				saved, err := os.ReadFile(filepath.Join(f.dir.Name(), savedRevocation))
				if err != nil || !bytes.Equal(saved, r11) {
					t.Fatal("the newest target must remain durable throughout reconciliation")
				}
				switch len(f.deliveries) {
				case 1:
					if !bytes.Equal(record, r11) {
						t.Fatal("did not first try the final target")
					}
					return [32]byte{}, lan.ErrGrantConflict
				case 2:
					if !bytes.Equal(record, r8) {
						t.Fatal("attempted to complete a different pending revocation")
					}
					if !tc.oldAck {
						return sha256.Sum256(r11), nil
					}
				case 3:
					if !bytes.Equal(record, r11) || !tc.oldAck {
						t.Fatal("sent the target without confirming the pending revocation")
					}
					if !tc.network {
						return [32]byte{}, errors.New("connection closed")
					}
					if !tc.finalAck {
						return sha256.Sum256(r8), nil
					}
				default:
					t.Fatal("unexpected extra delivery")
				}
				return acknowledgeRecord(record)
			})
			if (err == nil) != (tc.oldAck && tc.finalAck && tc.network) {
				t.Fatalf("incorrect confirmation: %v", err)
			}
		})
	}
}

func TestRevokeLeavesNewerProviderStateWhenEvidenceIsStale(t *testing.T) {
	f := newRevokeFixture(t)
	r8, r11 := f.grant(8, 0), f.grant(11, 0)
	f.write(f.provider, r8)
	f.write(f.owner, f.grant(10, 2))
	live, err := lan.NewCatalogProvider(f.profile.agreement, lan.CommittedCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	r15 := f.grant(15, 0)
	if err := live.LoadGrant(r15); err != nil {
		t.Fatal(err)
	}
	err = f.revoke(func(record []byte) ([32]byte, error) {
		if err := live.LoadGrant(record); err != nil {
			return [32]byte{}, err
		}
		return acknowledgeRecord(record)
	})
	if !errors.Is(err, lan.ErrGrantConflict) || len(f.deliveries) != 2 ||
		!bytes.Equal(f.deliveries[0], r11) || !bytes.Equal(f.deliveries[1], r8) {
		t.Fatalf("stale evidence did not stop at the newer provider generation: %v", err)
	}
	if err := live.LoadGrant(f.grant(14, 1)); !errors.Is(err, lan.ErrGrantConflict) {
		t.Fatal("provider's highest generation moved backwards")
	}
}

func TestRevokeRetainsExactRecordAcrossUncertainDeliveryAndNewGrants(t *testing.T) {
	f := newRevokeFixture(t)
	f.write(f.owner, f.grant(7, 1))
	f.write(f.provider, f.grant(4, 2))
	r8 := f.grant(8, 0)
	lost := errors.New("reply interrupted")
	if err := f.revoke(func([]byte) ([32]byte, error) { return [32]byte{}, lost }); !errors.Is(err, lost) {
		t.Fatalf("lost reply: %v", err)
	}
	// A wrong receipt must still allow retry of the original signed bytes.
	if err := f.revoke(func([]byte) ([32]byte, error) { return [32]byte{}, nil }); err == nil {
		t.Fatal("accepted a receipt for a different record")
	}
	f.write(f.provider, r8)
	if err := f.revoke(acknowledgeRecord); err != nil {
		t.Fatal(err)
	}
	if len(f.deliveries) != 3 {
		t.Fatalf("got %d deliveries", len(f.deliveries))
	}
	for _, delivered := range f.deliveries {
		if !bytes.Equal(delivered, r8) {
			t.Fatal("retry changed the signed revocation")
		}
	}
	f.write(f.provider, f.grant(12, 3))
	if err := f.revoke(acknowledgeRecord); err != nil || !bytes.Equal(f.deliveries[3], f.grant(13, 0)) {
		t.Fatalf("failed to revoke the provider's later active grant: %v", err)
	}
	entries, err := os.ReadDir(f.dir.Name())
	if err != nil || len(entries) != 1 || entries[0].Name() != savedRevocation {
		t.Fatalf("unexpected retained revocation state: %v, %v", entries, err)
	}
}

func TestRevokeResumesStagingAndSupportsTheFinalGeneration(t *testing.T) {
	f := newRevokeFixture(t)
	f.write(f.owner, f.grant(9, 0))
	f.write(f.provider, f.grant(9, 0))
	f.write(filepath.Join(f.dir.Name(), savedRevocation), f.grant(10, 0))
	staged := f.grant(14, 0)
	f.write(filepath.Join(f.dir.Name(), stagedRevocation), staged)
	if err := f.revoke(acknowledgeRecord); err != nil || !bytes.Equal(f.deliveries[0], staged) {
		t.Fatalf("failed to finish the interrupted publication: %v", err)
	}
	f.write(f.provider, f.grant(math.MaxUint64-1, 1))
	if err := f.revoke(acknowledgeRecord); err != nil {
		t.Fatal(err)
	}
	final := f.grant(math.MaxUint64, 0)
	if !bytes.Equal(f.deliveries[1], final) {
		t.Fatal("did not use the final generation")
	}
	if err := f.revoke(acknowledgeRecord); err != nil || !bytes.Equal(f.deliveries[2], final) {
		t.Fatalf("could not resend final revocation: %v", err)
	}
}

func TestRevokeRejectsConflictsAndUntrustedEvidenceBeforeUnlocking(t *testing.T) {
	for name, arrange := range map[string]func(*revokeFixture){
		"conflicting lower generation": func(f *revokeFixture) {
			f.write(f.provider, f.grant(7, 2))
			f.write(filepath.Join(f.dir.Name(), savedRevocation), f.grant(10, 0))
		},
		"conflicts with saved revocation": func(f *revokeFixture) {
			f.write(filepath.Join(f.dir.Name(), savedRevocation), f.grant(7, 0))
		},
		"active staged record": func(f *revokeFixture) {
			f.write(filepath.Join(f.dir.Name(), stagedRevocation), f.grant(11, 1))
		},
		"corrupt signed bytes": func(f *revokeFixture) {
			record := f.grant(9, 0)
			record[len(record)-1] ^= 1
			f.write(f.provider, record)
		},
		"valid signature for other agreement": func(f *revokeFixture) {
			record := f.grant(9, 0)
			record[76] ^= 1
			copy(record[134:], ed25519.Sign(f.authority, record[:134]))
			f.write(f.owner, record)
		},
		"trailing bytes": func(f *revokeFixture) {
			f.write(f.owner, append(f.grant(9, 0), 0))
		},
		"reserved final active generation": func(f *revokeFixture) {
			f.write(f.provider, f.grant(math.MaxUint64, 1))
		},
		"missing provider evidence": func(f *revokeFixture) {
			f.provider += ".missing"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRevokeFixture(t)
			f.write(f.owner, f.grant(7, 1))
			f.write(f.provider, f.grant(7, 1))
			arrange(f)
			if err := f.revoke(acknowledgeRecord); err == nil || f.unlocks != 0 || len(f.deliveries) != 0 {
				t.Fatalf("unexpected unlock or network request: %v", err)
			}
		})
	}
}
