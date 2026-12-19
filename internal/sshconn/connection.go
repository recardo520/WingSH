package sshconn

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
)

// Probe is fixed application code. Remote values are data, never shell source.
const probe = `printf '%s\000' "$HOME"; id -un; uname -sm; if locale -a 2>/dev/null; then printf '\nSSH DESK_LOCALE=ok\n'; else printf '\nSSH DESK_LOCALE=failed\n'; fi`

type TrustError struct {
	HostID      string
	Key         string
	Fingerprint string
	Changed     bool
	TypeChanged bool
}

func (e *TrustError) Error() string {
	if e.TypeChanged {
		return "服务器提供另一类型的未信任主机密钥，必须在桌面核对并确认"
	}
	if e.Changed {
		return "主机密钥已变化，必须在桌面确认"
	}
	return "首次主机密钥必须在桌面确认"
}

type Connection struct {
	fileReadMu  sync.Mutex
	fileReads   map[string]cachedFile
	jump        *ssh.Client
	poolMu      sync.Mutex
	pool        *channelPool
	ProbeNotice string

	Host                         protocol.Host
	Client                       *ssh.Client
	Home, User, Platform, Locale string
	once                         sync.Once
	done                         chan struct{}
}

func handshake(ctx context.Context, h protocol.Host, options AuthOptions, raw net.Conn) (*ssh.Client, error) {
	methods, cleanup, err := authentication(ctx, h, options)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var candidate *TrustError
	config := &ssh.ClientConfig{User: h.User, Auth: methods, Timeout: 15 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			encoded := base64.StdEncoding.EncodeToString(key.Marshal())
			if h.TrustedKey != "" && encoded == h.TrustedKey {
				return nil
			}
			candidate = &TrustError{HostID: h.ID, Key: encoded, Fingerprint: ssh.FingerprintSHA256(key), Changed: h.TrustedKey != ""}
			if b, e := base64.StdEncoding.DecodeString(h.TrustedKey); e == nil {
				if previous, e := ssh.ParsePublicKey(b); e == nil {
					candidate.TypeChanged = previous.Type() != key.Type()
				}
			}
			return candidate
		}}
	if h.TrustedKey != "" {
		if b, e := base64.StdEncoding.DecodeString(h.TrustedKey); e == nil {
			if key, e := ssh.ParsePublicKey(b); e == nil {
				config.HostKeyAlgorithms = []string{key.Type()}
				if key.Type() == ssh.KeyAlgoRSA {
					config.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
				}
			}
		}
	}
	// Prefer the pinned type, while allowing the callback to report a new
	// type for explicit GUI trust review. No untrusted key authenticates.
	if h.TrustedKey != "" {
		for _, algorithm := range ssh.SupportedAlgorithms().HostKeys {
			found := false
			for _, preferred := range config.HostKeyAlgorithms {
				if preferred == algorithm {
					found = true
					break
				}
			}
			if !found {
				config.HostKeyAlgorithms = append(config.HostKeyAlgorithms, algorithm)
			}
		}
	}
	address := net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	conn, chans, reqs, err := ssh.NewClientConn(raw, address, config)
	if err != nil {
		if candidate != nil {
			return nil, candidate
		}
		if IsAuthenticationError(err) {
			return nil, &AuthenticationError{h.ID, err}
		}
		return nil, err
	}
	if ctx.Err() != nil {
		conn.Close()
		return nil, ctx.Err()
	}
	return ssh.NewClient(conn, chans, reqs), nil
}

