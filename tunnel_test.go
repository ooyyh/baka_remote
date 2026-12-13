package main

import (
	"strings"
	"testing"
)

func TestValidateConnectRequest(t *testing.T) {
	tests := []struct {
		name    string
		request ConnectRequest
		wantErr bool
	}{
		{name: "valid RDP", request: ConnectRequest{PeerNode: "officepc1", Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 3389, LocalPort: 13389}},
		{name: "valid IPv6", request: ConnectRequest{PeerNode: "office-pc-01", Protocol: "tcp", TargetHost: "::1", TargetPort: 22, LocalPort: 10022}},
		{name: "short node", request: ConnectRequest{PeerNode: "pc1", Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 3389, LocalPort: 13389}, wantErr: true},
		{name: "invalid node character", request: ConnectRequest{PeerNode: "office pc1", Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 3389, LocalPort: 13389}, wantErr: true},
		{name: "invalid protocol", request: ConnectRequest{PeerNode: "officepc1", Protocol: "icmp", TargetHost: "127.0.0.1", TargetPort: 3389, LocalPort: 13389}, wantErr: true},
		{name: "invalid host", request: ConnectRequest{PeerNode: "officepc1", Protocol: "tcp", TargetHost: "localhost/path", TargetPort: 3389, LocalPort: 13389}, wantErr: true},
		{name: "invalid target port", request: ConnectRequest{PeerNode: "officepc1", Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 65536, LocalPort: 13389}, wantErr: true},
		{name: "privileged local port", request: ConnectRequest{PeerNode: "officepc1", Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 3389, LocalPort: 338}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateConnectRequest(test.request)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateConnectRequest() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestUniqueNode(t *testing.T) {
	first := uniqueNode("baka-node-workstation")
	second := uniqueNode("baka-node-workstation")
	if len(first) < 8 || len(first) > 31 {
		t.Fatalf("node name length = %d, want 8–31: %q", len(first), first)
	}
	if first == second {
		t.Fatalf("uniqueNode returned duplicate names: %q", first)
	}
	if strings.Trim(first, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		t.Fatalf("node name contains unsupported characters: %q", first)
	}
}

func TestProtectedSettingsRoundTrip(t *testing.T) {
	plain := []byte(`{"nodeName":"baka-node-workstation","token":"sample-test-token-not-a-real-credential"}`)
	key := []byte("0123456789abcdef0123456789abcdef")
	sealed, err := protectWithKey(plain, key)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), "sample-test-token-not-a-real-credential") {
		t.Fatal("protected settings contain plaintext credentials")
	}
	opened, err := unprotectWithKey(sealed, key)
	if err != nil {
		t.Fatal(err)
	}
	if string(opened) != string(plain) {
		t.Fatalf("unprotect() = %q, want %q", opened, plain)
	}
	sealed[len(sealed)-1] ^= 0x80
	if _, err := unprotectWithKey(sealed, key); err == nil {
		t.Fatal("unprotect accepted tampered settings")
	}
}

func TestOpenP2PEnvironmentReplacesInheritedToken(t *testing.T) {
	t.Setenv("OPENP2P_TOKEN", "stale-parent-token")
	t.Setenv("BAKA_REMOTE_BOOTSTRAP_TOKEN", "one-time-bootstrap-token")
	environment := openP2PEnvironment("current-session-token")
	found := ""
	count := 0
	for _, entry := range environment {
		key, value, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(key, "OPENP2P_TOKEN") {
			found = value
			count++
		}
		if ok && strings.EqualFold(key, "BAKA_REMOTE_BOOTSTRAP_TOKEN") {
			t.Fatal("one-time bootstrap credential leaked to the OpenP2P child environment")
		}
	}
	if count != 1 || found != "current-session-token" {
		t.Fatalf("OpenP2P token env entries = %d with value %q", count, found)
	}
}

func TestUDPIsNotAcceptedForLoopbackOnlyMappings(t *testing.T) {
	err := validateConnectRequest(ConnectRequest{PeerNode: "officepc1", Protocol: "udp", TargetHost: "127.0.0.1", TargetPort: 53, LocalPort: 10053})
	if err == nil || !strings.Contains(err.Error(), "UDP") {
		t.Fatalf("validateConnectRequest(udp) error = %v, want an explicit loopback limitation", err)
	}
}

func TestOpenP2PLogRedactsToken(t *testing.T) {
	manager := NewTunnelManager()
	manager.secret = "test-token-value"
	manager.status = TunnelStatus{Running: true}
	manager.appendLogLocked("token=test-token-value")
	if strings.Contains(manager.log.String(), "test-token-value") {
		t.Fatal("OpenP2P token leaked to captured log")
	}
	if !strings.Contains(manager.log.String(), "[REDACTED]") {
		t.Fatalf("redacted marker missing from %q", manager.log.String())
	}
}

func TestValidOpenP2PReleaseTag(t *testing.T) {
	for _, tag := range []string{"v3.25.11", "4.0.0-rc1", "v1.2.3_build"} {
		if !validReleaseTag(tag) {
			t.Errorf("valid release tag rejected: %q", tag)
		}
	}
	for _, tag := range []string{"", "..", "v3/../../evil", "v1.2.3\\payload", strings.Repeat("a", 65)} {
		if validReleaseTag(tag) {
			t.Errorf("invalid release tag accepted: %q", tag)
		}
	}
}
