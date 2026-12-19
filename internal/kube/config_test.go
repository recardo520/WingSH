package kube

import (
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestStaticConfigOnly(t *testing.T) {
	const fixture = `kind: Config
apiVersion: v1
contexts:
- name: local
  context: {cluster: one, user: viewer}
clusters:
- name: one
  cluster:
    server: https://example.invalid
users:
- name: viewer
  user:
    token: fixture-credential
`
	for _, unsafe := range []string{
		strings.Replace(fixture, "https://", "http://", 1),
		strings.Replace(fixture, "https://", "https://embedded:password@", 1),
		strings.Replace(fixture, "    server:", "    insecure-skip-tls-verify: true\n    server:", 1),
		strings.Replace(fixture, "    server:", "    proxy-url: https://proxy.invalid\n    server:", 1),
		strings.Replace(fixture, "    server:", "    certificate-authority: /etc/unknown\n    server:", 1),
		fixture + "    as: another-user\n", fixture + "    tokenFile: /etc/unknown\n",
		fixture + "    token: second\n", fixture + "---\n" + fixture,
		fixture + "    unknownAuth: test\n",
	} {
		p, configs, err := parseSource([]byte(unsafe), protocol.KubeSource{})
		if err == nil && (len(configs) != 0 || len(p.Contexts) != 1 || p.Contexts[0].Blocked == "") {
			t.Fatal("invalid context accepted")
		}
		if err != nil && strings.Contains(err.Error(), "fixture-credential") {
			t.Fatal("parser leaked credentials")
		}
	}
}
