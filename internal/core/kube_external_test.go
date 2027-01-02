package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestKubeExternalCertificateImport(t *testing.T) {
	c := securityCore(t)
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "external cert"})
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	client, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(client)
	var calls atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if len(r.TLS.VerifiedChains) == 0 || !r.TLS.PeerCertificates[0].Equal(client) || r.URL.Path != "/api/v1/namespaces/shop/pods" {
			t.Error("wrong identity or scope")
			w.WriteHeader(403)
			return
		}
		fmt.Fprint(w, `{"items":[]}`)
	}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	defer srv.Close()
	root := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	config := []byte(fmt.Sprintf(`kind: Config
apiVersion: v1
clusters:
- name: test
  cluster: {server: %s, certificate-authority: never-open-ca}
users:
- name: tester
  user: {client-certificate: never-open-cert, client-key: never-open-key}
contexts:
- name: review
  context: {cluster: test, user: tester}
- name: other
  context: {cluster: test, user: tester}
`, srv.URL))
	src := protocol.KubeSource{Path: write("config", config)}
	first, err := c.PreviewKube(src)
	if err != nil || len(first.Contexts) != 2 || first.Contexts[0].Blocked != "external_files" || !slices.Equal(first.Contexts[0].Files, []string{"ca", "cert", "key"}) {
		t.Fatal(first, err)
	}
	b := protocol.KubeBinding{WorkspaceID: w.ID, Context: "review", Namespaces: []string{"shop"}, ReadPolicy: "deny", LogPolicy: "deny", ScalePolicy: "deny", TerminalPolicy: "deny", MutationPolicy: "deny"}
	if _, err = c.ImportKube(src, first.Digest, b); err == nil {
		t.Fatal("unconfirmed references accepted")
	}
	encode := func(kind string, data []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}) }
	src.ConfigDigest = first.Digest
	src.Context = b.Context
	ca := encode("CERTIFICATE", srv.Certificate().Raw)
	src.CA = write("chosen-ca", ca)
	src.Cert = write("chosen-cert", encode("CERTIFICATE", der))
	if _, err = c.PreviewKube(src); err == nil {
		t.Fatal("missing key accepted")
	}
	writeKey := func(k ed25519.PrivateKey) string {
		t.Helper()
		data, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return write("chosen-key", encode("PRIVATE KEY", data))
	}
	src.Key = writeKey(ed25519.NewKeyFromSeed(make([]byte, 32)))
	mismatch, err := c.PreviewKube(src)
	if err != nil || mismatch.Contexts[0].Blocked != "invalid_certificate" {
		t.Fatal(mismatch, err)
	}
	writeKey(key)
	checked, err := c.PreviewKube(src)
	if err != nil || checked.Contexts[0].Blocked != "" || checked.Contexts[0].ClientFingerprint == "" || checked.Contexts[1].Blocked != "external_files" {
		t.Fatal(checked, err)
	}
	preview, _ := json.Marshal(checked)
	for _, s := range []string{"chosen-key", "never-open", "BEGIN ", root} {
		if bytes.Contains(preview, []byte(s)) {
			t.Fatal("preview leaked source")
		}
	}
	other := b
	other.Context = "other"
	if _, err = c.ImportKube(src, checked.Digest, other); err == nil {
		t.Fatal("review transferred to different context")
	}
	write("chosen-ca", append(bytes.Clone(ca), '\n'))
	if _, err = c.ImportKube(src, checked.Digest, b); err == nil {
		t.Fatal("changed CA accepted")
	}
	write("chosen-ca", ca)
	write("config", append(bytes.Clone(config), '\n'))
	if _, err = c.ImportKube(src, checked.Digest, b); err == nil {
		t.Fatal("changed config accepted")
	}
	write("config", config)
	b, err = c.ImportKube(src, checked.Digest, b)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("import contacted cluster")
	}
	for _, path := range []string{src.CA, src.Cert, src.Key, src.Path} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = c.ReadKube(protocol.KubeQuery{ClusterID: b.ID, WorkspaceID: b.WorkspaceID, Namespace: "shop", Resource: "pods"}); err != nil || calls.Load() != 1 {
		t.Fatalf("mTLS read after removing source files: %v (%d requests)", err, calls.Load())
	}
}
