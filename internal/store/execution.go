package store

import (
	"encoding/json"
	"errors"
	"strings"

	"wingsh/internal/protocol"
)

const executionEnvelope = "\x00wingsh-execution-v1\n"

// ExecutionRecord is encrypted as a single AEAD envelope in script_cipher.
// Public jobs.body contains only the submitted (possibly aliased) cwd.
type ExecutionRecord struct {
	Script          string             `json:"script"`
	Execution       protocol.Execution `json:"execution"`
	RestoredAliases int                `json:"restored_aliases,omitempty"`
	SourceHostIDs   []string           `json:"source_host_ids,omitempty"`
}

func EncodeExecution(record ExecutionRecord) (string, error) {
	// Environment values may contain restored credentials. They belong only to
	// the active task, even when the rest of the audit envelope is encrypted.
	record.Execution.Env = nil
	b, err := json.Marshal(record)
	return executionEnvelope + string(b), err
}
func (s *Store) ExecutionRecord(id string) (ExecutionRecord, error) {
	raw, err := s.auditBody(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if !strings.HasPrefix(raw, executionEnvelope) {
		return ExecutionRecord{}, errors.New("执行审计记录格式无效")
	}
	var record ExecutionRecord
	err = json.Unmarshal([]byte(strings.TrimPrefix(raw, executionEnvelope)), &record)
	// Audit readers never expose environment values.
	record.Execution.Env = nil
	return record, err
}
func (s *Store) Script(id string) (string, error) {
	record, err := s.ExecutionRecord(id)
	return record.Script, err
}
func (s *Store) InsertJobExecution(j protocol.Job, record ExecutionRecord) (protocol.Job, bool, error) {
	body, err := EncodeExecution(record)
	if err != nil {
		return j, false, err
	}
	return s.insertJob(j, &body)
}
