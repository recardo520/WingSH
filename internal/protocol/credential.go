package protocol

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const CredentialUseCapability = "credential-use-v1"

// CredentialUse describes a fixed Desktop-side client operation. Secret
// values are resolved only by the adapter and never belong in this DTO.
type CredentialUse struct {
	Kind        string            `json:"kind"`
	Environment string            `json:"environment"`
	Key         string            `json:"key"`
	URL         string            `json:"url"`
	Auth        string            `json:"auth,omitempty"`
	User        string            `json:"user,omitempty"`
	Method      string            `json:"method,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty"`
	Statement   string            `json:"statement,omitempty"`
	ReadOnly    bool              `json:"read_only,omitempty"`
}

func (p CredentialUse) Validate() error {
	bad := Fail("INVALID_ARGUMENT", "Authentication requires a vault reference, an explicit target and a supported client operation")
	if !envName.MatchString(p.Environment) || !secretName.MatchString(p.Key) || len(p.URL) > 4096 || !utf8.ValidString(p.URL) {
		return bad
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(p.URL, "\x00\r\n") {
		return bad
	}
	if strings.ContainsAny(u.Hostname(), "/\\, \t") {
		return bad
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return bad
		}
	}
	switch p.Kind {
	case "http":
		if u.Scheme != "https" || p.Auth != "bearer" && p.Auth != "basic" || p.Auth == "basic" && (len(p.User) > 1024 || strings.ContainsAny(p.User, ":\r\n\x00")) || p.Auth == "bearer" && p.User != "" || p.Statement != "" || p.ReadOnly || len(p.Body) > 256<<10 {
			return bad
		}
		switch p.Method {
		case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		default:
			return bad
		}
		if len(p.Headers) > 64 {
			return bad
		}
		for key, value := range p.Headers {
			if key == "" || strings.ContainsAny(key+value, "\r\n\x00") || len(value) > 8192 {
				return bad
			}
			switch strings.ToLower(key) {
			case "authorization", "proxy-authorization", "cookie", "host", "connection", "transfer-encoding", "content-length":
				return bad
			}
		}
	case "postgres":
		if u.Scheme != "postgresql" || u.RawQuery != "" || u.Path == "" || u.Path == "/" || len(p.User) > 1024 || strings.ContainsAny(p.User, "\r\n\x00") || p.Auth != "" || p.Method != "" || len(p.Headers) != 0 || p.Body != "" || len(p.Statement) == 0 || len(p.Statement) > 64<<10 || strings.ContainsRune(p.Statement, 0) {
			return bad
		}
	default:
		return bad
	}
	return nil
}

func (p CredentialUse) Display() string {
	b, _ := json.Marshal(struct {
		Route     string        `json:"route"`
		Operation CredentialUse `json:"operation"`
	}{"desktop", p})
	return string(b)
}
