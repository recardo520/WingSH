// Package kube loads only selected, reviewed cluster identities. Import and
// preview never execute credential plugins or open unselected credential files.
package kube

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
	v1 "k8s.io/client-go/tools/clientcmd/api/v1"
	syaml "sigs.k8s.io/yaml"
	"wingsh/internal/protocol"
)

// Snapshot is encrypted as a unit. It is not a desktop or IPC type.
type Snapshot struct {
	Server        string
	CA, Cert, Key []byte
	Token         string
	Exec          *TrustedExec
}

var label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func Label(s string) bool { return len(s) <= 63 && label.MatchString(s) }
func validName(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) < 0
}

var badFile = errors.New("Invalid or unsupported Kubeconfig (single v1 Config, max 1 MiB)")

func readFile(path string, limit int64) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, badFile
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, badFile
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, badFile
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, badFile
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) != info.Size() {
		clear(raw)
		return nil, badFile
	}
	return raw, nil
}

func Read(src protocol.KubeSource) (protocol.KubePreview, map[string]Snapshot, error) {
	raw, err := readFile(src.Path, 1<<20)
	if err != nil {
		return protocol.KubePreview{}, nil, err
	}
	defer clear(raw)
	return parseSource(raw, src)
}

func parseSource(raw []byte, src protocol.KubeSource) (protocol.KubePreview, map[string]Snapshot, error) {
	var empty protocol.KubePreview
	if len(raw) > 1<<20 {
		return empty, nil, badFile
	}
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&doc) != nil || decoder.Decode(&doc) != io.EOF {
		return empty, nil, badFile
	}
	var config v1.Config
	if syaml.UnmarshalStrict(raw, &config) != nil || config.APIVersion != "v1" || config.Kind != "Config" || len(config.Contexts) == 0 || len(config.Contexts) > 128 {
		return empty, nil, badFile
	}
	clusters := map[string]v1.Cluster{}
	users := map[string]v1.AuthInfo{}
	for _, c := range config.Clusters {
		if _, ok := clusters[c.Name]; ok || !validName(c.Name) {
			return empty, nil, badFile
		}
		clusters[c.Name] = c.Cluster
	}
	for _, u := range config.AuthInfos {
		if _, ok := users[u.Name]; ok || !validName(u.Name) {
			return empty, nil, badFile
		}
		users[u.Name] = u.AuthInfo
	}
	digest := sha256.Sum256(raw)
	preview := protocol.KubePreview{Digest: hex.EncodeToString(digest[:])}
	external := src.Context != ""
	if external && src.ConfigDigest != preview.Digest {
		return empty, nil, errors.New("Kubeconfig changed; select it again")
	}
	if !external && (src.CA != "" || src.Cert != "" || src.Key != "" || src.Token != "" || src.TrustExec || src.ExecReview != "" || src.ConfigDigest != "") {
		return empty, nil, badFile
	}
	selected := map[string]Snapshot{}
	seen := map[string]bool{}
	for _, entry := range config.Contexts {
		x := entry.Context
		if !validName(entry.Name) || seen[entry.Name] || !validName(x.Cluster) || !validName(x.AuthInfo) {
			return empty, nil, badFile
		}
		seen[entry.Name] = true
		if x.Namespace == "" {
			x.Namespace = "default"
		}
		if !Label(x.Namespace) {
			return empty, nil, badFile
		}
		item := protocol.KubeContext{Name: entry.Name, Cluster: x.Cluster, User: x.AuthInfo, Namespace: x.Namespace}
		cluster, user := clusters[x.Cluster], users[x.AuthInfo]
		snap, reason := inspect(&item, cluster, user)
		if external && src.Context == entry.Name {
			if reason != "external_files" && reason != "auth_review" {
				return empty, nil, badFile
			}
			// Only the user-picked paths can supply bytes. Never try the paths
			// inside the config, even when they are absolute or appear to exist.
			var err error
			preview.Digest, err = applyFiles(src, &cluster, &user)
			if err != nil {
				return empty, nil, err
			}
			roles := item.Files
			snap, reason = inspect(&item, cluster, user)
			item.Files = roles
		}
		if snap.Exec != nil && (reason == "auth_review" || reason == "") {
			review, err := inspectExec(src.Path, entry.Name, preview.Digest, snap)
			if err != nil {
				item.Blocked = "exec_unavailable"
				preview.Contexts = append(preview.Contexts, item)
				continue
			}
			item.Exec = review
			if external && src.Context == entry.Name && src.TrustExec && src.ExecReview == review.Digest {
				snap.Exec.Program, snap.Exec.Review = review.Program, review.Digest
				snap.Exec.ConfigDigest, snap.Exec.Context = preview.Digest, entry.Name
				snap.Exec.SourceFile = src.Path
				reason = ""
			}
			if external && src.Context == entry.Name {
				preview.Digest, _ = protocol.Digest([]string{preview.Digest, review.Digest})
			}
		}
		item.Blocked = reason
		if reason == "" && (!external || src.Context == entry.Name) {
			selected[entry.Name] = snap
		}
		preview.Contexts = append(preview.Contexts, item)
	}
	if external && !seen[src.Context] {
		return empty, nil, badFile
	}
	return preview, selected, nil
}
func inspect(item *protocol.KubeContext, c v1.Cluster, u v1.AuthInfo) (Snapshot, string) {
	if u.Exec != nil || u.TokenFile != "" {
		if u.Exec != nil && u.TokenFile != "" || u.Token != "" || u.Username != "" || u.Password != "" || u.AuthProvider != nil || len(u.ClientCertificateData) != 0 || u.ClientCertificate != "" || len(u.ClientKeyData) != 0 || u.ClientKey != "" {
			return Snapshot{}, "unsupported_auth"
		}
		copy := u
		copy.Exec, copy.TokenFile, copy.Token = nil, "", "wingsh-managed-auth"
		s, reason := inspect(item, c, copy)
		s.Token = ""
		if u.TokenFile != "" {
			item.Auth = "token_file"
			item.Files = append(item.Files, "token")
			if reason == "" {
				reason = "external_files"
			}
		} else {
			item.Auth = "exec"
			s.Exec = &TrustedExec{Config: *u.Exec}
			if reason == "" {
				reason = "auth_review"
			}
		}
		return s, reason
	}
	var s Snapshot
	server, err := url.Parse(c.Server)
	if err != nil || server.Scheme != "https" || server.Hostname() == "" || server.User != nil || server.RawQuery != "" || server.ForceQuery || server.Fragment != "" || server.RawPath != "" || (server.Path != "" && server.Path != "/") || !validName(server.Host) || c.InsecureSkipTLSVerify || c.ProxyURL != "" || c.TLSServerName != "" {
		return s, "unsafe_server"
	}
	s.Server = "https://" + server.Host
	item.Server = s.Server
	if u.TokenFile != "" || u.Exec != nil || u.AuthProvider != nil || u.Username != "" || u.Password != "" || u.Impersonate != "" || u.ImpersonateUID != "" || len(u.ImpersonateGroups) > 0 || len(u.ImpersonateUserExtra) > 0 {
		return s, "unsupported_auth"
	}
	if (c.CertificateAuthority != "" && len(c.CertificateAuthorityData) > 0) ||
		(u.ClientCertificate != "" && len(u.ClientCertificateData) > 0) ||
		(u.ClientKey != "" && len(u.ClientKeyData) > 0) {
		return s, "unsupported_auth"
	}
	hasCert := u.ClientCertificate != "" || len(u.ClientCertificateData) > 0
	hasKey := u.ClientKey != "" || len(u.ClientKeyData) > 0
	if u.Token != "" {
		if hasCert || hasKey || len(u.Token) > 16384 || strings.IndexFunc(u.Token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return s, "unsupported_auth"
		}
		item.Auth = "token"
	} else {
		if !hasCert || !hasKey {
			return s, "invalid_certificate"
		}
		item.Auth = "certificate"
	}
	item.Files = nil
	if c.CertificateAuthority != "" {
		item.Files = append(item.Files, "ca")
	}
	if u.ClientCertificate != "" {
		item.Files = append(item.Files, "cert")
	}
	if u.ClientKey != "" {
		item.Files = append(item.Files, "key")
	}
	if len(item.Files) != 0 {
		return s, "external_files"
	}
	item.CA = "system"
	if len(c.CertificateAuthorityData) > 0 {
		if !x509.NewCertPool().AppendCertsFromPEM(c.CertificateAuthorityData) {
			return s, "invalid_ca"
		}
		s.CA = c.CertificateAuthorityData
		sum := sha256.Sum256(s.CA)
		item.CA = hex.EncodeToString(sum[:])
	}
	if u.Token != "" {
		s.Token = u.Token
	} else {
		if len(u.ClientKeyData) > 64<<10 {
			return s, "invalid_certificate"
		}
		pair, e := tls.X509KeyPair(u.ClientCertificateData, u.ClientKeyData)
		if e != nil {
			return s, "invalid_certificate"
		}
		sum := sha256.Sum256(pair.Certificate[0])
		item.ClientFingerprint = hex.EncodeToString(sum[:])
		s.Cert, s.Key = u.ClientCertificateData, u.ClientKeyData
	}
	return s, ""
}

