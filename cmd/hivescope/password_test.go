// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

func TestHiddenLinePreservesPassphraseBytes(t *testing.T) {
	for _, end := range []string{"\n", "\r"} {
		input := "  🎵e\u0301🗝\x7f final  " + end
		got, err := readSecretLine(strings.NewReader(input))
		if err != nil || string(got) != "  🎵e\u0301 final  " {
			t.Fatal("terminal input changed the synthetic UTF-8 passphrase")
		}
	}
}

func TestHiddenLineDiscardsPartialInput(t *testing.T) {
	for _, end := range []string{"", "\x03", "\x04"} {
		got, err := readSecretLine(strings.NewReader("partial" + end))
		if err == nil || got != nil {
			t.Fatal("incomplete or canceled input yielded a passphrase")
		}
	}
}
