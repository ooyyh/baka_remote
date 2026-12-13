//go:build windows

package main

import (
	"bytes"
	"testing"
)

func TestDPAPISettingsRoundTrip(t *testing.T) {
	plain := []byte(`{"nodeName":"baka-node-workstation","token":"current-user-secret"}`)
	ciphertext, err := protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, []byte("current-user-secret")) {
		t.Fatal("DPAPI output contains plaintext settings")
	}
	decoded, err := unprotect(ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, plain) {
		t.Fatal("DPAPI round-trip changed the settings payload")
	}
}
