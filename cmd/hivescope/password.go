// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"unicode/utf8"

	"golang.org/x/term"
)

func readPassphrase() (passphrase []byte, err error) {
	return promptPassphrase("Recovery passphrase: ")
}

func promptPassphrase(prompt string) (passphrase []byte, err error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return nil, errors.New("enter the passphrase in an interactive terminal")
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGPIPE)
	defer signal.Stop(interrupt)

	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, fmt.Errorf("disable terminal echo: %w", err)
	}
	defer func() {
		if restoreErr := term.Restore(fd, state); restoreErr != nil {
			clear(passphrase)
			passphrase = nil
			err = errors.Join(err, fmt.Errorf("restore terminal: %w", restoreErr))
		}
		fmt.Fprintln(os.Stderr)
	}()
	if _, err := fmt.Fprint(os.Stderr, prompt); err != nil {
		return nil, err
	}

	// A real signal must restore echo even if the console read is blocked.
	// An interrupted prompt ends this CLI invocation before any recovery I/O.
	type result struct {
		line []byte
		err  error
	}
	input := make(chan result)
	done := make(chan struct{})
	defer close(done)
	go func() {
		line, err := readSecretLine(os.Stdin)
		select {
		case input <- result{line, err}:
		case <-done:
			clear(line)
		}
	}()
	select {
	case <-interrupt:
		return nil, errors.New("passphrase entry interrupted")
	case r := <-input:
		return r.line, r.err
	}
}

// Raw mode makes Enter and editing keys available without echo or terminal
// history. Preserve every other byte, including spaces and UTF-8 sequences.
func readSecretLine(input io.Reader) ([]byte, error) {
	var line []byte
	var key [1]byte
	for {
		if _, err := io.ReadFull(input, key[:]); err != nil {
			clear(line)
			return nil, err
		}
		switch key[0] {
		case '\n', '\r':
			return line, nil
		case 3, 4: // Ctrl+C or Ctrl+D
			clear(line)
			return nil, errors.New("passphrase entry canceled")
		case '\b', 0x7f:
			_, size := utf8.DecodeLastRune(line)
			clear(line[len(line)-size:])
			line = line[:len(line)-size]
		default:
			line = append(line, key[0])
		}
	}
}
