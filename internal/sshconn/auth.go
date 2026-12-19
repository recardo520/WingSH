package sshconn

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"wingsh/internal/protocol"
)

type AuthenticationError struct {
	HostID string
	Err    error
}

func (e *AuthenticationError) Error() string { return e.Err.Error() }
func (e *AuthenticationError) Unwrap() error { return e.Err }

// Secrets and challenge answers are session-only and never serialized into Host.
type AuthOptions struct {
	Proxy      *ProxyProgram
	Password   string
	Passphrase string
	PrivateKey []byte
	Challenge  ssh.KeyboardInteractiveChallenge
	Jump       *JumpConfig
}
type JumpConfig struct {
	Host protocol.Host
	Auth AuthOptions
}
type AgentKey struct {
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"public_key"`
	Comment     string `json:"comment"`
}

func ListAgentKeys(ctx context.Context, socket string) ([]AgentKey, error) {
	c, err := dialAgent(ctx, socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return nil, err
	}
	keys, err := agent.NewClient(c).List()
	if err != nil {
		return nil, err
	}
	if len(keys) > 256 {
		return nil, errors.New("agent 返回的公钥数量超过 256")
	}
	result := make([]AgentKey, 0, len(keys))
	for _, key := range keys {
		result = append(result, AgentKey{ssh.FingerprintSHA256(key), string(ssh.MarshalAuthorizedKey(key)), key.Comment})
	}
	return result, nil
}

func authentication(ctx context.Context, h protocol.Host, options AuthOptions) ([]ssh.AuthMethod, func(), error) {
	noop := func() {}
	switch h.AuthMethod {
	case "", "password":
		return []ssh.AuthMethod{ssh.Password(options.Password)}, noop, nil
	case "keyboard_interactive":
		if options.Challenge == nil {
			return nil, noop, protocol.Fail("AUTH_USER_ACTION_REQUIRED", "MFA 需要桌面交互")
		}
		return []ssh.AuthMethod{ssh.KeyboardInteractive(options.Challenge)}, noop, nil
	case "private_key":
		var data []byte
		var err error
		if len(options.PrivateKey) > 0 {
			if len(options.PrivateKey) > 1<<20 {
				return nil, noop, errors.New("私钥超过 1 MiB")
			}
			data = append([]byte(nil), options.PrivateKey...)
		} else if h.PrivateKeyPath != "" {
			f, err := os.Open(h.PrivateKeyPath)
			if err != nil {
				return nil, noop, err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return nil, noop, err
			}
			if !info.Mode().IsRegular() || info.Size() > 1<<20 {
				return nil, noop, protocol.Fail("INVALID_ARGUMENT", "私钥必须是不超过 1 MiB 的普通文件")
			}
			data, err = io.ReadAll(io.LimitReader(f, (1<<20)+1))
			if err != nil {
				return nil, noop, err
			}
			if len(data) > 1<<20 {
				return nil, noop, errors.New("私钥超过 1 MiB")
			}
		} else {
			prompt := protocol.Fail("AUTH_USER_ACTION_REQUIRED", "请先在主机配置中导入或粘贴私钥")
			prompt.Details["reason"] = "missing_key"
			return nil, noop, &AuthenticationError{HostID: h.ID, Err: prompt}
		}
		var signer ssh.Signer
		if options.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(options.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(data)
		}
		clear(data)
		if err != nil {
			if errors.Is(err, x509.IncorrectPasswordError) {
				return nil, noop, &AuthenticationError{HostID: h.ID, Err: protocol.Fail("AUTH_USER_ACTION_REQUIRED", "私钥口令错误，请在桌面重新输入")}
			}
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				prompt := protocol.Fail("AUTH_USER_ACTION_REQUIRED", "请在桌面输入私钥口令后重连")
				prompt.Details["reason"] = "missing"
				return nil, noop, &AuthenticationError{HostID: h.ID, Err: prompt}
			}
			return nil, noop, fmt.Errorf("私钥解析失败: %w", err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, noop, nil
	case "agent":
		if h.AgentFingerprint == "" {
			return nil, noop, protocol.Fail("AUTH_USER_ACTION_REQUIRED", "请先在桌面选择 agent 公钥")
		}
		c, err := dialAgent(ctx, h.AgentSocket)
		if err != nil {
			return nil, noop, err
		}
		stop := context.AfterFunc(ctx, func() { c.Close() })
		cleanup := func() { stop(); c.Close() }
		if err = c.SetDeadline(time.Now().Add(2 * time.Minute)); err != nil {
			cleanup()
			return nil, noop, err
		}
		signers, err := agent.NewClient(c).Signers()
		if err != nil {
			cleanup()
			return nil, noop, err
		}
		for _, signer := range signers {
			if ssh.FingerprintSHA256(signer.PublicKey()) == h.AgentFingerprint {
				return []ssh.AuthMethod{ssh.PublicKeys(signer)}, cleanup, nil
			}
		}
		cleanup()
		return nil, noop, protocol.Fail("AUTH_USER_ACTION_REQUIRED", "选定的 agent 公钥不存在或 agent 已锁定")
	default:
		return nil, noop, protocol.Fail("INVALID_ARGUMENT", "不支持的认证方式")
	}
}

func rawThroughJump(ctx context.Context, jump *JumpConfig, target string) (net.Conn, *ssh.Client, error) {
	address := net.JoinHostPort(jump.Host.Address, fmt.Sprint(jump.Host.Port))
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, nil, err
	}
	client, err := handshake(ctx, jump.Host, jump.Auth, raw)
	if err != nil {
		raw.Close()
		return nil, nil, err
	}
	// Only this configured target is reachable through this private jump client.
	forward, err := client.DialContext(ctx, "tcp", target)
	if err != nil {
		client.Close()
		return nil, nil, err
	}
	return forward, client, nil
}
