// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
	"golang.org/x/sys/unix"
)

const lastSpaceObjectBytes = 32 << 20

// Even without allocation overhead, two objects exceed the host's disk
// offer. The other quotas and the request-count limit admit both.
func lastSpaceLimits() grantstore.UploadLimits {
	return grantstore.UploadLimits{
		HostBytes: 60 << 20, AgreementBytes: 128 << 20, RequesterBytes: 128 << 20,
		MaxRequests: 2,
	}
}

func runLastSpaceProvider(t *testing.T, role string) {
	t.Helper()
	var enrollment providerEnrollment
	readIsolatedEnrollment(t, &enrollment)
	limits := lastSpaceLimits()
	reopened := role == "last-space-reopened-provider"
	open := lan.CreateUploadProvider
	if reopened {
		open = lan.OpenUploadProvider
	}
	provider, err := open("store", enrollment.StoreID, enrollment.Agreement, enrollment.UploaderKey, limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := provider.Close(); err != nil {
			t.Error(err)
		}
	})
	checkLedger := func(wantRows int, wantStored uint64) uint64 {
		t.Helper()
		rows, charge, err := provider.UploadUsage()
		if err != nil {
			t.Fatal(err)
		}
		reserved, stored, err := provider.UploadAccounting()
		if err != nil || rows != wantRows || stored != wantStored || stored > charge || reserved != charge-stored ||
			(wantRows == 0 && charge != 0) || (wantRows == 1 && (charge < lastSpaceObjectBytes || charge > limits.HostBytes)) {
			t.Fatalf("reservation ledger: rows=%d charge=%d reserved=%d stored=%d err=%v", rows, charge, reserved, stored, err)
		}
		return charge
	}
	var before uint64
	if reopened {
		before = checkLedger(1, 0)
		_, available := lastSpaceTestVolume(t)
		if available < before {
			t.Fatalf("reopened provider has %d bytes available for a reservation charged %d bytes", available, before)
		}
		fmt.Println("After restart: released disk space covers the original reservation.")
	} else {
		checkLedger(0, 0)
	}

	host := testPeerIdentity(t, enrollment.ProviderSeed)
	listener, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(netip.MustParseAddrPort(isolatedRecoveryAddress)))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	fmt.Println("HiveScope recovery provider ready")
	// Hold both independent TCP sockets before starting either protocol
	// handler. Neither client can finish a request before its peer connects.
	var sockets [2]net.Conn
	for i := range sockets {
		socket, err := listener.Accept()
		if err != nil {
			t.Fatalf("accept connection %d: %v", i+1, err)
		}
		defer socket.Close()
		sockets[i] = socket
	}
	first := make(chan error, 1)
	go func() { first <- provider.ServeRead(ctx, sockets[0], host) }()
	second := provider.ServeRead(ctx, sockets[1], host)
	if err := errors.Join(<-first, second); err != nil {
		t.Fatal(err)
	}
	if !reopened {
		before = checkLedger(1, 0)
	}
	// The third exchange is the winner's PUT, or its FINALIZE after restart.
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if reopened {
		if err := provider.ServeRead(ctx, socket, host); err != nil {
			t.Fatal(err)
		}
	} else {
		putCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		var putErr error
		go func() {
			defer close(done)
			putErr = provider.ServeRead(putCtx, socket, host)
		}()
		defer func() { stop(); <-done }()

		volume, _ := lastSpaceTestVolume(t)
		waitForWinningObject(t, putCtx, done, volume)
		fillWinningPutVolume(t, volume)
		fmt.Println("Winning PUT: provider volume full before END.")
		<-done
		if putErr != nil {
			t.Fatal(putErr)
		}
	}
	after := checkLedger(1, 0)
	if after != before {
		t.Fatalf("single reserved charge changed from %d to %d bytes", before, after)
	}
	fmt.Printf("Last-space reserved charge: %d bytes\n", after)
	if !reopened {
		return
	}
	for _, exchange := range []struct {
		name       string
		wantStored uint64
	}{
		{"object PUT", 0}, {"catalog PUT", 0},
		{"FINALIZE", before}, {"repeated FINALIZE", before}, {"read grant", before},
	} {
		socket, err := listener.Accept()
		if err != nil {
			t.Fatalf("accept %s: %v", exchange.name, err)
		}
		if err := provider.ServeRead(ctx, socket, host); err != nil {
			t.Fatalf("serve %s: %v", exchange.name, err)
		}
		if charge := checkLedger(1, exchange.wantStored); charge != before {
			t.Fatalf("after %s: charge changed from %d to %d bytes", exchange.name, before, charge)
		}
	}
	fmt.Printf("After disk-full retry: one stored charge of %d bytes; zero reserved.\n", before)
}

// The observer mounts a bounded ext4 image and runs the provider one
// directory below its mount point. Refuse to apply pressure anywhere else.
func lastSpaceTestVolume(t *testing.T) (device, availableBytes uint64) {
	t.Helper()
	var store, mount, outside unix.Stat_t
	if err := unix.Stat("store", &store); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat("..", &mount); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat("../..", &outside); err != nil {
		t.Fatal(err)
	}
	var fs unix.Statfs_t
	if err := unix.Statfs("store", &fs); err != nil {
		t.Fatal(err)
	}
	if store.Dev != mount.Dev || mount.Dev == outside.Dev || fs.Type != unix.EXT4_SUPER_MAGIC ||
		fs.Frsize != 4096 || fs.Blocks == 0 || fs.Blocks > (96<<20)/4096 {
		t.Fatal("expected the private ext4 provider volume of at most 96 MiB")
	}
	return store.Dev, uint64(fs.Bavail) * uint64(fs.Frsize)
}

// The client holds back END. Observe the provider's real, unnamed staging
// file so buffered TCP bytes cannot be mistaken for a completed disk write.
func waitForWinningObject(t *testing.T, ctx context.Context, done <-chan struct{}, device uint64) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range fds {
			var st unix.Stat_t
			err := unix.Stat(filepath.Join("/proc/self/fd", fd.Name()), &st)
			if errors.Is(err, unix.ENOENT) { // The descriptor closed after ReadDir.
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if st.Dev == device && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 0 &&
				st.Size == lastSpaceObjectBytes && st.Blocks*512 >= lastSpaceObjectBytes {
				fmt.Println("Winning PUT: provider wrote all DATA to its private slot.")
				return
			}
		}
		select {
		case <-done:
			t.Fatal("PUT ended before the full private slot was observed")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}

func fillWinningPutVolume(t *testing.T, device uint64) {
	t.Helper()
	// Hold an unlinked pressure file outside the store until the failed PUT
	// and its accounting checks are complete. Its blocks go away on close.
	fd, err := unix.Open(".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := unix.Close(fd); err != nil {
			t.Error(err)
		}
	})
	var target unix.Stat_t
	if err := unix.Fstat(fd, &target); err != nil || target.Dev != device {
		t.Fatalf("pressure file must share the verified store device: %v", err)
	}
	var offset int64
	for _, step := range []int64{1 << 20, 4096} {
		for {
			err := unix.Fallocate(fd, 0, offset, step)
			if errors.Is(err, unix.ENOSPC) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			offset += step
			if offset >= 96<<20 {
				t.Fatal("pressure allocation exceeded the private volume budget")
			}
		}
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil || offset == 0 || fs.Bavail != 0 {
		t.Fatalf("expected ENOSPC and zero free blocks: allocated=%d available=%d err=%v", offset, fs.Bavail, err)
	}
}
