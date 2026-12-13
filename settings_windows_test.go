//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsPersistWithDPAPI(t *testing.T) {
	configRoot := t.TempDir()
	t.Setenv("APPDATA", configRoot)
	want := Settings{NodeName: "baka-node-testbox", Token: "test-token-64281937", Peers: []Peer{}}
	if err := saveSettings(want); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configRoot, "BakaRemote", "settings.dat")
	ciphertext, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, []byte(want.Token)) {
		t.Fatal("settings.dat contains the OpenP2P token in plaintext")
	}
	got, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Token != want.Token || got.NodeName != want.NodeName {
		t.Fatalf("settings round trip mismatch: got node=%q tokenPresent=%t", got.NodeName, got.Token != "")
	}
}
