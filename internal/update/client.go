package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"wingsh/internal/platform"
)

var ErrInvalid = errors.New("invalid signed update manifest or package")

// Source and trust anchor come from the build, never from the WebView or IPC.
type Client struct {
	repo, current, dir string
	key                ed25519.PublicKey
	http               *http.Client
}

func New(repo, publicKey, current, dir string) (*Client, error) {
	key, err := PublicKey(repo, publicKey)
	if err != nil {
		return nil, err
	}
	return &Client{repo: repo, key: key, current: current, dir: dir, http: &http.Client{CheckRedirect: checkRedirect}}, nil
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) < 6 && req.URL.Scheme == "https" && req.URL.User == nil {
		switch req.URL.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
			return nil
		}
	}
	return errors.New("untrusted release redirect")
}

const mirror = "https://wingsh-downloads.recardox.workers.dev/"

type mirrorBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *mirrorBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func (c *Client) get(ctx context.Context, path string, maxSize int64) (io.ReadCloser, error) {
	origin := "https://github.com/" + c.repo + "/releases/" + path
	if c.repo != "recardo520/WingSH" {
		return c.request(ctx, origin, maxSize)
	}
	// Limit the wait for mirror headers, not the time to stream a large installer.
	attempt, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(6*time.Second, cancel)
	body, err := c.request(attempt, mirror+path, maxSize)
	timedOut := !timer.Stop()
	if !timedOut && err == nil {
		return &mirrorBody{body, cancel}, nil
	}
	cancel()
	if body != nil {
		body.Close()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, ErrInvalid) {
		return nil, err
	}
	if timedOut {
		err = fmt.Errorf("mirror: %w", context.DeadlineExceeded)
	}
	direct, directErr := c.request(ctx, origin, maxSize)
	if directErr != nil {
		return nil, errors.Join(err, directErr)
	}
	return direct, nil
}

func (c *Client) request(ctx context.Context, url string, maxSize int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WingSH-Updater")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s request failed", req.URL.Host)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s HTTP %d", req.URL.Host, resp.StatusCode)
	}
	if resp.ContentLength > maxSize {
		resp.Body.Close()
		return nil, ErrInvalid
	}
	return resp.Body, nil
}

func (c *Client) ensureDir() error {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(c.dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrInvalid
	}
	if runtime.GOOS == "windows" {
		return platform.RestrictPrivatePath(c.dir, true)
	}
	if info.Mode().Perm()&0077 != 0 {
		return &os.PathError{Op: "unsafe permissions", Path: c.dir, Err: os.ErrPermission}
	}
	return nil
}

// Cache only the signed envelope; a restart never turns unsigned disk state
// into permission to download or run a file.
func (c *Client) Check(ctx context.Context, cached bool) (Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.ensureDir(); err != nil {
		return Manifest{}, err
	}
	name := filepath.Join(c.dir, ManifestName)
	var body io.ReadCloser
	var err error
	if cached {
		info, e := os.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			return Manifest{}, os.ErrNotExist
		}
		if e != nil {
			return Manifest{}, e
		}
		if !info.Mode().IsRegular() {
			return Manifest{}, ErrInvalid
		}
		body, err = os.Open(name)
	} else {
		body, err = c.get(ctx, "latest/download/"+ManifestName, maxManifest)
	}
	if err != nil {
		return Manifest{}, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxManifest+1))
	if err != nil {
		return Manifest{}, err
	}
	m, err := verify(data, c.key, c.repo, c.current, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if !cached {
		f, err := os.CreateTemp(c.dir, ".manifest-*")
		if err != nil {
			return Manifest{}, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			return Manifest{}, err
		}
		if err = os.Rename(f.Name(), name); err != nil {
			return Manifest{}, err
		}
	}
	return m, nil
}

func (c *Client) VerifiedPath(asset Asset) (string, error) {
	if err := c.ensureDir(); err != nil {
		return "", err
	}
	if !filepath.IsLocal(asset.Name) || filepath.Base(asset.Name) != asset.Name || asset.Name == "." {
		return "", ErrInvalid
	}
	path := filepath.Join(c.dir, asset.Name)
	got, err := Inspect(path)
	if err != nil {
		return "", err
	}
	if got != asset {
		return "", ErrInvalid
	}
	return path, nil
}

func (c *Client) Download(ctx context.Context, version string, asset Asset, progress func(int64)) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	if err = c.ensureDir(); err != nil {
		return err
	}
	if err = (Manifest{Repository: c.repo, Version: version, Assets: []Asset{asset}}).validate(c.repo); err != nil {
		return err
	}
	body, err := c.get(ctx, "download/v"+version+"/"+asset.Name, asset.Size)
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.CreateTemp(c.dir, ".download-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h, &progressWriter{report: progress}), io.LimitReader(body, asset.Size+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if n != asset.Size || hex.EncodeToString(h.Sum(nil)) != asset.SHA256 {
		return ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(c.dir, asset.Name))
}

type progressWriter struct {
	report func(int64)
	total  int64
	last   time.Time
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.total += int64(len(p))
	if w.report != nil && time.Since(w.last) >= 150*time.Millisecond {
		w.report(w.total)
		w.last = time.Now()
	}
	return len(p), nil
}
