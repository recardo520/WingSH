package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/hostbundle"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type HostBundleResult struct {
	Path     string   `json:"path"`
	Count    int      `json:"count"`
	Warnings []string `json:"warnings"`
}

type HostBundleCandidate struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Address    string   `json:"address"`
	Port       int      `json:"port"`
	User       string   `json:"user"`
	AuthMethod string   `json:"auth_method"`
	JumpHostID string   `json:"jump_host_id"`
	Warnings   []string `json:"warnings"`
}

type HostBundlePreview struct {
	Path   string                `json:"path"`
	Digest string                `json:"digest"`
	Hosts  []HostBundleCandidate `json:"hosts"`
}

type bundledHost struct {
	Host       protocol.Host `json:"host"`
	TrustedKey string        `json:"trusted_key,omitempty"`
	Secret     string        `json:"secret,omitempty"`
	PrivateKey []byte        `json:"private_key,omitempty"`
}

type bundleDocument struct {
	Version int           `json:"version"`
	Hosts   []bundledHost `json:"hosts"`
}

func (d *bundleDocument) clear() {
	for i := range d.Hosts {
		clear(d.Hosts[i].PrivateKey)
		d.Hosts[i].Secret = ""
	}
}

// The desktop owns the encrypted file. Neither plaintext credentials nor these
// management operations are exposed through the AI RPC dispatcher.
func (c *Core) ExportHostBundle(ids []string, password string) ([]byte, HostBundleResult, error) {
	result := HostBundleResult{Warnings: []string{}}
	if len(ids) == 0 || len(ids) > hostbundle.MaxHosts {
		return nil, result, errors.New("Select between 1 and 1000 hosts")
	}
	selected := map[string]bool{}
	for _, id := range ids {
		if selected[id] || id == "" {
			return nil, result, errors.New("Host selection contains duplicate or empty IDs")
		}
		selected[id] = true
	}

	// Resolve and lock the dependency set in the same order as host edits.
	// Retry if an edit changed a jump while the gates were being acquired.
	var unlock func()
	var ordered []string
	for {
		c.mu.Lock()
		all := mapsForBundle(c.hostState.hosts, selected)
		c.mu.Unlock()
		ordered = make([]string, 0, len(all))
		for id := range all {
			ordered = append(ordered, id)
		}
		slices.Sort(ordered)
		gates := make([]*sync.Mutex, 0, len(ordered))
		for _, id := range ordered {
			gates = append(gates, c.hostGate(id))
		}
		for _, gate := range gates {
			gate.Lock()
		}
		unlock = func() {
			for i := len(gates) - 1; i >= 0; i-- {
				gates[i].Unlock()
			}
		}
		c.mu.Lock()
		stable := len(all) == len(mapsForBundle(c.hostState.hosts, selected))
		for id := range mapsForBundle(c.hostState.hosts, selected) {
			stable = stable && all[id]
		}
		c.mu.Unlock()
		if stable {
			break
		}
		unlock()
	}
	defer unlock()
	if len(ordered) > hostbundle.MaxHosts {
		return nil, result, errors.New("Including jump hosts exceeds the 1000-host limit")
	}
	doc := bundleDocument{Version: 1, Hosts: make([]bundledHost, 0, len(ordered))}
	defer doc.clear()
	var size int
	for _, id := range ordered {
		c.mu.Lock()
		h, exists := c.hostState.hosts[id]
		secret, loaded := c.hostState.passwords[id]
		closed := c.closed
		c.mu.Unlock()
		if !exists || closed {
			return nil, result, errors.New("A selected host was removed or the application is closing")
		}
		if h.ProxyVersion != "" || h.ProxyTrusted {
			return nil, result, errors.New("ProxyCommand 主机不支持导出，请取消选择")
		}
		entry := bundledHost{Host: h, TrustedKey: h.TrustedKey, Secret: secret}
		if !loaded && h.AuthMethod != "agent" {
			var err error
			entry.Secret, err = c.getAuthenticationSecret(id)
			if err != nil && !isSecretMissing(err) {
				return nil, result, errors.New("Cannot read a selected host's saved credential")
			}
		}
		if h.AuthMethod == "private_key" {
			var err error
			if h.PrivateKeyStored {
				entry.PrivateKey, err = c.db.HostPrivateKey(id)
			} else if h.PrivateKeyPath != "" {
				entry.PrivateKey, _, err = readPrivateKeyFile(h.PrivateKeyPath)
			}
			if err != nil {
				return nil, result, errors.New("Cannot read a selected host's private key; no bundle was exported")
			}
		}
		// A source-machine filename is not a credential on the destination.
		entry.Host.PrivateKeyPath = ""
		entry.Host.CredentialStatus = ""
		entry.Host.CredentialKind = ""
		entry.Host.PrivacyMode = ""
		entry.Host.PrivacyEnabled = false
		entry.Host.Redacted = false
		doc.Hosts = append(doc.Hosts, entry)
		size += len(entry.PrivateKey)*2 + len(entry.Secret)*6 + 16384
		if size > hostbundle.MaxFileBytes {
			return nil, result, errors.New("Selected host credentials exceed the bundle size limit")
		}
		result.Warnings = append(result.Warnings, bundleWarnings(entry)...)
	}
	if len(ordered) > len(ids) {
		result.Warnings = append(result.Warnings, "Required jump hosts were included automatically.")
	}
	plain, err := json.Marshal(doc)
	if err != nil {
		return nil, result, err
	}
	defer clear(plain)
	sealed, err := hostbundle.Seal(plain, password)
	result.Count = len(doc.Hosts)
	return sealed, result, err
}

