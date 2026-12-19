package sshconn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"wingsh/internal/protocol"
)

// ProxyProgram is never serialized. A review covers the resolved executable,
// original template, argument boundaries, and the exact SSH endpoint.
type ProxyProgram struct {
	Path            string
	Args            []string
	Review          string
	template, alias string
}

func InspectProxy(h protocol.Host, template, alias string, argv []string) (*ProxyProgram, error) {
	if len(argv) == 0 {
		return nil, errors.New("缺少代理程序")
	}
	path, err := resolveProxy(argv[0])
	if err != nil {
		return nil, err
	}
	bad := errors.New("代理程序必须是可执行的普通文件（最大 512 MiB）")
	if !filepath.IsAbs(path) {
		return nil, bad
	}
	info, err := os.Stat(path)
	const limit = 512 << 20
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || !executable(info) {
		return nil, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, limit+1))
	if err != nil || n != info.Size() {
		return nil, bad
	}
	digest, err := protocol.Digest([]any{h.Address, h.Port, h.User, template, alias, path, argv[1:], hex.EncodeToString(hash.Sum(nil))})
	if err != nil {
		return nil, err
	}
	return &ProxyProgram{Path: path, Args: argv[1:], Review: digest, template: template, alias: alias}, nil
}

func (p *ProxyProgram) start(ctx context.Context, h protocol.Host) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	current, err := InspectProxy(h, p.template, p.alias, append([]string{p.Path}, p.Args...))
	if err != nil || current.Review != p.Review {
		return nil, errors.New("代理程序已变化，请在主机设置中重新确认")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return startProxy(current)
}

type proxyStream struct {
	net.Conn
	once sync.Once
	stop func()
}

func (s *proxyStream) Close() error {
	var err error
	s.once.Do(func() { err = s.Conn.Close(); s.stop() })
	return err
}

func findProxy(name, searchPath string) (string, error) {
	if filepath.IsAbs(name) {
		return canonicalProxy(name)
	}
	if !strings.ContainsAny(name, "/\\") && !strings.HasPrefix(name, ".") {
		for _, dir := range filepath.SplitList(searchPath) {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && executable(info) {
				return canonicalProxy(path)
			}
		}
	}
	return "", errors.New("未找到代理程序，请使用绝对路径")
}

func canonicalProxy(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("未找到代理程序，请使用绝对路径")
	}
	return resolved, nil
}