func DialWithOptions(ctx context.Context, h protocol.Host, options AuthOptions) (*Connection, error) {
	address := net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
	var raw net.Conn
	var jump *ssh.Client
	var err error
	switch {
	case h.ProxyVersion != "" || options.Proxy != nil || h.ProxyTrusted:
		if !strings.HasPrefix(h.ProxyVersion, "proxy1_") || options.Proxy == nil || h.JumpHostID != "" || options.Jump != nil {
			return nil, errors.New("缺少已确认的代理配置，已停止连接")
		}
		raw, err = options.Proxy.start(ctx, h)
	case options.Jump != nil:
		if options.Jump.Host.ProxyVersion != "" || options.Jump.Host.ProxyTrusted {
			return nil, errors.New("代理主机不能用作跳板机")
		}
		raw, jump, err = rawThroughJump(ctx, options.Jump, address)
	default:
		raw, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Minute)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	handshakeCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	client, err := handshake(handshakeCtx, h, options, raw)
	if err != nil {
		raw.Close()
		if jump != nil {
			jump.Close()
		}
		return nil, err
	}
	c := &Connection{Host: h, Client: client, jump: jump, done: make(chan struct{})}
	b, err := c.Fixed(ctx, "/bin/sh -c "+Quote(probe), 128<<10)
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("固定连接探测失败: %w", err)
	}
	parts := bytes.SplitN(b, []byte{0}, 2)
	if len(parts) != 2 {
		c.Close()
		return nil, errors.New("连接探测格式无效")
	}
	c.Home = string(parts[0])
	lines := strings.Split(strings.TrimSpace(string(parts[1])), "\n")
	if len(lines) < 2 || !validPath(c.Home) {
		c.Close()
		return nil, errors.New("远端 HOME/身份/平台探测失败")
	}
	c.User = strings.TrimSpace(lines[0])
	switch strings.TrimSpace(lines[1]) {
	case "Linux x86_64":
		c.Platform = "linux/amd64"
	case "Linux aarch64", "Linux arm64":
		c.Platform = "linux/arm64"
	case "Darwin x86_64":
		c.Platform = "darwin/amd64"
	case "Darwin arm64":
		c.Platform = "darwin/arm64"
	default:
		c.Platform = "unsupported"
	}
	if lines[len(lines)-1] == "SSH DESK_LOCALE=failed" {
		c.ProbeNotice = "locale -a 探测失败，未自动设置 LANG；请在任务环境中显式指定"
	}
	for _, locale := range lines[2:] {
		if locale == "C.UTF-8" || locale == "C.utf8" {
			c.Locale = locale
			break
		}
	}
	if c.Locale == "" && c.ProbeNotice == "" {
		c.ProbeNotice = "远端未提供 C.UTF-8，未自动设置 LANG"
	}
	go c.keepalive()
	return c, nil
}
func validPath(p string) bool {
	return path.IsAbs(p) && len(p) < 2048 && !strings.ContainsAny(p, "\x00\r\n")
}
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func (c *Connection) Close() {
	c.once.Do(func() {
		close(c.done)
		c.fileReadMu.Lock()
		clear(c.fileReads)
		c.fileReadMu.Unlock()
		c.Client.Close()
		if c.jump != nil {
			c.jump.Close()
		}
	})
}
func (c *Connection) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}
func (c *Connection) keepalive() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			completed := make(chan error, 1)
			go func() { _, _, e := c.Client.SendRequest("keepalive@openssh.com", true, nil); completed <- e }()
			select {
			case e := <-completed:
				if e != nil {
					c.Close()
					return
				}
			case <-time.After(10 * time.Second):
				c.Close()
				return
			case <-c.done:
				return
			}
		}
	}
}
func (c *Connection) Session(ctx context.Context) (*ssh.Session, func(), error) {
	return c.openSession(ctx, false)
}

func (c *Connection) ControlSession(ctx context.Context) (*ssh.Session, func(), error) {
	return c.openSession(ctx, true)
}

func (c *Connection) openSession(ctx context.Context, control bool) (*ssh.Session, func(), error) {
	var releaseSlot func()
	var err error
	if control {
		releaseSlot, err = c.channelPool().acquireControl(ctx, c.done)
	} else {
		releaseSlot, err = c.channelPool().acquire(ctx, c.done)
	}
	if err != nil {
		return nil, nil, err
	}
	type opened struct {
		s *ssh.Session
		e error
	}
	done := make(chan opened, 1)
	go func() { s, e := c.Client.NewSession(); done <- opened{s, e} }()
	var got opened
	select {
	case got = <-done:
	case <-ctx.Done():
		// Keep this slot reserved until the late open reply is reaped, without
		// disconnecting unrelated tasks on the same transport.
		go func() {
			late := <-done
			if late.s != nil {
				late.s.Close()
			}
			releaseSlot()
		}()
		return nil, nil, ctx.Err()
	}
	if got.e != nil {
		releaseSlot()
		return nil, nil, protocol.Fail("SSH_CHANNEL_OPEN_REJECTED", got.e.Error())
	}
	var once sync.Once
	release := func() { once.Do(func() { got.s.Close(); releaseSlot() }) }
	return got.s, release, nil
}

type limitBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		return 0, errors.New("远端响应超出上限")
	}
	return b.Buffer.Write(p)
}
func (c *Connection) Fixed(ctx context.Context, command string, max int) ([]byte, error) {
	return c.fixedInput(ctx, command, nil, max)
}

func (c *Connection) fixedInput(ctx context.Context, command string, input []byte, max int) ([]byte, error) {
	session, release, err := c.Session(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	out := &limitBuffer{max: max}
	stderr := &limitBuffer{max: 4096}
	session.Stdin = bytes.NewReader(input)
	session.Stdout = out
	session.Stderr = stderr
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		session.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, stderr.String())
	}
	return out.Bytes(), nil
}

func isSFTPTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, sftp.ErrSSHFxNoConnection) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	code := sftpErrorCode(err)
	return code == 6 || code == 7
}
func isMissing(err error) bool { return os.IsNotExist(err) || sftpErrorCode(err) == 2 }
func sftpErrorCode(err error) uint32 {
	var e *sftp.StatusError
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

// x/crypto/ssh wraps client authentication rejection without an exported type.
func IsAuthenticationError(err error) bool {
	var rejected *AuthenticationError
	return errors.As(err, &rejected) || err != nil && strings.Contains(err.Error(), "ssh: unable to authenticate,")
}