// Bind the reviewed context, roles, paths and exact bytes to the save request.
// Embedded fields are immutable; the picker cannot override them.
func applyFiles(src protocol.KubeSource, c *v1.Cluster, u *v1.AuthInfo) (string, error) {
	invalid := errors.New("Cannot read selected Kubernetes certificate or key")
	files := []struct {
		path  string
		ref   *string
		data  *[]byte
		limit int64
	}{
		{src.CA, &c.CertificateAuthority, &c.CertificateAuthorityData, 1 << 20},
		{src.Cert, &u.ClientCertificate, &u.ClientCertificateData, 1 << 20},
		{src.Key, &u.ClientKey, &u.ClientKeyData, 64 << 10},
	}
	var hashes [4][32]byte
	for i, f := range files {
		if (*f.ref == "") != (f.path == "") {
			return "", invalid
		}
		if f.path == "" {
			continue
		}
		raw, err := readFile(f.path, f.limit)
		if err != nil {
			return "", invalid
		}
		if f.data != &u.ClientKeyData && !certificatePEM(raw) {
			clear(raw)
			return "", invalid
		}
		hashes[i] = sha256.Sum256(raw)
		*f.ref = ""
		*f.data = raw
	}
	if u.TokenFile != "" {
		if src.Token == "" {
			return "", invalid
		}
		raw, err := readFile(src.Token, 16385)
		if err != nil {
			return "", invalid
		}
		defer clear(raw)
		hashes[3] = sha256.Sum256(raw)
		u.Token, u.TokenFile = strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r"), ""
	} else if src.Token != "" {
		return "", invalid
	}
	// The selected paths and bytes define the review. The act of approving it
	// must not change its digest or recursively include the previous review.
	src.TrustExec, src.ExecReview = false, ""
	return protocol.Digest([]any{src, hashes})
}

// A CA bundle or certificate chain must not accidentally include a private key.
func certificatePEM(raw []byte) bool {
	rest := bytes.TrimSpace(raw)
	if len(rest) == 0 {
		return false
	}
	for len(rest) > 0 {
		if !bytes.HasPrefix(rest, []byte("-----BEGIN CERTIFICATE-----")) {
			return false
		}
		block, tail := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return false
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return false
		}
		rest = bytes.TrimSpace(tail)
	}
	return true
}
