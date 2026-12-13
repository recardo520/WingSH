// Package update defines the signed release format shared by the publisher and desktop.
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
)

const ManifestName = "wingsh-update.json"
const maxManifest = 128 << 10
const maxPackage = 1 << 30

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)

func validRepository(repo string) bool {
	return repoPattern.MatchString(repo) && !strings.HasSuffix(repo, "/.") && !strings.HasSuffix(repo, "/..")
}

func PublicKey(repo, encoded string) (ed25519.PublicKey, error) {
	if !validRepository(repo) {
		return nil, errors.New("invalid GitHub owner/repository")
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != encoded {
		return nil, errors.New("invalid Ed25519 public key")
	}
	return ed25519.PublicKey(key), nil
}

type Asset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Repository string  `json:"repository"`
	Version    string  `json:"version"`
	Notes      string  `json:"notes"`
	Assets     []Asset `json:"assets"`
}

type envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

// Only names from the packagers are valid. Neither a release nor the webview
// can supply a URL, filesystem path, executable argument or custom extension.
func Names(version, platform, arch string) []string {
	prefix := "WingSH-" + version + "-"
	switch platform + "/" + arch {
	case "darwin/arm64":
		return []string{prefix + "macos-arm64.dmg"}
	case "darwin/amd64":
		return []string{prefix + "macos-x64.dmg"}
	case "windows/amd64":
		return []string{prefix + "windows-x64-Setup.exe"}
	case "linux/amd64", "linux/arm64":
		prefix += "linux-" + arch
		return []string{prefix + ".deb", prefix + ".rpm", prefix + ".AppImage"}
	}
	return nil
}

func (m Manifest) validate(repo string) error {
	v, err := semver.StrictNewVersion(m.Version)
	if err != nil || v.Prerelease() != "" || v.Metadata() != "" || v.String() != m.Version || !validRepository(repo) || repo != m.Repository || len(m.Assets) == 0 || len(m.Notes) > 48<<10 {
		return errors.New("invalid repository, stable version, notes or asset list")
	}
	allowed := map[string]bool{}
	for _, platform := range []string{"darwin", "windows", "linux"} {
		for _, arch := range []string{"arm64", "amd64"} {
			for _, name := range Names(m.Version, platform, arch) {
				allowed[name] = true
			}
		}
	}
	for _, a := range m.Assets {
		digest, err := hex.DecodeString(a.SHA256)
		if !allowed[a.Name] || a.Size <= 0 || a.Size > maxPackage || err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != a.SHA256 {
			return fmt.Errorf("invalid or duplicate release asset: %q", a.Name)
		}
		delete(allowed, a.Name)
	}
	return nil
}

func (m Manifest) Sign(key ed25519.PrivateKey) ([]byte, error) {
	if err := m.validate(m.Repository); err != nil {
		return nil, err
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid signing key")
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	// Sign exact bytes, not a re-serialization of untrusted JSON.
	out, err := json.Marshal(envelope{Payload: data, Signature: ed25519.Sign(key, data)})
	if len(out) > maxManifest {
		return nil, errors.New("signed manifest exceeds size limit")
	}
	return out, err
}

func verify(data []byte, key ed25519.PublicKey, repo, current, platform, arch string) (Manifest, error) {
	var e envelope
	if len(data) > maxManifest || json.Unmarshal(data, &e) != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, e.Payload, e.Signature) {
		return Manifest{}, errors.New("invalid update manifest signature")
	}
	var m Manifest
	if err := json.Unmarshal(e.Payload, &m); err != nil {
		return Manifest{}, err
	}
	if err := m.validate(repo); err != nil {
		return Manifest{}, err
	}
	installed, err := semver.StrictNewVersion(current)
	if err != nil {
		return Manifest{}, err
	}
	v, err := semver.StrictNewVersion(m.Version)
	if err != nil {
		return Manifest{}, err
	}
	if !v.GreaterThan(installed) {
		return Manifest{}, nil
	}
	names := Names(m.Version, platform, arch)
	m.Assets = slices.DeleteFunc(m.Assets, func(a Asset) bool { return !slices.Contains(names, a.Name) })
	return m, nil
}

func Inspect(path string) (Asset, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Asset{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPackage {
		return Asset{}, ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return Asset{}, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return Asset{}, err
	}
	if !os.SameFile(info, opened) {
		return Asset{}, ErrInvalid
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, info.Size()+1))
	if err != nil {
		return Asset{}, err
	}
	if n != info.Size() {
		return Asset{}, ErrInvalid
	}
	return Asset{Name: info.Name(), Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
