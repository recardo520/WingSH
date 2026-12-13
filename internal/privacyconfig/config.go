package privacyconfig

import (
	"math"
	"strings"
	"unicode/utf8"
	"wingsh/internal/protocol"
)

const MaxTermsBytes = 64 << 10

type Config struct {
	Mode          string      `json:"mode"`
	Secrets       bool        `json:"redact_secrets"`
	Network       bool        `json:"redact_network"`
	PII           bool        `json:"redact_pii"`
	ModelScore    float32     `json:"model_score"`
	AliasTTLHours int         `json:"alias_ttl_hours"`
	HideHostMeta  bool        `json:"hide_host_meta"`
	CustomTerms   []string    `json:"custom_terms"`
	AllowTerms    []AllowTerm `json:"allow_terms"`
	Revision      int64       `json:"revision"`
}

// Exceptions apply only to inferred PII/network values, never credentials,
// explicitly configured terms, or metadata hidden by the host policy.
type AllowTerm struct {
	Value    string `json:"value"`
	Category string `json:"category"`
	HostID   string `json:"host_id,omitempty"`
}

const (
	DefaultModelScore    float32 = 0.8
	DefaultAliasTTLHours         = 12
	MinAliasTTLHours             = 1
	MaxAliasTTLHours             = 168
)

func DefaultConfig() Config {
	return Config{Mode: "off", Secrets: true, Network: true, PII: true, ModelScore: DefaultModelScore, AliasTTLHours: DefaultAliasTTLHours, CustomTerms: []string{}, AllowTerms: []AllowTerm{}}
}
func (c Config) Enabled() bool { return c.Mode != "" && c.Mode != "off" }

func Normalize(c Config) (Config, error) {
	if c.Mode == "" {
		c.Mode = "off"
	}
	if c.Mode != "off" && c.Mode != "rules" && c.Mode != "rules+model" {
		return c, protocol.Fail("INVALID_ARGUMENT", "隐私模式必须为 off、rules 或 rules+model")
	}
	terms, seen, size := []string{}, map[string]bool{}, 0
	for _, s := range c.CustomTerms {
		if s == "" || seen[s] {
			continue
		}
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) || len(s) > 256 {
			return c, protocol.Fail("INVALID_ARGUMENT", "每条敏感词须为有效 UTF-8，最多 256 字节且不能含 NUL")
		}
		size += len(s)
		if size > MaxTermsBytes || len(terms) >= 1000 {
			return c, protocol.Fail("INVALID_ARGUMENT", "敏感词表最多 1000 条、64 KiB")
		}
		seen[s] = true
		terms = append(terms, s)
	}
	c.CustomTerms = terms
	if c.ModelScore == 0 {
		c.ModelScore = DefaultModelScore
	}
	if math.IsNaN(float64(c.ModelScore)) || math.IsInf(float64(c.ModelScore), 0) || c.ModelScore < 0.5 || c.ModelScore > 1 {
		return c, protocol.Fail("INVALID_ARGUMENT", "模型置信度阈值须在 50%–100% 之间，默认 80%")
	}
	if c.AliasTTLHours == 0 {
		c.AliasTTLHours = DefaultAliasTTLHours
	}
	if c.AliasTTLHours < MinAliasTTLHours || c.AliasTTLHours > MaxAliasTTLHours {
		return c, protocol.Fail("INVALID_ARGUMENT", "代号过期时长须在 1–168 小时之间，默认 12 小时")
	}
	allow, used := []AllowTerm{}, map[AllowTerm]bool{}
	size = 0
	for _, term := range c.AllowTerms {
		if term.Value == "" || len(term.Value) > 256 || !utf8.ValidString(term.Value) || strings.ContainsRune(term.Value, 0) || (term.Category != "pii" && term.Category != "network") {
			return c, protocol.Fail("INVALID_ARGUMENT", "例外须为有效精确值（最多 256 字节），类别仅限 pii 或 network")
		}
		if used[term] {
			continue
		}
		used[term] = true
		size += len(term.Value) + len(term.HostID)
		if len(allow) >= 500 || size > MaxTermsBytes {
			return c, protocol.Fail("INVALID_ARGUMENT", "例外最多 500 条、64 KiB")
		}
		allow = append(allow, term)
	}
	c.AllowTerms = allow
	return c, nil
}
