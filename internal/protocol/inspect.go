package protocol

import (
	"encoding/json"
	"regexp"
	"time"
)

type InspectResult struct {
	Kind      string    `json:"kind"`
	State     string    `json:"state"`
	SampledAt time.Time `json:"sampled_at"`
	Data      any       `json:"data,omitempty"`
	Message   string    `json:"message,omitempty"`
}

type InspectSpec struct {
	Kind  string `json:"kind"`
	Unit  string `json:"unit,omitempty"`
	Limit int    `json:"limit,omitempty"`
}
type InspectParams struct {
	ConnectionID   string      `json:"connection_id"`
	IdempotencyKey string      `json:"idempotency_key"`
	Spec           InspectSpec `json:"spec"`
}
type RiskFinding struct {
	Level   string `json:"level"`
	Line    uint   `json:"line"`
	Column  uint   `json:"column"`
	Message string `json:"message"`
}

var inspectUnit = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]{0,199}$`)
var InspectKinds = []string{"disk", "memory", "service", "pulse", "processes", "logs", "containers"}

func NormalizeInspect(s InspectSpec) (InspectSpec, error) {
	found := false
	for _, kind := range InspectKinds {
		if s.Kind == kind {
			found = true
		}
	}
	if !found {
		return s, Fail("INVALID_ARGUMENT", "不支持的巡检类型")
	}
	if s.Kind == "service" || s.Kind == "logs" {
		if !inspectUnit.MatchString(s.Unit) {
			return s, Fail("INVALID_ARGUMENT", "服务名称只允许 1–200 位字母、数字、下划线、点、冒号、@ 和连字符，且不能以选项开头")
		}
	} else if s.Unit != "" {
		return s, Fail("INVALID_ARGUMENT", "此巡检不接受服务名称")
	}
	if s.Kind == "logs" || s.Kind == "processes" {
		if s.Limit == 0 {
			s.Limit = 30
		}
		if s.Limit < 1 || s.Limit > 200 {
			return s, Fail("INVALID_ARGUMENT", "巡检条数须为 1–200")
		}
	} else if s.Limit != 0 {
		return s, Fail("INVALID_ARGUMENT", "此巡检不接受条数参数")
	}
	return s, nil
}
func InspectScript(s InspectSpec) (string, error) {
	s, err := NormalizeInspect(s)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(s)
	return string(b), err
}
