package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const repository = "example/WingSH"
const version = "1.10.0"

func release(t *testing.T) (ed25519.PrivateKey, Manifest, []byte) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pkg := bytes.Repeat([]byte("package"), 10000)
	sum := sha256.Sum256(pkg)
	m := Manifest{Repository: repository, Version: version, Notes: "安全更新"}
	for _, platform := range []string{"darwin", "windows", "linux"} {
		for _, arch := range []string{"arm64", "amd64"} {
			for _, name := range Names(version, platform, arch) {
				m.Assets = append(m.Assets, Asset{name, int64(len(pkg)), hex.EncodeToString(sum[:])})
			}
		}
	}
	return key, m, pkg
}

func TestSignedManifest(t *testing.T) {
	key, m, _ := release(t)
	pub := key.Public().(ed25519.PublicKey)
	data, err := m.Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		platform, arch, want string
		count                int
	}{
		{"darwin", "arm64", "macos-arm64.dmg", 1}, {"darwin", "amd64", "macos-x64.dmg", 1}, {"windows", "amd64", "windows-x64-Setup.exe", 1}, {"linux", "amd64", "linux-amd64.deb", 3}, {"windows", "arm64", "", 0},
	} {
		got, err := verify(data, pub, repository, "1.9.9", tc.platform, tc.arch)
		if err != nil || got.Version != version || len(got.Assets) != tc.count || tc.count > 0 && !strings.HasSuffix(got.Assets[0].Name, tc.want) {
			t.Fatalf("%+v: %v %v", tc, got, err)
		}
	}
	for _, current := range []string{version, "2.0.0"} {
		got, err := verify(data, pub, repository, current, "darwin", "arm64")
		if err != nil || got.Version != "" {
			t.Fatal("offered a downgrade or same version", got, err)
		}
	}
	other, _, _ := release(t)
	if _, err = verify(data, other.Public().(ed25519.PublicKey), repository, "1.0.0", "linux", "amd64"); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err = verify(data, pub, "example/fork", "1.0.0", "linux", "amd64"); err == nil {
		t.Fatal("wrong repository accepted")
	}
	var env envelope
	if err = json.Unmarshal(data, &env); err != nil {
		t.Fatal(err)
	}
	env.Payload = bytes.Replace(env.Payload, []byte(version), []byte("9.99.0"), 1)
	damaged, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = verify(damaged, pub, repository, "1.0.0", "linux", "amd64"); err == nil {
		t.Fatal("tampered payload accepted")
	}
	for _, bad := range []string{"../x", "example/..", "x/y?ref=z", "x/y -X flag", "https://github.com/a/b"} {
		if _, err := PublicKey(bad, base64.StdEncoding.EncodeToString(pub)); err == nil {
			t.Fatal("unsafe repository", bad)
		}
	}
	for _, v := range []string{"1.0.0-beta", "1.0.0+test", "01.0.0", "v1.0.0"} {
		bad := m
		bad.Version = v
		bad.Assets = []Asset{m.Assets[0]}
		bad.Assets[0].Name = Names(v, "darwin", "arm64")[0]
		if _, err = bad.Sign(key); err == nil {
			t.Fatal("invalid version accepted", v)
		}
	}
	for _, name := range []string{"../" + m.Assets[0].Name, "/tmp/attack", "https://evil.invalid/test", m.Assets[1].Name} {
		bad := m
		bad.Assets = append([]Asset(nil), m.Assets...)
		bad.Assets[0].Name = name
		if _, err = bad.Sign(key); err == nil {
			t.Fatal("unsafe or duplicate package", name)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckDownloadAndCache(t *testing.T) {
	key, m, pkg := release(t)
	data, err := m.Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "updates")
	c, err := New(repository, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), "1.0.0", dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err = c.Check(ctx, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	names := Names(version, runtime.GOOS, runtime.GOARCH)
	if len(names) == 0 {
		t.Skip("unsupported platform")
	}
	var body []byte
	base := "https://github.com/" + repository + "/releases/"
	calls := 0
	c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		b := body
		switch r.URL.String() {
		case base + "latest/download/wingsh-update.json":
			b = data
		case base + "download/v" + version + "/" + names[0]:
		default:
			t.Fatal("unexpected request", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: -1}, nil
	})
	for _, cached := range []bool{false, true} {
		got, err := c.Check(ctx, cached)
		if err != nil || len(got.Assets) == 0 || got.Assets[0].Name != names[0] {
			t.Fatal(got, err)
		}
		m = got
	}
	if calls != 1 {
		t.Fatal("cached check used network")
	}
	a := m.Assets[0]
	for _, body = range [][]byte{pkg[:len(pkg)-1], append(bytes.Clone(pkg), 1), make([]byte, len(pkg))} {
		if err = c.Download(ctx, version, a, nil); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid download", err)
		}
	}
	body = pkg
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	if err = c.Download(request, version, a, func(int64) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != ManifestName {
		t.Fatal("failed downloads left files", entries, err)
	}
	if err = c.Download(ctx, version, a, nil); err != nil {
		t.Fatal(err)
	}
	path, err := c.VerifiedPath(a)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.VerifiedPath(a); !errors.Is(err, ErrInvalid) {
		t.Fatal("tampered installer accepted")
	}
	if err = c.Download(ctx, version, a, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = c.VerifiedPath(a); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ManifestName), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Check(ctx, true); !errors.Is(err, ErrInvalid) {
		t.Fatal("tampered cache accepted")
	}
}

func TestRestrictRedirects(t *testing.T) {
	for _, url := range []string{"https://release-assets.githubusercontent.com/a", "https://github.com/a", "http://github.com/a", "https://github.com.evil.invalid/a", "https://user@github.com/a", "https://localhost/"} {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if (checkRedirect(req, nil) == nil) != (url == "https://release-assets.githubusercontent.com/a" || url == "https://github.com/a") {
			t.Fatal(url)
		}
	}
}

func TestOfficialMirror(t *testing.T) {
	key, m, pkg := release(t)
	m.Repository = "recardo520/WingSH"
	signed, err := m.Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	c, err := New(m.Repository, pub, "1.0.0", filepath.Join(t.TempDir(), "updates"))
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://github.com/" + m.Repository + "/releases/"
	a := m.Assets[0]
	path := "download/v" + m.Version + "/" + a.Name
	ctx := t.Context()
	for _, mode := range []string{"hit", "offline", "quota", "tampered", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			attempt, cancel := context.WithCancel(ctx)
			defer cancel()
			var requests []string
			c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
				url := r.URL.String()
				requests = append(requests, url)
				data, status := pkg, 200
				switch url {
				case mirror + "latest/download/" + ManifestName:
					data = signed
				case mirror + path:
					switch mode {
					case "offline":
						return nil, errors.New("unreachable")
					case "quota":
						status = 429
					case "tampered":
						data = make([]byte, len(pkg))
					case "cancel":
						cancel()
						return nil, context.Canceled
					}
				case origin + path:
				default:
					t.Fatal("unexpected URL", url)
				}
				return &http.Response{StatusCode: status, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}, nil
			})
			got, err := c.Check(attempt, false)
			if err != nil || got.Version != m.Version {
				t.Fatal(got, err)
			}
			err = c.Download(attempt, m.Version, a, nil)
			want := []string{mirror + "latest/download/" + ManifestName, mirror + path}
			var wantErr error
			switch mode {
			case "offline", "quota":
				want = append(want, origin+path)
			case "tampered":
				wantErr = ErrInvalid
			case "cancel":
				wantErr = context.Canceled
			}
			if !errors.Is(err, wantErr) || strings.Join(requests, " ") != strings.Join(want, " ") {
				t.Fatalf("requests %v, err %v", requests, err)
			}
		})
	}
}
