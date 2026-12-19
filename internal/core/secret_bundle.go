package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"wingsh/internal/hostbundle"
	"wingsh/internal/protocol"
)

// An empty ID means create only. Overwrites require the exact version the
// user selected. Never infer consent from a key name or from a host grant.
type SecretBundleSelection struct {
	Key     string `json:"key"`
	ID      string `json:"id,omitempty"`
	Version int    `json:"version,omitempty"`
}

type SecretBundleItem struct {
	Key     string `json:"key"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

type SecretBundlePreview struct {
	Digest      string             `json:"digest"`
	Workspace   string             `json:"workspace"`
	Environment string             `json:"environment"`
	Items       []SecretBundleItem `json:"items"`
}

// The authenticated S1 payload is a JSON header followed by one line per
// item. Binary contents are encoded by encoding/json, never as UTF-8 text.
type secretBundleHeader struct {
	Workspace   string `json:"workspace"`
	Environment string `json:"environment"`
}
type secretBundleRecord struct {
	SecretBundleItem
	Value []byte `json:"value"`
}

func secretBundleConflict() error {
	return protocol.Fail("FILE_CONFLICT", "文件或机密已变化，请重新预览并确认选择")
}

func (c *Core) ExportSecretBundle(workspace, environment string, selected []SecretBundleSelection, password string) ([]byte, error) {
	if len(selected) == 0 || len(selected) > 512 {
		return nil, secretBundleConflict()
	}
	w, err := c.db.Workspace(workspace)
	if err != nil {
		return nil, err
	}
	s := &c.secrets
	s.mu.Lock()
	cat := s.catalog
	protection := s.guard.Load()
	if s.locked() || s.account == "" {
		s.mu.Unlock()
		return nil, secretLocked()
	}
	a, err := s.cipher()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	var plain bytes.Buffer
	defer func() { clear(plain.Bytes()) }()
	enc := json.NewEncoder(&plain)
	if err = enc.Encode(secretBundleHeader{w.Name, environment}); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, ref := range selected {
		entry := cat.find(workspace, environment, ref.Key)
		if seen[ref.Key] || entry == nil || entry.ID != ref.ID || entry.Version != ref.Version {
			return nil, secretBundleConflict()
		}
		seen[ref.Key] = true
		value, err := entry.open(a)
		if err != nil {
			return nil, err
		}
		err = enc.Encode(secretBundleRecord{SecretBundleItem{entry.Key, entry.Type, entry.Purpose}, value})
		clear(value)
		if err != nil {
			return nil, err
		}
		if plain.Len() > hostbundle.MaxFileBytes {
			return nil, protocol.Fail("QUOTA_EXCEEDED", "加密包不能超过 32 MiB，请分批导出")
		}
	}
	sealed, err := hostbundle.SealSecrets(plain.Bytes(), password)
	if err != nil {
		return nil, err
	}
	// Do not deliver an outdated snapshot after concurrent rotation or deletion.
	if protection != s.guard.Load() {
		clear(sealed)
		return nil, secretBundleConflict()
	}
	if err = c.db.Activity(protocol.Activity{Method: "secrets.export", ResourceID: workspace, Caller: "desktop", RequestID: protocol.ID("audit")}); err != nil {
		clear(sealed)
		return nil, err
	}
	return sealed, nil
}

func invalidSecretBundle() error {
	return protocol.Fail("INVALID_ARGUMENT", "口令不正确，或文件不是有效的 WingSH 项目保险库包")
}

// Require the exact S1 encoding. In particular, duplicate members, unknown
// fields and differently cased names must not be accepted by json.Unmarshal.
func decodeSecretLine(line []byte, dst any) bool {
	if json.Unmarshal(line, dst) != nil {
		return false
	}
	canonical, err := json.Marshal(dst)
	defer clear(canonical)
	return err == nil && bytes.Equal(line, canonical)
}

func readSecretBundle(path, password, expected string) (SecretBundlePreview, map[string][]byte, error) {
	var preview SecretBundlePreview
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".wingsh") || info.Size() > hostbundle.MaxFileBytes {
		return preview, nil, protocol.Fail("INVALID_ARGUMENT", "请选择不超过 32 MiB 的 .wingsh 普通文件")
	}
	sealed, err := readEncryptedBundle(path, info)
	if err != nil {
		return preview, nil, protocol.Fail("INVALID_ARGUMENT", "无法读取项目保险库文件，请检查访问权限")
	}
	hash := sha256.Sum256(sealed)
	digest := hex.EncodeToString(hash[:])
	if expected != "" && digest != expected {
		return preview, nil, secretBundleConflict()
	}
	plain, err := hostbundle.OpenSecrets(sealed, password)
	if err != nil {
		return preview, nil, invalidSecretBundle()
	}
	defer clear(plain)
	line, rest, ok := bytes.Cut(plain, []byte{'\n'})
	var header secretBundleHeader
	if !ok || len(line) > 4096 || !decodeSecretLine(line, &header) || strings.TrimSpace(header.Workspace) == "" || utf8.RuneCountInString(header.Workspace) > 100 || strings.ContainsAny(header.Workspace, "\x00\r\n") {
		return preview, nil, invalidSecretBundle()
	}
	preview = SecretBundlePreview{Digest: digest, Workspace: header.Workspace, Environment: header.Environment}
	values := map[string][]byte{}
	valid := false
	defer func() {
		if !valid {
			clearSecretValues(values)
		}
	}()
	for len(rest) > 0 {
		line, rest, ok = bytes.Cut(rest, []byte{'\n'})
		var r secretBundleRecord
		if !ok || len(values) >= 512 || !decodeSecretLine(line, &r) || !protocol.ValidSecretDefinition(header.Environment, r.Key, r.Type, r.Purpose) || !validSecretValue(r.Type, r.Value) || values[r.Key] != nil {
			clear(r.Value)
			return SecretBundlePreview{}, nil, invalidSecretBundle()
		}
		preview.Items = append(preview.Items, r.SecretBundleItem)
		values[r.Key] = r.Value
	}
	if len(values) == 0 {
		return SecretBundlePreview{}, nil, invalidSecretBundle()
	}
	valid = true
	return preview, values, nil
}

func clearSecretValues(values map[string][]byte) {
	for _, v := range values {
		clear(v)
	}
}

func (c *Core) PreviewSecretBundle(path, password string) (SecretBundlePreview, error) {
	preview, values, err := readSecretBundle(path, password, "")
	clearSecretValues(values)
	return preview, err
}

func (c *Core) ImportSecretBundle(path, password, digest, workspace, environment string, selected []SecretBundleSelection) (int, error) {
	if digest == "" || len(selected) == 0 || len(selected) > 512 {
		return 0, secretBundleConflict()
	}
	preview, values, err := readSecretBundle(path, password, digest)
	if err != nil {
		return 0, err
	}
	defer clearSecretValues(values)
	items := map[string]SecretBundleItem{}
	for _, item := range preview.Items {
		items[item.Key] = item
	}
	batch := make(map[string]SecretBundleItem, len(selected))
	for _, ref := range selected {
		item, ok := items[ref.Key]
		if !ok || !protocol.ValidSecretDefinition(environment, item.Key, item.Type, item.Purpose) {
			return 0, secretBundleConflict()
		}
		delete(items, ref.Key)
		batch[ref.Key] = item
	}

	// Re-enter the same commit boundary as revocation. An already queued
	// deployment must not pick up the imported value or reuse the old grant.
	unlockWorkspace := c.lockWorkspaceChanges()
	defer unlockWorkspace()
	w, err := c.db.Workspace(workspace)
	if err != nil {
		return 0, err
	}
	unlockFiles := c.lockFileAdmission()
	defer unlockFiles()
	unlockHosts := c.lockWorkspaceHostGates(w.HostIDs)
	defer unlockHosts()
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked() {
		return 0, secretLocked()
	}
	next := s.catalog.clone()
	for _, ref := range selected {
		e := next.find(workspace, environment, ref.Key)
		if e == nil && (ref.ID != "" || ref.Version != 0) || e != nil && (ref.ID != e.ID || ref.Version != e.Version) {
			return 0, secretBundleConflict()
		}
	}
	for _, r := range next.Requests {
		if r.Workspace != workspace || r.Environment != environment || r.Decision != "" {
			continue
		}
		for _, pending := range r.Items {
			if item, ok := batch[pending.Key]; ok && pending.Type != item.Type {
				return 0, protocol.Fail("FILE_CONFLICT", "待处理申请中有同名不同类型的机密，请先处理申请")
			}
		}
	}
	a, err := s.cipher()
	if err != nil {
		return 0, err
	}
	for _, ref := range selected {
		item := batch[ref.Key]
		e := next.find(workspace, environment, item.Key)
		var policy string
		if e != nil {
			policy = e.Policy
			e.retireValue()
			e.Grants = nil
			// Type is part of the AEAD associated data. Keep any history under
			// its original identity when changing from text to file or vice versa.
			if item.Type != e.Type && len(e.Previous) > 0 {
				e = nil
			}
		}
		if e == nil {
			next.Entries = append(next.Entries, secretEntry{ID: protocol.ID("sec"), Workspace: workspace, Environment: environment, Key: item.Key, Policy: policy, Version: 1})
			e = &next.Entries[len(next.Entries)-1]
		}
		e.Type, e.Purpose = item.Type, item.Purpose
		e.Sealed = a.Seal(nil, nil, values[item.Key], e.aad(e.Version))
	}
	if err = c.commitSecrets(next, a, "import", workspace, "", "desktop"); err != nil {
		return 0, err
	}
	return len(selected), nil
}
