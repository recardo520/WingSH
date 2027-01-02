package cli

import (
	"crypto/rand"
	"io"
	"os"
	"strings"
	"testing"

	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestCapabilityPreflightWithDesktopCore(t *testing.T) {
	dir, err := os.MkdirTemp("", "ws-cap-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		t.Fatal(err)
	}
	aead, err := credential.Cipher(key)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	desktop, err := core.New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { desktop.Close() })
	server, err := ipc.Start(dir, desktop)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	c := &cli{dir: dir, caller: "capability-test", out: io.Discard, errOut: io.Discard}
	for _, capability := range []string{protocol.SudoCapability, protocol.FilePrivilegeCapability, protocol.CredentialUseCapability, protocol.KubeResourceCapability, protocol.KubePolicyCapability} {
		t.Run(capability, func(t *testing.T) {
			if err := c.requireCapability(capability); err != nil {
				t.Fatal(err)
			}
		})
	}
	const missing = "unsupported-test-capability"
	if err := c.requireCapability(missing); err == nil || protocol.AsError(err).Code != "CAPABILITY_UNSUPPORTED" || !strings.Contains(err.Error(), missing) {
		t.Fatalf("missing capability was not reported accurately: %v", err)
	}
}

func TestCapabilityPreflightStopsUnsupportedCommands(t *testing.T) {
	for _, tc := range []struct {
		name, capability string
		args             []string
	}{
		{"sudo", protocol.SudoCapability, []string{"run", "host_a", "/usr/bin/true", "--sudo-secret", "OPS", "--environment", "test", "--async"}},
		{"privileged-file", protocol.FilePrivilegeCapability, []string{"file", "get", "host_a", "/etc/example.conf", "--sudo-secret", "OPS", "--environment", "test"}},
		{"http-auth", protocol.CredentialUseCapability, []string{"auth", "http", "host_a", "https://example.test/health", "--secret", "OPS", "--environment", "test", "--async"}},
		{"kube-get", protocol.KubeResourceCapability, []string{"k8s", "get", "cluster", "test", "configmaps", "example"}},
		{"kube-list", protocol.KubeResourceCapability, []string{"k8s", "list", "cluster", "test", "configmaps", "--api-version", "v1"}},
		{"kube-control", protocol.KubePolicyCapability, []string{"k8s", "terminal", "cluster", "test", "pod", "container", "--control"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == "status" {
					return map[string]any{"capabilities": []string{}}, nil
				}
				return defaultRPC(r)
			})
			out, _ := invoke(t, dir, "", 5, append(tc.args, "--json")...)
			if !strings.Contains(out, `"code":"CAPABILITY_UNSUPPORTED"`) || !strings.Contains(out, tc.capability) || !strings.Contains(out, `"admission":"not_submitted"`) {
				t.Fatal(out)
			}
			for _, req := range f.requests {
				if req.Method != "status" && req.Method != "workspaces.resolve" {
					t.Fatal("unsupported operation proceeded past preflight", req.Method)
				}
			}
		})
	}
}
