package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestValidateSFTPRequest(t *testing.T) {
	temp := filepath.Join(t.TempDir(), "upload.txt")
	if err := os.WriteFile(temp, []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	peer := Peer{NodeName: "officepc1", Protocol: "tcp", Host: "192.0.2.10", Port: 22, LocalPort: 10022}
	valid := TransferRequest{PeerID: "peer-1", Direction: "upload", Username: "operator", Password: "test-password", LocalPath: temp, RemotePath: "/tmp/upload.txt"}
	if err := validateTransferRequest(peer, valid); err != nil {
		t.Fatalf("valid transfer rejected: %v", err)
	}
	badFingerprint := valid
	badFingerprint.TrustedFingerprint = "MD5:incorrect"
	if err := validateTransferRequest(peer, badFingerprint); err == nil {
		t.Fatal("invalid fingerprint format was accepted")
	}
	badPath := valid
	badPath.RemotePath = "/tmp/a\nHostKeyAlias rogue"
	if err := validateTransferRequest(peer, badPath); err == nil {
		t.Fatal("remote path with a newline was accepted")
	}
}

func TestUnknownSSHHostRequiresOneTimeFingerprint(t *testing.T) {
	t.Setenv("USERPROFILE", t.TempDir())
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := ssh.FingerprintSHA256(key)
	callback, err := systemKnownHostsCallback("officepc1", "192.0.2.10", fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10022}
	if err := callback("ignored-alias", remote, key); err != nil {
		t.Fatalf("verified one-time fingerprint was rejected: %v", err)
	}
	callback, err = systemKnownHostsCallback("officepc1", "192.0.2.10", "SHA256:not-the-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := callback("ignored-alias", remote, key); err == nil {
		t.Fatal("incorrect fingerprint was accepted")
	}
}

func TestUnknownSSHHostAcceptsMatchingNodeOrAddressFingerprint(t *testing.T) {
	root := t.TempDir()
	t.Setenv("USERPROFILE", root)
	sshDir := filepath.Join(root, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sshDir, "known_hosts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	callback, err := systemKnownHostsCallback("officepc1", "192.0.2.10", ssh.FingerprintSHA256(key))
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10022}
	if err := callback("ignored-alias", remote, key); err != nil {
		t.Fatalf("matching unknown-host fingerprint was rejected: %v", err)
	}
}

func TestKnownHostMismatchCannotBeOverriddenWithFingerprint(t *testing.T) {
	root := t.TempDir()
	t.Setenv("USERPROFILE", root)
	sshDir := filepath.Join(root, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sshDir, "known_hosts")
	oldPublic, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldKey, err := ssh.NewPublicKey(oldPublic)
	if err != nil {
		t.Fatal(err)
	}
	entry := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort("officepc1", "22"))}, oldKey)
	if err := os.WriteFile(path, []byte(entry+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	newPublic, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := ssh.NewPublicKey(newPublic)
	if err != nil {
		t.Fatal(err)
	}
	callback, err := systemKnownHostsCallback("officepc1", "192.0.2.10", ssh.FingerprintSHA256(newKey))
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 10022}
	if err := callback("ignored-alias", remote, newKey); err == nil {
		t.Fatal("recorded host-key mismatch was overridden by a supplied fingerprint")
	}
}
