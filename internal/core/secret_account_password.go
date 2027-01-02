package core

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

// Both fields share one encrypted value, version and authorization policy.
// This type is accepted only through the Desktop provisioning interface.
type SecretAccountPassword struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (value SecretAccountPassword) valid() bool {
	return len(value.Username) > 0 && len(value.Username) <= 1024 && strings.TrimSpace(value.Username) != "" &&
		utf8.ValidString(value.Username) && !strings.ContainsAny(value.Username, "\x00\r\n") &&
		len(value.Password) > 0 && len(value.Password) <= 16384 &&
		utf8.ValidString(value.Password) && !strings.ContainsRune(value.Password, 0)
}

func decodeAccountPassword(raw []byte) (SecretAccountPassword, error) {
	var value SecretAccountPassword
	if protocol.DecodeSecretJSON(raw, &value) != nil || !value.valid() {
		return SecretAccountPassword{}, protocol.Fail("INVALID_ARGUMENT", "请填写有效的账号和密码，账号不超过 1024 字节，密码不超过 16384 字节")
	}
	return value, nil
}

func secretValueLiterals(kind string, raw []byte) ([]string, error) {
	literals := redact.SecretLiterals(raw)
	if kind != "account_password" {
		return literals, nil
	}
	value, err := decodeAccountPassword(raw)
	if err != nil {
		return nil, err
	}
	// Register the individual fields as well as JSON escapes and the Basic
	// header encoding. Matching only the stored JSON would miss client echoes.
	for _, field := range []string{value.Username, value.Password} {
		literals = append(literals, redact.SecretLiterals([]byte(field))...)
		quoted, err := json.Marshal(field)
		if err != nil {
			return nil, err
		}
		literals = append(literals, string(quoted[1:len(quoted)-1]))
		clear(quoted)
	}
	literals = append(literals, base64.StdEncoding.EncodeToString([]byte(value.Username+":"+value.Password)))
	return literals, nil
}
