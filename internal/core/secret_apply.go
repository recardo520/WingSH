package core

import (
	"bytes"
	"context"
	"crypto/cipher"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type SecretReview struct {
	Missing     []protocol.SecretItem `json:"missing,omitempty"`
	NewScope    bool                  `json:"new_scope,omitempty"`
	WholeFile   bool                  `json:"whole_file"`
	Workspace   string                `json:"workspace"`
	Environment string                `json:"environment"`
	Path        string                `json:"path"`
	Fields      []string              `json:"fields"`
	Overwrite   bool                  `json:"overwrite"`
	Mode        uint32                `json:"mode"`
}

type secretReference struct {
	CreateType, Purpose   string
	ID, Grant, Key, Field string
	Revision, Version     int
}
type secretChange struct {
	Command                       string
	Workspace, Environment, Trust string
	Refs                          []secretReference
	Spec                          protocol.FileApply
	Before                        []byte
}

func (v secretChange) check(cat secretCatalog, host string, allowMissing bool) error {
	if len(v.Refs) == 0 {
		return secretDenied()
	}
	for _, ref := range v.Refs {
		entry := cat.find(v.Workspace, v.Environment, ref.Key)
		if ref.CreateType != "" && allowMissing {
			if entry != nil || ref.Grant != "" {
				return secretDenied()
			}
			continue
		}
		t := v.target(ref)
		if entry == nil || entry.ID != ref.ID || entry.Version != ref.Version || entry.Revision != ref.Revision || entry.Policy == "deny" || (ref.Grant != "" && entry.grant(host, v.Trust, t) != ref.Grant) {
			return secretDenied()
		}
	}
	return nil
}

var bareEnvValue = regexp.MustCompile("^[A-Za-z0-9_./:@%+,=~-]+$")
var envAssignment = regexp.MustCompile("^([A-Za-z_][A-Za-z0-9_]*)=([A-Za-z0-9_./:@%+,=~-]*)$")

func setSecretFields(original []byte, values map[string][]byte) ([]byte, error) {
	invalid := protocol.Fail("INVALID_ARGUMENT", "仅支持无歧义的单行 dotenv 赋值；复杂配置请申请整文件写入")
	if len(original) > protocol.MaxTextFileBytes || !utf8.Valid(original) || bytes.IndexByte(original, 0) >= 0 {
		return nil, invalid
	}
	for _, v := range values {
		if !bareEnvValue.Match(v) {
			return nil, invalid
		}
	}
	var out bytes.Buffer
	seen := map[string]bool{}
	newline := "\n"
	if bytes.Contains(original, []byte("\r\n")) {
		newline = "\r\n"
	}
	for len(original) > 0 {
		line, rest, more := bytes.Cut(original, []byte("\n"))
		original = rest
		end := ""
		if more {
			end = "\n"
			if bytes.HasSuffix(line, []byte("\r")) {
				end = "\r\n"
				line = line[:len(line)-1]
			}
		}
		trimmed := bytes.TrimSpace(line)
		if bytes.ContainsRune(line, '\r') {
			return nil, invalid
		}
		if len(trimmed) == 0 || trimmed[0] == '#' {
			out.Write(line)
		} else {
			m := envAssignment.FindSubmatch(line)
			if m == nil || seen[string(m[1])] {
				return nil, invalid
			}
			key := string(m[1])
			seen[key] = true
			if v, ok := values[key]; ok {
				out.WriteString(key + "=")
				out.Write(v)
			} else {
				out.Write(line)
			}
		}
		out.WriteString(end)
	}
	var missing []string
	for k := range values {
		if !seen[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	for _, k := range missing {
		if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
			out.WriteString(newline)
		}
		out.WriteString(k + "=")
		out.Write(values[k])
		out.WriteString(newline)
	}
	if out.Len() > protocol.MaxTextFileBytes {
		return nil, invalid
	}
	return out.Bytes(), nil
}

func (v secretChange) render(cat secretCatalog, a cipher.AEAD, host string) ([]byte, error) {
	if err := v.check(cat, host, false); err != nil {
		return nil, err
	}
	fields := map[string][]byte{}
	for _, ref := range v.Refs {
		entry := cat.find(v.Workspace, v.Environment, ref.Key)
		b, err := entry.open(a)
		if err != nil {
			return nil, err
		}
		if ref.Field == "" {
			return b, nil
		}
		defer clear(b)
		fields[ref.Field] = b
	}
	return setSecretFields(v.Before, fields)
}

func secretChangeAAD(r store.FileRecord) []byte {
	b, _ := json.Marshal([]string{"secret-change-v1", r.Spec.ChangeID, r.HostID, r.Key, r.Submission})
	return b
}
func (s *secretRuntime) change(r store.FileRecord) (secretChange, cipher.AEAD, error) {
	var v secretChange
	a, err := s.cipher()
	if err != nil {
		return v, nil, err
	}
	raw, err := a.Open(nil, nil, r.SecretEnvelope, secretChangeAAD(r))
	if err != nil {
		return v, nil, secretLocked()
	}
	defer clear(raw)
	if json.Unmarshal(raw, &v) != nil || v.Spec.ChangeID != r.Spec.ChangeID {
		return v, nil, secretLocked()
	}
	return v, a, nil
}
func (c *Core) secretReview(r store.FileRecord) (SecretReview, error) {
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	v, _, err := s.change(r)
	if err != nil {
		return SecretReview{}, err
	}
	defer clear(v.Before)
	out := SecretReview{Missing: v.missing(), Workspace: v.Workspace, Environment: v.Environment, Path: v.Spec.Path, Mode: v.Spec.Mode, Overwrite: v.Spec.BeforeSHA256 != ""}
	for _, ref := range v.Refs {
		if ref.Grant == "" {
			out.NewScope = true
		}
		label := ref.Key
		if ref.Field == "" {
			out.WholeFile = true
		} else {
			label = ref.Field + " ← " + ref.Key
		}
		out.Fields = append(out.Fields, label)
	}
	return out, nil
}
func (c *Core) applySecrets(ctx context.Context, p protocol.SecretParams, caller string) (protocol.Job, error) {
	unlockFiles := c.lockFileAdmission()
	defer unlockFiles()
	var empty protocol.Job
	submitted := p
	submitted.Review = false // Approval routing does not change the operation identity.
	submitted.ConnectionID = ""
	submitted.ConnectRequestID = ""
	digest, err := protocol.Digest(submitted)
	if err != nil {
		return empty, err
	}
	if prior, err := c.db.FileRecordByKey(p.IdempotencyKey); err == nil {
		if prior.HostID != p.HostID || prior.Submission != digest || !prior.Spec.ProjectSecret {
			return empty, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已用于其他操作")
		}
		job, err := c.db.ByKey(p.IdempotencyKey)
		if err != nil {
			return empty, err
		}
		if job.Purged {
			return empty, protocol.Fail("JOB_PURGED", "原任务已清除，请勿重发")
		}
		job, err = c.Job(ctx, protocol.ListParams{ID: job.ID, WorkspaceID: p.WorkspaceID}, false, false)
		job.Reused = true
		return job, err
	} else if !store.IsNotFound(err) {
		return empty, err
	}
	remote, host, err := c.fileConnection(protocol.FileParams{ConnectionID: p.ConnectionID, ConnectRequestID: p.ConnectRequestID}, false, workspaceAuthorization(ctx))
	if err != nil {
		return empty, err
	}
	if p.HostID != host {
		return empty, secretDenied()
	}
	trust, err := c.secretTrust(p.WorkspaceID, host)
	if err != nil {
		return empty, err
	}
	s := &c.secrets
	v := secretChange{Workspace: p.WorkspaceID, Environment: p.Environment, Trust: trust}
	v.Spec = protocol.FileApply{ChangeID: protocol.ID("change"), Path: p.Path, Mode: 0600, Binary: true}
	fields := p.Fields
	if p.From != "" {
		fields = map[string]string{"": p.From}
	}
	s.mu.Lock()
	cat := s.catalog
	s.mu.Unlock()
	created := map[string]secretReference{}
	for field, key := range fields {
		e := cat.find(p.WorkspaceID, p.Environment, key)
		if e == nil && p.ProvisionPurpose != "" {
			ref, ok := created[key]
			if !ok {
				kind := "text"
				if field == "" {
					kind = "file"
				}
				ref = secretReference{Key: key, ID: protocol.ID("sec"), CreateType: kind, Purpose: p.ProvisionPurpose, Version: 1}
				created[key] = ref
			}
			ref.Field = field
			v.Refs = append(v.Refs, ref)
			continue
		}
		if e == nil || e.Policy == "deny" || field != "" && protocol.SecretFileType(e.Type) {
			return empty, secretDenied()
		}
		target := protocol.SecretTarget{Kind: "file", Path: p.Path}
		if field != "" {
			target.Kind = "env"
			target.Field = field
		}
		grant := e.grant(host, trust, target)
		if grant == "" && !p.Review {
			return empty, secretDenied()
		}
		v.Refs = append(v.Refs, secretReference{ID: e.ID, Grant: grant, Key: key, Field: field, Version: e.Version, Revision: e.Revision})
	}
	slices.SortFunc(v.Refs, func(a, b secretReference) int { return strings.Compare(a.Field, b.Field) })
	before, metadata, err := remote.ReadEditableFile(ctx, p.Path)
	if err != nil {
		return empty, err
	}
	defer clear(before.Data)
	if before.Exists {
		if before.Mode != 0600 && before.Mode != 0400 {
			return empty, protocol.Fail("PERMISSION_DENIED", "机密目标文件仅允许 0600 或 0400 权限")
		}
		v.Spec.Mode = before.Mode
	}
	v.Before = before.Data
	v.Spec.Metadata = metadata
	v.Spec.BeforeSHA256 = before.SHA256
	s.mu.Lock()
	a, err := s.cipher()
	s.mu.Unlock()
	if err != nil {
		return empty, err
	}
	// Freeze the input hash and key versions, not a pre-approval plaintext candidate.
	r := store.FileRecord{HostID: host, ConnectionID: p.ConnectionID, Key: p.IdempotencyKey, Submission: digest, CreatedAt: time.Now().UTC(), Spec: protocol.FileApply{ProjectSecret: true, ChangeID: v.Spec.ChangeID}}
	raw, err := json.Marshal(v)
	if err != nil {
		return empty, err
	}
	defer clear(raw)
	r.SecretEnvelope = a.Seal(nil, nil, raw, secretChangeAAD(r))
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	if err = c.db.SaveFileRecord(r); err != nil {
		return empty, err
	}
	return c.startFileRecord(ctx, r, p.ConnectionID, p.ConnectRequestID, caller, false)
}

// The ordinary job contains an opaque change ID, never a candidate, hash,
// target or plaintext backup. Reconstruct only after the approved job starts.
func (c *Core) openSecretTask(t *task, r store.FileRecord) (secretChange, []byte, error) {
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	v, a, err := s.change(r)
	if err != nil {
		return v, nil, err
	}
	defer clear(v.Before)
	frozen := v
	frozen.Before = nil
	if frozen.verifyTask(t) != nil || !t.authorizedWorkspace(v.Workspace) {
		return v, nil, secretDenied()
	}
	trust, err := c.secretTrust(v.Workspace, r.HostID)
	if err != nil || trust != v.Trust {
		return v, nil, secretDenied()
	}
	b, err := v.render(s.catalog, a, r.HostID)
	if err != nil {
		return v, nil, err
	}
	v.Spec.Size = int64(len(b))
	v.Spec.AfterSHA256 = fileHash(b)
	return v, b, nil
}
