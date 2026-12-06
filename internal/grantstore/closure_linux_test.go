// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package grantstore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgreementClosureSurvivesRollbackWithinSameUTCSecond(t *testing.T) {
	tr := reservePutTrial(t)
	writer := tr.begin(t, 2)
	pending, stored, err := tr.store.UploadAccounting()
	if err != nil || pending == 0 || stored != 0 {
		t.Fatal("initial accounting", pending, stored, err)
	}
	// Both sides of this fractional boundary share the same stored Unix
	// second. Its high-water mark alone cannot establish closure.
	closure := time.Unix(time.Now().Unix()+10, 500_000_000)
	grace := closure.Add(-time.Nanosecond)
	if _, err := tr.store.UploadStatus(tr.id, tr.fp, grace.Unix()); err != nil {
		t.Fatal(err)
	}
	if closed, err := tr.store.AgreementClosed(); closed || err != nil {
		t.Fatal("early closure", closed, err)
	}
	if err := tr.store.CloseAgreement(closure); err != nil {
		t.Fatal(err)
	}
	if n, err := writer.Write(tr.object); n != 0 || !errors.Is(err, ErrUploadDenied) {
		t.Fatal("old writer after closure", n, err)
	}
	if err := tr.store.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenAt(tr.dir, tr.binding, grace)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CheckUploads([96]byte(tr.m[20:116])); err != nil {
		t.Fatal(err)
	}
	if closed, err := s.AgreementClosed(); !closed || err != nil {
		t.Fatal("reopened agreement", closed, err)
	}
	if err := s.CloseAgreement(grace); err != nil {
		t.Fatal("repeated close", err)
	}
	if _, err := s.UploadStatus(tr.id, tr.fp, grace.Unix()); !errors.Is(err, ErrUploadDenied) {
		t.Fatal("resumed reservation after closure", err)
	}
	if held, used, err := s.UploadAccounting(); err != nil || held != pending || used != stored {
		t.Fatal("closure changed accounting", held, used, err)
	}
}

func TestTerminalReopenRetainsInterruptedCleanup(t *testing.T) {
	tr := newFinalizeTrial(t)
	tr.stage(t, 2, tr.object)
	// The process can stop between recording expiry and unlinking a staged
	// file. Its cleanup flag keeps the physical charge outstanding.
	if err := tr.store.db.exec("UPDATE upload_v1 SET expired=1,cleanup=1 WHERE slot=1"); err != nil {
		t.Fatal(err)
	}
	held, _, err := tr.store.UploadAccounting()
	if err != nil || held == 0 {
		t.Fatal("initial staged charge", held, err)
	}
	if err := tr.store.CloseAgreement(time.Now().Add(24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	tr.reopen(t)
	if err := tr.store.db.expect("SELECT cleanup FROM upload_v1 WHERE slot=1", "1"); err != nil {
		t.Fatal("restart cleared pending cleanup", err)
	}
	if reserved, used, err := tr.store.UploadAccounting(); err != nil || reserved != held || used != 0 {
		t.Fatal("restart changed staged charge", reserved, used, err)
	}
	if data, err := os.ReadFile(filepath.Join(tr.dir, uploadSlotName(1, 2))); err != nil || !bytes.Equal(data, tr.object) {
		t.Fatal("restart changed staged file", err)
	}
}

func TestFailedClosureCannotAuthorizeUntilReconciled(t *testing.T) {
	dir, binding, s := newStore(t)
	now := time.Now()
	if err := s.db.exec("CREATE TRIGGER reject_clock BEFORE UPDATE OF last_utc ON enrollment BEGIN SELECT RAISE(ABORT,'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseAgreement(now); err == nil {
		t.Fatal("closure succeeded despite storage failure")
	}
	if _, err := s.AgreementClosed(); err == nil {
		t.Fatal("uncertain decision available for admission")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenAt(dir, binding, now.Add(-time.Hour)); err == nil {
		s.Close()
		t.Fatal("active enrollment with a clock behind the high-water mark reopened")
	}
	s, err := Open(dir, binding)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if closed, err := s.AgreementClosed(); closed || err != nil {
		t.Fatal("incomplete transaction left a closure", closed, err)
	}
	if err := s.db.exec("DROP TRIGGER reject_clock"); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseAgreement(now); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	closedStore, err := OpenAt(dir, binding, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer closedStore.Close()
	if err := closedStore.Replace(nil, recordAt(1)); !errors.Is(err, ErrUploadDenied) {
		t.Fatal("terminal grant-only store accepted a new grant", err)
	}
}
