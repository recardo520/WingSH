package protocol

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only references belong on the CLI wire. Provisioning is desktop-only.
type SecretTarget struct {
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Field string `json:"field,omitempty"`
}
type SecretItem struct {
	Key     string       `json:"key"`
	Type    string       `json:"type"`
	Purpose string       `json:"purpose"`
	Target  SecretTarget `json:"target"`
}
type SecretManifest struct {
	Environment string       `json:"environment"`
	Items       []SecretItem `json:"items"`
}
type SecretParams struct {
	ProvisionPurpose string            `json:"provision_purpose,omitempty"`
	Review           bool              `json:"review,omitempty"`
	RequestID        string            `json:"request_id,omitempty"`
	HostID           string            `json:"host_id"`
	WorkspaceID      string            `json:"workspace_id,omitempty"`
	Environment      string            `json:"environment"`
	IdempotencyKey   string            `json:"idempotency_key,omitempty"`
	Items            []SecretItem      `json:"items,omitempty"`
	ConnectionID     string            `json:"connection_id,omitempty"`
	ConnectRequestID string            `json:"connect_request_id,omitempty"`
	Path             string            `json:"path,omitempty"`
	From             string            `json:"from,omitempty"`
	Fields           map[string]string `json:"fields,omitempty"`
}
type SecretInfo struct {
	Key     string `json:"key"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
	Status  string `json:"status"`
}
type SecretStatus struct {
	Scope         string       `json:"scope,omitempty"`
	TargetGranted *bool        `json:"target_granted,omitempty"`
	HostID        string       `json:"host_id"`
	Environment   string       `json:"environment"`
	RequestID     string       `json:"request_id,omitempty"`
	State         string       `json:"state,omitempty"`
	Items         []SecretInfo `json:"items"`
}

var secretName = regexp.MustCompile("^[A-Z][A-Z0-9_]{0,63}$")
var envName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$")
var envField = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,127}$")

func secretInvalid() error {
	return Fail("INVALID_ARGUMENT", "项目保险库参数无效；请检查环境、键名、类型、用途和使用范围，不接受真实值")
}
func validSecretText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
	}) < 0
}
func validTargetPath(s string) bool {
	return ValidRemoteFile(s) && validSecretText(s) && !strings.Contains(s, "sx-")
}

func SecretFileType(kind string) bool {
	return kind == "file" || kind == "private_key" || kind == "certificate"
}

func validPurpose(purpose string) bool {
	return len(purpose) <= 240 && validSecretText(purpose) && strings.TrimSpace(purpose) != ""
}

func ValidSecretDefinition(environment, key, kind, purpose string) bool {
	return envName.MatchString(environment) && secretName.MatchString(key) && (kind == "text" || kind == "password" || kind == "token" || kind == "api_key" || SecretFileType(kind)) && validPurpose(purpose)
}

func (m SecretManifest) Validate() error {
	return m.validateTargets(len(m.Items) > 0 && m.Items[0].Target != (SecretTarget{}))
}

func (m SecretManifest) validateTargets(remote bool) error {
	if !envName.MatchString(m.Environment) || len(m.Items) == 0 || len(m.Items) > 32 {
		return secretInvalid()
	}
	keys := map[string]bool{}
	fields := map[SecretTarget]bool{}
	kinds := map[string]string{}
	for _, it := range m.Items {
		t := it.Target
		if !ValidSecretDefinition(m.Environment, it.Key, it.Type, it.Purpose) || keys[it.Key] {
			return secretInvalid()
		}
		keys[it.Key] = true
		if !remote {
			if t != (SecretTarget{}) {
				return secretInvalid()
			}
			continue
		}
		if !validTargetPath(t.Path) || fields[t] || kinds[t.Path] != "" && kinds[t.Path] != t.Kind {
			return secretInvalid()
		}
		switch t.Kind {
		case "env":
			if SecretFileType(it.Type) || !envField.MatchString(t.Field) {
				return secretInvalid()
			}
		case "file":
			if t.Field != "" {
				return secretInvalid()
			}
		default:
			return secretInvalid()
		}
		fields[t] = true
		kinds[t.Path] = t.Kind
	}
	return nil
}

func (p SecretParams) Validate(method string) error {
	if method == "secrets.apply" && p.HostID == "" || !envName.MatchString(p.Environment) || p.RequestID != "" && (method != "secrets.list" || len(p.RequestID) > 128 || !validSecretText(p.RequestID)) {
		return secretInvalid()
	}
	if (method != "secrets.list" && p.IdempotencyKey == "") || len(p.IdempotencyKey) > 128 || !validSecretText(p.IdempotencyKey) {
		return secretInvalid()
	}
	if method == "secrets.apply" {
		if p.ProvisionPurpose != "" && (!p.Review || !validPurpose(p.ProvisionPurpose)) {
			return secretInvalid()
		}
		if len(p.Items) != 0 || !validTargetPath(p.Path) || len(p.Fields) > 32 {
			return secretInvalid()
		}
		if p.From != "" {
			if len(p.Fields) != 0 || !secretName.MatchString(p.From) {
				return secretInvalid()
			}
			return nil
		}
		if len(p.Fields) == 0 {
			return secretInvalid()
		}
		for field, key := range p.Fields {
			if !envField.MatchString(field) || !secretName.MatchString(key) {
				return secretInvalid()
			}
		}
		return nil
	}
	if p.ProvisionPurpose != "" || p.Review || p.Path != "" || p.From != "" || len(p.Fields) != 0 || p.ConnectionID != "" || p.ConnectRequestID != "" {
		return secretInvalid()
	}
	if method == "secrets.list" {
		if p.IdempotencyKey == "" && len(p.Items) == 0 {
			return nil
		}
		// A key lookup must validate the same complete manifest as submission.
		if p.RequestID != "" || p.IdempotencyKey == "" {
			return secretInvalid()
		}
	} else if method != "secrets.request" {
		return secretInvalid()
	}
	return (SecretManifest{p.Environment, p.Items}).validateTargets(p.HostID != "")
}

// Reject ambiguous duplicate/case-variant members before decoding. Never
// include a parser excerpt (which could be an accidentally pasted value).
func DecodeSecretJSON(raw []byte, dst any) error {
	if len(raw) > MaxTextFileBytes || !utf8.Valid(raw) {
		return secretInvalid()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var walk func(int) bool
	walk = func(depth int) bool {
		if depth > 6 {
			return false
		}
		tok, e := d.Token()
		if e != nil {
			return false
		}
		if tok != json.Delim('{') && tok != json.Delim('[') {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if tok == json.Delim('{') {
				k, e := d.Token()
				s, ok := k.(string)
				s = strings.ToLower(s)
				if !ok || e != nil || seen[s] {
					return false
				}
				seen[s] = true
			}
			if !walk(depth + 1) {
				return false
			}
		}
		_, e = d.Token()
		return e == nil
	}
	if !walk(0) {
		return secretInvalid()
	}
	if _, err := d.Token(); err != io.EOF {
		return secretInvalid()
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil {
		return secretInvalid()
	}
	return nil
}

// The initial sudo capability is deliberately limited to non-interactive
// service operations. Do not turn this into a general shell interpolator.
var sudoService = regexp.MustCompile("^(?:/usr)?/bin/systemctl (?:start|stop|restart|reload|try-restart) [A-Za-z0-9_][A-Za-z0-9_@.-]{0,199}$")

func ValidateSudo(environment, key, command string) error {
	if !envName.MatchString(environment) || !secretName.MatchString(key) || !sudoService.MatchString(command) || strings.Contains(command, "sx-") {
		return Fail("INVALID_ARGUMENT", "受控 sudo 需要环境、机密键名和完整的 systemctl 服务操作（start、stop、restart、reload、try-restart）")
	}
	return nil
}
