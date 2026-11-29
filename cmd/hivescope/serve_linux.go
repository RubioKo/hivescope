// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
	"golang.org/x/sys/unix"
)

func openProfile(path string) (*os.File, providerProfile, error) {
	var empty providerProfile
	fd, err := unix.Open(filepath.Clean(path), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, empty, errProfile
	}
	dir := os.NewFile(uintptr(fd), path)
	profile, err := readPrivateEnrollment(fd, "provider.json", true)
	if err != nil {
		dir.Close()
		return nil, empty, err
	}
	return dir, profile, nil
}

func readPrivateEnrollment(dir int, name string, local bool) (providerProfile, error) {
	var st unix.Stat_t
	var empty providerProfile
	uid := uint32(os.Geteuid())
	if unix.Fstat(dir, &st) != nil || st.Uid != uid || st.Mode&0077 != 0 {
		return empty, errProfile
	}
	fd, err := unix.Openat(dir, name, packageReadFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return empty, errProfile
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uid || st.Mode&0077 != 0 || st.Nlink != 1 {
		return empty, errProfile
	}
	return readProfileJSON(f, local)
}

func readProfileJSON(f *os.File, local bool) (providerProfile, error) {
	const maxSize = 4096
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil || len(data) > maxSize {
		return providerProfile{}, errProfile
	}
	return decodeEnrollment(data, local)
}

// SQLite's NOFOLLOW rejects symlinks in parent directories as well. Use
// the real name of the opened directory and verify it still refers to it.
func profileDirectoryName(dir *os.File) (string, error) {
	path, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()))
	if err != nil {
		return "", errProfile
	}
	held, err := dir.Stat()
	if err != nil {
		return "", errProfile
	}
	named, err := os.Lstat(path)
	if err != nil || !os.SameFile(held, named) {
		return "", errProfile
	}
	return path, nil
}

func servePrepared(path string, endpoint netip.AddrPort, quotaBytes uint64, out io.Writer) (err error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, profile, err := openProfile(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	pin := profile.agreement.ProviderKey
	key, err := loadProviderIdentity(ctx, pin)
	if err != nil {
		return err
	}
	clearProviderIdentity(key)
	profilePath, err := profileDirectoryName(dir)
	if err != nil {
		return err
	}
	storePath := filepath.Join(profilePath, "store")
	var provider *lan.ReadProvider
	if quotaBytes == 0 {
		provider, err = lan.OpenRecoveryProvider(storePath, profile.storeID, profile.agreement, profile.uploader)
	} else {
		limits := grantstore.UploadLimits{
			HostBytes: quotaBytes, AgreementBytes: quotaBytes, RequesterBytes: quotaBytes,
			FreeMargin: 64 << 20, MaxRequests: 64,
		}
		provider, err = lan.OpenUploadProvider(storePath, profile.storeID, profile.agreement, profile.uploader, limits)
	}
	if err != nil {
		return errors.New("cannot reopen the prepared store; check its enrollment, grant state and exclusive access")
	}
	defer func() {
		if closeErr := provider.Close(); closeErr != nil && err == nil {
			err = errors.New("could not close the provider store cleanly")
		}
	}()
	listener, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(endpoint))
	if err != nil {
		return errors.New("cannot listen on the selected local address and port")
	}
	return serveConnections(ctx, listener, provider, pin, out)
}

func serveConnections(parent context.Context, listener *net.TCPListener, provider *lan.ReadProvider, pin [32]byte, out io.Writer) error {
	ctx, cancel := context.WithCancelCause(parent)
	var workers sync.WaitGroup
	stopListener := context.AfterFunc(ctx, func() { listener.Close() })
	defer func() {
		cancel(nil)
		listener.Close()
		stopListener()
		workers.Wait()
	}()

	workers.Add(1)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := checkProviderVault(ctx, pin); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	if _, err := fmt.Fprintln(out, "Provider ready."); err != nil {
		return errors.New("cannot announce provider readiness")
	}
	// Bound sockets and vault lookups before authentication, in addition to
	// the protocol's authenticated stream and peer limits.
	slots := make(chan struct{}, 16)
	for {
		conn, err := listener.AcceptTCP()
		if err != nil {
			if parent.Err() != nil {
				return nil
			}
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return errors.New("provider listener stopped unexpectedly")
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() { <-slots }()
			identity, err := loadProviderIdentity(ctx, pin)
			if err != nil {
				conn.Close()
				cancel(err)
				return
			}
			defer clearProviderIdentity(identity)
			// ServeRead owns the socket and closes it on cancellation. Protocol
			// failures belong to this connection only.
			_ = provider.ServeRead(ctx, conn, identity)
		}()
	}
}
