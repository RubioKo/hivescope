// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/libp2p/go-libp2p/core/crypto"
	"golang.org/x/sys/unix"
)

// Cap only the provider-to-client TCP bytes on the separate object connection.
// The real provider handles authentication, grant checks and disk reads.
type interruptedObjectConn struct {
	net.Conn
	mu        sync.Mutex
	remaining int
	control   *os.File
	cutErr    error
}

func (c *interruptedObjectConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.remaining == 0 {
		return 0, net.ErrClosed
	}
	n, err := c.Conn.Write(p[:min(len(p), c.remaining)])
	c.remaining -= n
	if err != nil || c.remaining > 0 {
		return n, err
	}
	fmt.Println("Verify-save object transfer held.")
	controlErr := waitForDisconnect(c.control)
	c.cutErr = errors.Join(controlErr, c.Conn.Close())
	return n, net.ErrClosed
}

func waitForDisconnect(control *os.File) error {
	if err := control.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return err
	}
	const command = "disconnect\n"
	var message [len(command)]byte
	if _, err := io.ReadFull(control, message[:]); err != nil {
		return err
	}
	if string(message[:]) != command {
		return errors.New("expected observer's disconnect command")
	}
	return nil
}

func serveUntilDisconnected(t *testing.T, ctx context.Context, provider *lan.ReadProvider, socket net.Conn, host crypto.PrivKey) {
	t.Helper()
	// Opening both ends keeps the FIFO pollable before the observer attaches.
	control, err := os.OpenFile("disconnect.control", os.O_RDWR|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	info, err := control.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("expected a control FIFO in the provider profile")
	}
	conn := &interruptedObjectConn{
		Conn:      socket,
		control:   control,
		remaining: 256 << 10,
		cutErr:    errors.New("object transfer ended before the controlled disconnect"),
	}
	serveErr := provider.ServeRead(ctx, conn, host)
	// The transport writer runs independently of ServeRead. Its recorded cutoff
	// is the evidence, regardless of how the application observes socket close.
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.cutErr != nil {
		t.Fatalf("could not disconnect during verify-save: %v (serve: %v)", conn.cutErr, serveErr)
	}
}
