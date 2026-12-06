// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
)

// Delay only the provider's wait for a second stream. The first stream
// delivers the actual STATE and EOF, so the normal ConfirmUpload client
// finishes and closes its connection. Yamux observes that close and closes
// the provider socket before the next idle deadline reaches the kernel.
type idleAfterFinalize struct {
	net.Conn
	ctx             context.Context
	closed          chan struct{}
	notifyClose     sync.Once
	initialDeadline time.Time
	waitingForFirst bool
	idleErr         error
}

func (c *idleAfterFinalize) SetDeadline(d time.Time) error {
	if !d.IsZero() {
		switch {
		case c.initialDeadline.IsZero():
			c.initialDeadline = d
		case d.Equal(c.initialDeadline):
			// ServeRead reuses its handshake deadline to accept the first stream.
			c.waitingForFirst = true
		case c.waitingForFirst:
			select {
			case <-c.closed:
				c.idleErr = c.Conn.SetDeadline(d)
				return c.idleErr
			case <-c.ctx.Done():
				return c.ctx.Err()
			}
		}
	}
	return c.Conn.SetDeadline(d)
}

func (c *idleAfterFinalize) Close() error {
	err := c.Conn.Close()
	c.notifyClose.Do(func() { close(c.closed) })
	return err
}

func TestClientCloseAfterPendingFinalize(t *testing.T) {
	trial := newPublicationTrial(t)
	object, _ := fiveByteSnapshot(t)
	state, charge := trial.reserve(t)
	trial.stage(t, lan.UploadObject, object, lan.UploadObject, state.Deadline)
	objectPath := filepath.Join(trial.dir, "item-1-2")
	before := checkStagedBytes(t, objectPath, object)
	want := grantstore.UploadState{Code: 1, Mask: lan.UploadObject, Deadline: state.Deadline}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := trial.listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	socket := &idleAfterFinalize{ctx: ctx, closed: make(chan struct{})}
	host := receiptWitness{trial.host, make(chan [132]byte, 1)}
	served := make(chan error, 1)
	go func() {
		conn, err := trial.listener.Accept()
		if err == nil {
			socket.Conn = conn
			err = trial.provider.ServeRead(ctx, socket, host)
		}
		served <- err
	}()
	endpoint := trial.listener.Addr().(*net.TCPAddr).AddrPort()
	receiptDir := t.TempDir()
	expiry := trial.agreement.Expiry.Unix()
	reply, clientErr := lan.ConfirmUpload(ctx, endpoint, trial.pin, trial.uploader, trial.manifest, expiry, receiptDir)
	if serverErr := <-served; clientErr != nil || reply != want || serverErr != nil || !errors.Is(socket.idleErr, net.ErrClosed) {
		t.Fatalf("partial FINALIZE: reply=%+v client=%v provider=%v idle deadline=%v", reply, clientErr, serverErr, socket.idleErr)
	}
	select {
	case <-host.signed:
		t.Fatal("provider signed a receipt with only the object staged")
	default:
	}
	expectEmptyDir(t, receiptDir)

	if got, err := trial.exchange(t, lan.ReservationStatus, trial.uploader, trial.manifest, false); err != nil || got != want {
		t.Fatalf("STATUS on a new connection: got=%+v want=%+v err=%v", got, want, err)
	}
	after := checkStagedBytes(t, objectPath, object)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("pending FINALIZE replaced or rewrote the staged object")
	}
	if _, err := os.Lstat(filepath.Join(trial.dir, "item-1-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected catalog slot to remain absent, got %v", err)
	}
	rows, total, err := trial.provider.UploadUsage()
	if err != nil || rows != 1 || total != charge {
		t.Fatalf("pending reservation: rows=%d charge=%d want=%d err=%v", rows, total, charge, err)
	}
	reserved, stored, err := trial.provider.UploadAccounting()
	if err != nil || reserved != charge || stored != 0 {
		t.Fatalf("unexpected publication: reserved=%d stored=%d want reserved=%d err=%v", reserved, stored, charge, err)
	}
	t.Logf("Client closed after pending FINALIZE: STATUS mask 02, original deadline, %d staged object bytes unchanged, no signed receipt.", len(object))
}