func mapsForBundle(hosts map[string]protocol.Host, selected map[string]bool) map[string]bool {
	all := make(map[string]bool, len(selected))
	for id := range selected {
		all[id] = true
		if h, ok := hosts[id]; ok && h.JumpHostID != "" {
			all[h.JumpHostID] = true
		}
	}
	return all
}

func bundleWarnings(entry bundledHost) []string {
	var warnings []string
	switch entry.Host.AuthMethod {
	case "agent":
		warnings = append(warnings, entry.Host.Name+": SSH Agent or hardware key must be available on the destination; reselect its socket if needed.")
	case "keyboard_interactive":
		warnings = append(warnings, entry.Host.Name+": MFA challenges still require an interactive response.")
	case "private_key":
		if len(entry.PrivateKey) == 0 {
			warnings = append(warnings, entry.Host.Name+": no private key is available; import a key before connecting.")
		}
	default:
		if entry.Secret == "" {
			warnings = append(warnings, entry.Host.Name+": no saved password; enter it when connecting.")
		}
	}
	return warnings
}

func readEncryptedBundle(path string, expected os.FileInfo) ([]byte, error) {
	file, err := openHostBundleFile(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if expected != nil && !os.SameFile(info, expected) {
		return nil, errors.New("Bundle changed while opening")
	}
	if !info.Mode().IsRegular() || info.Size() > int64(hostbundle.MaxFileBytes) {
		return nil, errors.New("Host bundle must be a regular file of at most 32 MiB")
	}
	return io.ReadAll(io.LimitReader(file, int64(hostbundle.MaxFileBytes)+1))
}

func readHostBundle(path, password string) (bundleDocument, string, error) {
	var doc bundleDocument
	sealed, err := readEncryptedBundle(path, nil)
	if err != nil {
		return doc, "", err
	}
	plain, err := hostbundle.Open(sealed, password)
	if err != nil {
		return doc, "", err
	}
	defer clear(plain)
	doc, err = decodeHostBundle(bytes.NewReader(plain))
	if err == nil {
		err = validateHostBundle(&doc)
	}
	if err != nil {
		doc.clear()
		return bundleDocument{}, "", errors.New("Invalid or unsupported host bundle contents")
	}
	digest := sha256.Sum256(sealed)
	return doc, hex.EncodeToString(digest[:]), nil
}

// Decode hosts individually so the array cannot allocate past MaxHosts, even
// when a small encrypted file contains millions of empty objects. Duplicate
// top-level fields are rejected rather than replacing already decoded secrets.
func decodeHostBundle(reader io.Reader) (doc bundleDocument, err error) {
	defer func() {
		if err != nil {
			doc.clear()
			doc = bundleDocument{}
		}
	}()
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	invalid := errors.New("invalid bundle document")
	token, err := decoder.Token()
	if err != nil {
		return doc, err
	}
	if token != json.Delim('{') {
		return doc, invalid
	}
	var seenVersion, seenHosts bool
	for decoder.More() {
		token, err = decoder.Token()
		if err != nil {
			return doc, err
		}
		switch token {
		case "version":
			if seenVersion {
				return doc, invalid
			}
			seenVersion = true
			if err = decoder.Decode(&doc.Version); err != nil {
				return doc, err
			}
		case "hosts":
			if seenHosts {
				return doc, invalid
			}
			seenHosts = true
			token, err = decoder.Token()
			if err != nil {
				return doc, err
			}
			if token != json.Delim('[') {
				return doc, invalid
			}
			doc.Hosts = make([]bundledHost, 0, hostbundle.MaxHosts)
			for decoder.More() {
				if len(doc.Hosts) == hostbundle.MaxHosts {
					return doc, invalid
				}
				// Own the entry before decoding so error cleanup also erases a
				// partially decoded private key.
				doc.Hosts = append(doc.Hosts, bundledHost{})
				if err = decoder.Decode(&doc.Hosts[len(doc.Hosts)-1]); err != nil {
					return doc, err
				}
			}
			if _, err = decoder.Token(); err != nil { // closing array
				return doc, err
			}
		default:
			return doc, invalid
		}
	}
	if _, err = decoder.Token(); err != nil { // closing object
		return doc, err
	}
	if !seenVersion || !seenHosts {
		return doc, invalid
	}
	if _, err = decoder.Token(); err != io.EOF {
		return doc, invalid
	}
	return doc, nil
}

func validateHostBundle(doc *bundleDocument) error {
	if doc.Version != 1 || len(doc.Hosts) == 0 || len(doc.Hosts) > hostbundle.MaxHosts {
		return errors.New("unsupported bundle version or host count")
	}
	hosts := map[string]protocol.Host{}
	for i := range doc.Hosts {
		entry := &doc.Hosts[i]
		h := entry.Host
		if h.ProxyVersion != "" || h.ProxyTrusted {
			return errors.New("unsupported proxy route in host bundle")
		}
		if h.ID == "" || len(h.ID) > 200 || hosts[h.ID].ID != "" || strings.TrimSpace(h.Name) == "" || len(h.Name) > 100 || h.Address == "" || len(h.Address) > 255 || strings.ContainsAny(h.Address, "\x00\r\n /\\") || strings.HasPrefix(h.Address, "-") || h.User == "" || len(h.User) > 1024 || strings.ContainsAny(h.User, "\x00\r\n") || h.Port < 1 || h.Port > 65535 || (h.Policy != "deny" && h.Policy != "confirm" && h.Policy != "auto") || len(entry.Secret) > 1024 || strings.ContainsRune(entry.Secret, 0) || len(h.AgentSocket) > 4096 || strings.ContainsAny(h.AgentSocket, "\x00\r\n") || len(h.AgentFingerprint) > 1024 || len(h.PrivateKeyName) > 4096 {
			return errors.New("invalid host")
		}
		if _, err := normalizeInspectAllow(h.InspectAllow); err != nil {
			return err
		}
		if len(entry.PrivateKey) > 0 {
			if h.AuthMethod != "private_key" {
				return errors.New("unexpected key")
			}
			key, _, err := normalizePrivateKey(entry.PrivateKey)
			if err != nil {
				return err
			}
			clear(entry.PrivateKey)
			entry.PrivateKey = key
		}
		if entry.TrustedKey != "" {
			wire, err := base64.StdEncoding.DecodeString(entry.TrustedKey)
			if err != nil {
				return err
			}
			key, err := ssh.ParsePublicKey(wire)
			if err != nil || ssh.FingerprintSHA256(key) != h.Fingerprint {
				return errors.New("invalid pinned identity")
			}
		} else if h.Fingerprint != "" {
			return errors.New("missing pinned identity")
		}
		// Import never reads paths supplied by a bundle. Missing keys remain
		// explicit incomplete profiles that the user can repair in the host form.
		h.PrivateKeyPath = ""
		hosts[h.ID] = h
	}
	for id, h := range hosts {
		if err := validateSSHSettings(h.SSHSettings, id, hosts, true); err != nil {
			return err
		}
	}
	return nil
}

func (c *Core) PreviewHostBundle(path, password string) (HostBundlePreview, error) {
	doc, digest, err := readHostBundle(path, password)
	if err != nil {
		return HostBundlePreview{}, err
	}
	defer doc.clear()
	abs, err := filepath.Abs(path)
	if err != nil {
		return HostBundlePreview{}, err
	}
	preview := HostBundlePreview{Path: abs, Digest: digest, Hosts: []HostBundleCandidate{}}
	for _, entry := range doc.Hosts {
		h := entry.Host
		preview.Hosts = append(preview.Hosts, HostBundleCandidate{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, AuthMethod: h.AuthMethod, JumpHostID: h.JumpHostID, Warnings: bundleWarnings(entry)})
	}
	return preview, nil
}

func (c *Core) ImportHostBundle(path, password, digest string, ids []string, workspaceID string) (HostBundleResult, error) {
	result := HostBundleResult{Warnings: []string{}}
	doc, current, err := readHostBundle(path, password)
	if err != nil {
		return result, err
	}
	defer doc.clear()
	if digest == "" || current != digest {
		return result, errors.New("Host bundle changed; preview it again before importing")
	}
	if len(ids) == 0 || len(ids) > hostbundle.MaxHosts {
		return result, errors.New("Select between 1 and 1000 hosts")
	}
	byID := map[string]bundledHost{}
	for _, entry := range doc.Hosts {
		byID[entry.Host.ID] = entry
	}
	selected := map[string]bool{}
	for _, id := range ids {
		if _, ok := byID[id]; !ok || selected[id] {
			return result, errors.New("Invalid or duplicate host selection")
		}
		selected[id] = true
	}
	for _, id := range ids {
		if jump := byID[id].Host.JumpHostID; jump != "" {
			selected[jump] = true
		}
	}
	remapped := map[string]string{}
	for id := range selected {
		remapped[id] = protocol.ID("host")
	}
	hosts := make([]protocol.Host, 0, len(selected))
	credentials := map[string]store.HostCredentialMutation{}
	for _, entry := range doc.Hosts {
		if !selected[entry.Host.ID] {
			continue
		}
		h := entry.Host
		h.ID = remapped[h.ID]
		h.JumpHostID = remapped[h.JumpHostID]
		h.PrivateKeyPath = ""
		h.PrivateKeyStored = len(entry.PrivateKey) > 0
		if !h.PrivateKeyStored {
			h.PrivateKeyName = ""
		}
		h.CredentialStatus = "none"
		h.CredentialKind = ""
		h.Redacted, h.PrivacyEnabled, h.PrivacyMode = false, false, ""
		h.TrustedKey = entry.TrustedKey
		mutation := store.HostCredentialMutation{}
		if entry.Secret != "" {
			h.CredentialStatus = "saved"
			secret := entry.Secret
			mutation.Secret = &secret
		}
		if h.PrivateKeyStored {
			mutation.PrivateKey = &store.HostPrivateKeyMutation{Set: entry.PrivateKey}
		}
		hosts = append(hosts, h)
		credentials[h.ID] = mutation
		result.Warnings = append(result.Warnings, bundleWarnings(entry)...)
	}
	if len(hosts) > len(ids) {
		result.Warnings = append(result.Warnings, "Required jump hosts were included automatically.")
	}
	unlockChanges := c.lockWorkspaceChanges()
	defer unlockChanges()
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	c.privacyState.privacyMu.Lock()
	defer c.privacyState.privacyMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.storageError != "" {
		return result, errors.New("Host storage is unavailable")
	}
	if err = c.db.ImportHosts(hosts, credentials, workspaceID); err != nil {
		return result, err
	}
	for _, h := range hosts {
		c.hostState.hosts[h.ID] = h
		if h.CredentialStatus == "saved" {
			c.hostState.secretSaved[h.ID] = true
		}
	}
	c.privacyState.privacyEpoch++
	c.signal()
	result.Count = len(hosts)
	return result, nil
}
