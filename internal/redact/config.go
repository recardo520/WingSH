package redact

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"wingsh/internal/privacyconfig"
)

// Bind caches to every compiled rule source and its capture semantics.
var RuleVersion = fmt.Sprintf("wingsh-rules-21-%x", sha256.Sum256([]byte(strings.Join([]string{gitleaksRules, supplementalRules}, "\x00"))))

// Configuration is shared by persistence and detection without importing the engine.
type Config = privacyconfig.Config
type AllowTerm = privacyconfig.AllowTerm

const (
	MaxTermsBytes        = privacyconfig.MaxTermsBytes
	DefaultModelScore    = privacyconfig.DefaultModelScore
	DefaultAliasTTLHours = privacyconfig.DefaultAliasTTLHours
	MinAliasTTLHours     = privacyconfig.MinAliasTTLHours
	MaxAliasTTLHours     = privacyconfig.MaxAliasTTLHours
)

func DefaultConfig() Config              { return privacyconfig.DefaultConfig() }
func Normalize(c Config) (Config, error) { return privacyconfig.Normalize(c) }

type Span struct {
	// Invalid source coordinates require full coverage through syntax filtering.
	failClosed    bool
	NetworkTarget bool
	Start, End    int
	Kind          string
	Score         float32
	RuleID        string
}

// Detectors return UTF-8 byte offsets into the original text, never token offsets.
type Detector interface {
	Version() string
	Detect(context.Context, string) ([]Span, error)
}

// PartialDetector distinguishes an exhausted inference budget from a broken
// model. Only the former may return completed spans with rules for the rest.
type PartialDetector interface {
	DetectPartial(context.Context, string) (ModelDetection, error)
}

type ModelDetection struct {
	Spans   []Span
	Partial bool
}

var placeholder = regexpPlaceholder()

func HasPlaceholder(s string) bool { return placeholder.MatchString(s) || HasAlias(s) }
