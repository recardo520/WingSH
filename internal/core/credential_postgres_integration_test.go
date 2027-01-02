package core

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"wingsh/internal/protocol"
)

// This opt-in suite uses an isolated PostgreSQL container, synthetic credentials
// and a private test CA. It never adds certificates to the system trust store.
func TestCredentialPostgresIntegration(t *testing.T) {
	if os.Getenv("WINGSH_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set WINGSH_POSTGRES_INTEGRATION=1 with Docker and postgres:17-alpine")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "WingSH isolated database fixture"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	files := map[string][]byte{
		"server.crt": certPEM,
		"server.key": pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private}),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	name := protocol.ID("wingsh-pg-test")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	const password = "synthetic-postgres-password"
	startup := "mkdir /wingsh-auth\ncp /wingsh-tls/server.crt /wingsh-tls/server.key /wingsh-auth/\nchown -R postgres:postgres /wingsh-auth\nchmod 0600 /wingsh-auth/server.key\nexec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/wingsh-auth/server.crt -c ssl_key_file=/wingsh-auth/server.key\n"
	cmd := exec.CommandContext(ctx, "docker", "run", "-d", "--name", name, "-p", "127.0.0.1::5432", "-e", "POSTGRES_USER=wingsh", "-e", "POSTGRES_DB=wingsh", "-e", "POSTGRES_PASSWORD="+password, "-v", dir+":/wingsh-tls:ro", "--entrypoint", "sh", "postgres:17-alpine", "-ec", startup)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("start isolated PostgreSQL: %s %v", output, err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if output, err := exec.CommandContext(cleanup, "docker", "rm", "-f", name).CombinedOutput(); err != nil {
			t.Errorf("remove isolated PostgreSQL: %s %v", output, err)
		}
	})
	for {
		state, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.State.Running}}", name).Output()
		if err != nil || strings.TrimSpace(string(state)) != "true" {
			output, _ := exec.Command("docker", "logs", name).CombinedOutput()
			t.Fatalf("database exited during startup: %s %v", output, err)
		}
		if exec.CommandContext(ctx, "docker", "exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "wingsh", "-d", "wingsh").Run() == nil {
			break
		}
		select {
		case <-ctx.Done():
			output, _ := exec.Command("docker", "logs", name).CombinedOutput()
			t.Fatalf("database did not become ready: %s", output)
		case <-time.After(100 * time.Millisecond):
		}
	}
	port, err := exec.CommandContext(ctx, "docker", "port", name, "5432/tcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.CredentialUse{Kind: "postgres", Environment: "test", Key: "DATABASE_PASSWORD", User: "wingsh", URL: "postgresql://" + strings.TrimSpace(string(port)) + "/wingsh", Statement: "SELECT 1"}
	if _, unknown, err := credentialPostgres(ctx, p, []byte(password)); err == nil || unknown || asError(err).Code != "DATABASE_AUTH" {
		t.Fatal("untrusted TLS certificate accepted", unknown, err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	config := func(secret string) *pgx.ConnConfig {
		t.Helper()
		cfg, err := postgresCredentialConfig(p, []byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		cfg.TLSConfig.RootCAs = pool
		return cfg
	}
	if _, unknown, err := queryCredentialPostgres(ctx, p, config("wrong-password")); err == nil || unknown || asError(err).Code != "DATABASE_AUTH" {
		t.Fatal("wrong credential accepted", unknown, err)
	}
	account := p
	account.User, account.Statement = "", "SELECT current_user"
	accountValue, _ := json.Marshal(SecretAccountPassword{Username: "wingsh", Password: password})
	defer clear(accountValue)
	accountConfig, err := postgresCredentialConfig(account, accountValue)
	if err != nil {
		t.Fatal(err)
	}
	accountConfig.TLSConfig.RootCAs = pool
	accountResult, unknown, err := queryCredentialPostgres(ctx, account, accountConfig)
	if err != nil || unknown || accountResult.(map[string]any)["rows"].([][]any)[0][0] != "wingsh" {
		t.Fatal("PostgreSQL account pair authentication failed", unknown, err)
	}
	query := func(queryCtx context.Context, statement string, readOnly bool) (any, bool, error) {
		next := p
		next.Statement, next.ReadOnly = statement, readOnly
		return queryCredentialPostgres(queryCtx, next, config(password))
	}
	for _, statement := range []string{"CREATE TABLE effects(value integer)", "INSERT INTO effects VALUES (1)"} {
		if _, unknown, err := query(ctx, statement, false); err != nil || unknown {
			t.Fatal(statement, unknown, err)
		}
	}
	for _, scenario := range []struct {
		statement string
		readOnly  bool
	}{
		{"INSERT INTO effects VALUES (2)", true},
		{"INSERT INTO effects VALUES (2); INSERT INTO effects VALUES (3)", false},
		{"INSERT INTO effects SELECT generate_series(1,101) RETURNING value", false},
	} {
		result, unknown, err := query(ctx, scenario.statement, scenario.readOnly)
		if err == nil || unknown || result == nil || result.(map[string]any)["transaction"] != "rolled_back" {
			t.Fatal("invalid or oversized transaction lacks acknowledged rollback", scenario, result, unknown, err)
		}
	}
	checks := 0
	revoked := context.WithValue(ctx, credentialDispatchKey{}, func() error {
		checks++
		if checks >= 3 {
			return protocol.Fail("PERMISSION_DENIED", "revoked before commit")
		}
		return nil
	})
	if result, unknown, err := query(revoked, "UPDATE effects SET value=2", false); err == nil || unknown || result == nil || result.(map[string]any)["transaction"] != "rolled_back" {
		t.Fatal("revoked transaction lacks acknowledged rollback", result, unknown, err)
	}
	result, unknown, err := query(ctx, "SELECT count(*), sum(value) FROM effects", true)
	if err != nil || unknown {
		t.Fatal(result, unknown, err)
	}
	rows := result.(map[string]any)["rows"].([][]any)
	if len(rows) != 1 || fmt.Sprint(rows[0]) != "[1 1]" {
		t.Fatal("failed transaction left effects", rows)
	}

	// Drop the real server's commit response after TLS decryption. The write
	// must remain unknown even when a later read observes the committed row.
	commit, err := (&pgproto3.Query{String: "commit"}).Encode(nil)
	if err != nil {
		t.Fatal(err)
	}
	lost := &postgresLostCommitConn{commit: commit}
	cfg := config(password)
	cfg.AfterNetConnect = func(_ context.Context, _ *pgconn.Config, conn net.Conn) (net.Conn, error) {
		lost.Conn = conn
		return lost, nil
	}
	next := p
	next.Statement = "INSERT INTO effects VALUES (4)"
	if result, unknown, err := queryCredentialPostgres(ctx, next, cfg); err == nil || !unknown || result != nil || asError(err).Code != "REMOTE_STATE_UNKNOWN" || !lost.dropped.Load() {
		t.Fatal("lost commit receipt was treated as a known outcome", result, unknown, err, lost.dropped.Load())
	}
	result, unknown, err = query(ctx, "SELECT count(*), sum(value) FROM effects", true)
	if err != nil || unknown {
		t.Fatal(result, unknown, err)
	}
	rows = result.(map[string]any)["rows"].([][]any)
	if len(rows) != 1 || fmt.Sprint(rows[0]) != "[2 5]" {
		t.Fatal("commit response loss did not follow an actual committed write", rows)
	}
}

type postgresLostCommitConn struct {
	net.Conn
	commit        []byte
	sent, dropped atomic.Bool
}

func (c *postgresLostCommitConn) Write(p []byte) (int, error) {
	if bytes.Contains(p, c.commit) {
		c.sent.Store(true)
	}
	return c.Conn.Write(p)
}

func (c *postgresLostCommitConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.sent.Load() {
		c.dropped.Store(true)
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}
