package privacymodel

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const downloadAttempts = 3

// Reuse installed model files after verifying their size and SHA256, and publish
// the verified copies to the download cache.
func (m *Manager) reuseInstalled(cache string, a asset) (bool, error) {
	if a.Kind != "file" || !strings.HasPrefix(a.Path, "model/") || !validPath(a.Path) {
		return false, nil
	}
	target := filepath.Join(cache, a.SHA256)
	if _, err := os.Lstat(target); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	entries, err := os.ReadDir(filepath.Dir(m.dir))
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "astrlink-guard-") {
			continue
		}
		root, err := os.OpenRoot(filepath.Join(filepath.Dir(m.dir), entry.Name()))
		if err != nil {
			return false, err
		}
		path := a.Path
		if strings.HasSuffix(entry.Name(), ".downloads") {
			path = a.SHA256
		}
		stat, err := root.Lstat(path)
		if os.IsNotExist(err) {
			root.Close()
			continue
		}
		if err != nil {
			root.Close()
			return false, err
		}
		if !stat.Mode().IsRegular() || stat.Size() != a.Size {
			root.Close()
			continue
		}
		source, err := root.Open(path)
		if err != nil {
			root.Close()
			return false, err
		}
		tmp, err := os.CreateTemp(cache, ".reuse-")
		if err != nil {
			source.Close()
			root.Close()
			return false, err
		}
		hash := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(source, a.Size+1))
		closeSource := source.Close()
		root.Close()
		if copyErr == nil {
			copyErr = tmp.Sync()
		}
		closeTmp := tmp.Close()
		if err = errors.Join(copyErr, closeSource, closeTmp); err != nil {
			os.Remove(tmp.Name())
			return false, err
		}
		if n != a.Size || fmt.Sprintf("%x", hash.Sum(nil)) != a.SHA256 {
			if err = os.Remove(tmp.Name()); err != nil {
				return false, err
			}
			continue
		}
		if err = os.Rename(tmp.Name(), target); err != nil {
			os.Remove(tmp.Name())
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (m *Manager) detail(text string) {
	m.mu.Lock()
	m.status.Detail = text
	m.mu.Unlock()
}

// Only complete, digest-verified files survive a failed install. Every reuse
// checks both size and digest again; cached bytes never bypass integrity checks.
func (m *Manager) cachedDownload(cache string, a asset) (string, error) {
	file := filepath.Join(cache, a.SHA256)
	stat, err := os.Lstat(file)
	if err == nil {
		valid := false
		if stat.Mode().IsRegular() && stat.Size() == a.Size {
			f, err := os.Open(file)
			if err != nil {
				return "", err
			}
			h := sha256.New()
			n, err := io.Copy(h, io.LimitReader(f, a.Size+1))
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				return "", errors.Join(err, closeErr)
			}
			valid = n == a.Size && fmt.Sprintf("%x", h.Sum(nil)) == a.SHA256
		}
		if valid {
			m.mu.Lock()
			m.status.DownloadedBytes += a.Size
			m.mu.Unlock()
			return file, nil
		}
		if err = os.Remove(file); err != nil {
			return "", err
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	tmp, err := os.CreateTemp(cache, ".download-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	err = m.download(a, tmp)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = os.Rename(tmp.Name(), file); err != nil {
		return "", err
	}
	return file, nil
}

type downloadStatusError struct {
	code       int
	retryAfter string
}

func (e *downloadStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

func (m *Manager) download(a asset, dst *os.File) error {
	m.mu.Lock()
	base := m.status.DownloadedBytes
	m.mu.Unlock()
	for attempt := 1; ; attempt++ {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		if err := dst.Truncate(0); err != nil {
			return err
		}
		if _, err := dst.Seek(0, io.SeekStart); err != nil {
			return err
		}
		m.mu.Lock()
		m.status.DownloadedBytes = base
		m.mu.Unlock()
		err := m.downloadOnce(a, dst)
		if err == nil {
			return nil
		}
		delay, retry := downloadRetry(err, attempt, time.Now())
		if !retry || attempt == downloadAttempts || m.ctx.Err() != nil {
			// A response can arrive concurrently with cancellation. Preserve the
			// caller's cancellation rather than reporting the preceding HTTP failure.
			if canceled := m.ctx.Err(); canceled != nil {
				return canceled
			}
			return fmt.Errorf("下载 %s 失败（尝试 %d/%d）：%w", a.Path, attempt, downloadAttempts, err)
		}
		m.detail(fmt.Sprintf("%s：%v；%.0f 秒后重试（%d/%d）", a.Path, err, delay.Seconds(), attempt+1, downloadAttempts))
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-m.ctx.Done():
			timer.Stop()
			return m.ctx.Err()
		}
		m.detail(fmt.Sprintf("下载 %s（尝试 %d/%d）", a.Path, attempt+1, downloadAttempts))
	}
}

func (m *Manager) downloadOnce(a asset, dst *os.File) error {
	req, err := http.NewRequestWithContext(m.ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	response, err := m.client.Do(req)
	if err != nil {
		// Redirect URLs can contain signed credentials. Keep the network cause,
		// never return the URL or an untrusted HTTP response body to the UI.
		for {
			var requestError *url.Error
			if !errors.As(err, &requestError) {
				return err
			}
			err = requestError.Err
		}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &downloadStatusError{response.StatusCode, response.Header.Get("Retry-After")}
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h, progress{m}), io.LimitReader(response.Body, a.Size+1))
	if err != nil {
		return err
	}
	if n < a.Size {
		return io.ErrUnexpectedEOF
	}
	if n != a.Size || fmt.Sprintf("%x", h.Sum(nil)) != a.SHA256 {
		return fmt.Errorf("文件大小或 SHA-256 校验不匹配")
	}
	return dst.Sync()
}

func downloadRetry(err error, attempt int, now time.Time) (time.Duration, bool) {
	delay := time.Duration(attempt) * time.Second
	var status *downloadStatusError
	if errors.As(err, &status) {
		switch status.code {
		case 408, 429, 500, 502, 503, 504:
		default:
			return 0, false
		}
		if seconds, parseErr := strconv.ParseInt(status.retryAfter, 10, 32); parseErr == nil && seconds >= 0 {
			delay = max(delay, time.Duration(seconds)*time.Second)
		} else if date, parseErr := http.ParseTime(status.retryAfter); parseErr == nil {
			delay = max(delay, date.Sub(now))
		}
		// Do not ignore a long server-requested cooldown and hammer upstream.
		return delay, delay <= 2*time.Minute
	}
	var networkError net.Error
	return delay, !errors.Is(err, context.Canceled) && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &networkError))
}
