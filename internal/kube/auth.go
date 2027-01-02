package kube

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	v1 "k8s.io/client-go/tools/clientcmd/api/v1"
	"wingsh/internal/protocol"
)

type TrustedExec struct {
	Config                                             v1.ExecConfig
	Program, Review, Context, ConfigDigest, SourceFile string
}

func inspectExec(configFile, contextName, configDigest string, s Snapshot) (*protocol.KubeExecReview, error) {
	t := s.Exec
	bad := protocol.Fail("KUBE_AUTH_REVIEW_REQUIRED", "Review the authentication program and arguments in Desktop")
	if t == nil || t.Config.APIVersion != "client.authentication.k8s.io/v1" && t.Config.APIVersion != "client.authentication.k8s.io/v1beta1" || (t.Config.InteractiveMode != "" && t.Config.InteractiveMode != "Never" && t.Config.InteractiveMode != "IfAvailable") || t.Config.APIVersion == "client.authentication.k8s.io/v1" && t.Config.InteractiveMode == "" || len(t.Config.Args) > 256 {
		return nil, bad
	}
	program := t.Program
	if program == "" {
		program = t.Config.Command
		if !filepath.IsAbs(program) {
			if strings.ContainsAny(program, "/\\") {
				program = filepath.Join(filepath.Dir(configFile), program)
			} else {
				var err error
				program, err = exec.LookPath(program)
				if err != nil {
					return nil, bad
				}
			}
		}
	}
	program, err := filepath.EvalSymlinks(program)
	if err != nil || !filepath.IsAbs(program) {
		return nil, bad
	}
	f, err := os.Open(program)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode()&0111 == 0 || info.Size() > 512<<20 {
		return nil, bad
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, 512<<20+1))
	if err != nil || n != info.Size() {
		return nil, bad
	}
	var names []string
	for _, env := range t.Config.Env {
		if env.Name == "" || strings.ContainsAny(env.Name, "=\x00") || env.Name == "KUBERNETES_EXEC_INFO" || strings.ContainsRune(env.Value, 0) {
			return nil, bad
		}
		names = append(names, env.Name)
	}
	digest, err := protocol.Digest([]any{s.Server, contextName, configDigest, program, hex.EncodeToString(hash.Sum(nil)), t.Config})
	if err != nil {
		return nil, err
	}
	return &protocol.KubeExecReview{Program: program, Args: t.Config.Args, Environment: names, Digest: digest}, nil
}

type authOutput struct{ bytes.Buffer }

func (b *authOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 1<<20 {
		return 0, protocol.Fail("KUBE_AUTH", "Authentication output exceeded 1 MiB")
	}
	return b.Buffer.Write(p)
}

// ResolveAuth is called only after project/operation admission. Parsing and
// importing config never reach this path. The result stays in Core memory.
func ResolveAuth(ctx context.Context, s Snapshot) (Snapshot, error) {
	t := s.Exec
	if t == nil {
		return s, nil
	}
	review, err := inspectExec(t.SourceFile, t.Context, t.ConfigDigest, s)
	if err != nil || t.Review == "" || review.Digest != t.Review {
		return Snapshot{}, protocol.Fail("KUBE_AUTH_REVIEW_REQUIRED", "Authentication program or configuration changed. Re-import and review it in Desktop")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, review.Program, t.Config.Args...)
	cmd.WaitDelay = time.Second
	cmd.Env = os.Environ()
	for _, env := range t.Config.Env {
		cmd.Env = append(cmd.Env, env.Name+"="+env.Value)
	}
	spec := map[string]any{"interactive": false}
	if t.Config.ProvideClusterInfo {
		spec["cluster"] = map[string]any{"server": s.Server, "certificate-authority-data": s.CA}
	}
	info, err := json.Marshal(map[string]any{"apiVersion": t.Config.APIVersion, "kind": "ExecCredential", "spec": spec})
	if err != nil {
		return Snapshot{}, err
	}
	cmd.Env = append(cmd.Env, "KUBERNETES_EXEC_INFO="+string(info))
	var output authOutput
	cmd.Stdout, cmd.Stderr = &output, io.Discard
	defer clear(output.Bytes())
	if err := cmd.Run(); err != nil {
		return Snapshot{}, protocol.Fail("KUBE_AUTH", "Authentication plugin failed or timed out. Complete provider login in Desktop and check the plugin installation")
	}
	var result struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Status     struct {
			Token                 string     `json:"token"`
			ClientCertificateData string     `json:"clientCertificateData"`
			ClientKeyData         string     `json:"clientKeyData"`
			Expiration            *time.Time `json:"expirationTimestamp"`
		} `json:"status"`
	}
	if json.Unmarshal(output.Bytes(), &result) != nil || result.Kind != "ExecCredential" || result.APIVersion != t.Config.APIVersion || result.Status.Expiration != nil && !time.Now().Before(*result.Status.Expiration) {
		return Snapshot{}, protocol.Fail("KUBE_AUTH", "Invalid or expired authentication response")
	}
	status := result.Status
	if status.Token != "" {
		if len(status.Token) > 16384 || status.ClientCertificateData != "" || status.ClientKeyData != "" || strings.IndexFunc(status.Token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return Snapshot{}, protocol.Fail("KUBE_AUTH", "Invalid authentication token")
		}
		s.Token = status.Token
	} else {
		if _, err := tls.X509KeyPair([]byte(status.ClientCertificateData), []byte(status.ClientKeyData)); err != nil {
			return Snapshot{}, protocol.Fail("KUBE_AUTH", "Invalid authentication certificate")
		}
		s.Cert, s.Key = []byte(status.ClientCertificateData), []byte(status.ClientKeyData)
	}
	return s, nil
}
