package redact

import (
	"context"
	"net/netip"
	"strings"
	"wingsh/internal/protocol"
)

func (e *Engine) Host(h protocol.Host) protocol.Host {
	e, release := e.scopeAliases()
	defer release()
	h.PrivacyMode, h.PrivacyEnabled = e.Config.Mode, e.Config.Enabled()
	if !e.Config.Enabled() {
		return h
	}
	h.Redacted = true
	h.Name = e.Text(h.Name)
	if e.Config.HideHostMeta {
		e.hiddenMetadata(h.Port, h.Address, h.User, h.Fingerprint, h.TrustedKey, h.PrivateKeyPath, h.PrivateKeyName, h.AgentSocket, h.AgentFingerprint, h.JumpHostID)
		h.Address, h.User, h.Fingerprint, h.TrustedKey = "", "", "", ""
		h.Port = 0
		h.PrivateKeyPath, h.PrivateKeyName, h.AgentSocket, h.AgentFingerprint, h.JumpHostID = "", "", "", "", ""
	} else {
		h.Address = e.addressText(h.Address)
		h.User = e.Text(h.User)
		h.Fingerprint = e.Text(h.Fingerprint)
		h.PrivateKeyPath = e.Text(h.PrivateKeyPath)
		h.PrivateKeyName = e.Text(h.PrivateKeyName)
		h.AgentSocket = e.Text(h.AgentSocket)
		h.AgentFingerprint = e.Text(h.AgentFingerprint)
	}
	return h
}

// Structured target fields establish endpoint evidence even for a single-label
// hostname or a suffix shared with source identifiers. Explicit exceptions and
// stronger credential/custom detections still use the ordinary adjudication.
func (e *Engine) addressText(value string) string {
	spans := e.Spans(value)
	if e.Config.Network && value != "" && !HasAlias(value) {
		kind := "DOMAIN"
		ip, err := netip.ParseAddr(strings.Trim(value, "[]"))
		local := strings.EqualFold(value, "localhost")
		if err == nil {
			kind = "IP"
			local = ip.Unmap().IsLoopback() || ip.Unmap().IsUnspecified()
		}
		if !local {
			spans = append(spans, e.filterExceptions(value, []Span{{Start: 0, End: len(value), Kind: kind, NetworkTarget: true, RuleID: primitiveRuleID(kind)}})...)
		}
	}
	return e.Replace(value, spans)
}
func (e *Engine) Error(err *protocol.Error, hidden []string) *protocol.Error {
	e, release := e.scopeAliases()
	defer release()
	if err == nil {
		return nil
	}
	copy := *err
	text := func(s string) string {
		copy := *e
		copy.HiddenExtras = append(append([]string{}, e.HiddenExtras...), hidden...)
		return copy.Text(s)
	}
	copy.Message = text(copy.Message)
	var walk func(any) any
	walk = func(value any) any {
		switch v := value.(type) {
		case string:
			return text(v)
		case []string:
			out := make([]string, len(v))
			for i, s := range v {
				out[i] = text(s)
			}
			return out
		case []any:
			out := make([]any, len(v))
			for i, s := range v {
				out[i] = walk(s)
			}
			return out
		case map[string]string:
			out := make(map[string]string, len(v))
			for k, s := range v {
				if machineField(k) {
					out[k] = s
				} else {
					out[k] = text(s)
				}
			}
			return out
		case []map[string]any:
			out := make([]any, len(v))
			for i, s := range v {
				out[i] = walk(s)
			}
			return out
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, s := range v {
				if machineField(k) {
					out[k] = s
				} else {
					out[k] = walk(s)
				}
			}
			return out
		default:
			return v
		}
	}
	if copy.Details != nil {
		copy.Details = walk(copy.Details).(map[string]any)
	}
	return &copy
}
func machineField(k string) bool {
	switch k {
	case "id", "input_lease", "submission_digest", "execution_digest", "page_token", "next_page_token", "seq", "after", "first_available_seq", "delivered_through_seq", "code":
		return true
	}
	return strings.HasSuffix(k, "_id")
}
func (e *Engine) Hidden(h protocol.Host) []string {
	if !e.Config.HideHostMeta {
		return nil
	}
	return append([]string{h.Address, h.Fingerprint, h.PrivateKeyPath, h.PrivateKeyName, h.AgentSocket, h.AgentFingerprint, h.User}, e.HiddenExtras...)
}

// Include host and jump metadata in the same streaming/model pipeline as all
// other sensitive text, including outputs that contain unlabelled local names.
func (e *Engine) WithHost(h protocol.Host) *Engine {
	copy := *e
	copy.HiddenExtras = append([]string{}, e.Hidden(h)...)
	if (e.Config.Network || e.Config.HideHostMeta) && h.Address != "" {
		return copy.WithNetworkTargets(h.Address)
	}
	return &copy
}
func (e *Engine) Job(j protocol.Job, h protocol.Host) protocol.Job {
	e, release := e.scopeAliases()
	defer release()
	if !e.Config.Enabled() {
		return j
	}
	j.Redacted = true
	j.Name = e.ErrorText(j.Name, h)
	if j.FileApply != nil {
		v := *j.FileApply
		v.Path = e.ErrorText(v.Path, h)
		if e.Config.HideHostMeta {
			v.Metadata = nil
		}
		j.FileApply = &v
	}
	if j.ExecEvidence != nil {
		v := *j.ExecEvidence
		v.Message = e.ErrorText(v.Message, h)
		j.ExecEvidence = &v
	}
	if j.FileEvidence != nil {
		v := *j.FileEvidence
		v.Message = e.ErrorText(v.Message, h)
		j.FileEvidence = &v
	}
	if j.Inspection != nil {
		v := *j.Inspection
		v.Unit = e.ErrorText(v.Unit, h)
		j.Inspection = &v
	}
	j.ResolutionNote = e.ErrorText(j.ResolutionNote, h)
	j.Error = e.Error(j.Error, e.Hidden(h))
	if e.Config.HideHostMeta {
		e.hiddenMetadata(j.TargetPort, j.TargetAddress, j.RemoteUser, j.HostFingerprint, j.Cwd)
		j.TargetAddress, j.RemoteUser, j.HostFingerprint, j.Cwd = "", "", "", ""
		j.TargetPort = 0
	} else {
		j.TargetAddress = e.addressText(j.TargetAddress)
		j.RemoteUser = e.Text(j.RemoteUser)
		j.Cwd = e.Text(j.Cwd)
	}
	return j
}
func (e *Engine) Connection(v protocol.Connection, h protocol.Host) protocol.Connection {
	e, release := e.scopeAliases()
	defer release()
	if e.Config.Enabled() {
		v.Redacted = true
		v.Notice = e.ErrorText(v.Notice, h)
		v.Error = e.Error(v.Error, e.Hidden(h))
	}
	return v
}
func (e *Engine) ErrorText(s string, h protocol.Host) string {
	if s == "" {
		return ""
	}
	return e.Error(protocol.Fail("", s), e.Hidden(h)).Message
}
func (e *Engine) Terminal(v protocol.TerminalView, h protocol.Host) protocol.TerminalView {
	e, release := e.scopeAliases()
	defer release()
	if e.Config.Enabled() {
		v.Redacted = true
		v.Error = e.Error(v.Error, e.Hidden(h))
	}
	return v
}

// Logical lines join only rows whose predecessor carries real VT wrap metadata.
// Display padding is excluded from detection; byte offsets preserve visible rows.
func (e *Engine) screenPass(screen protocol.TerminalScreen, detect func(string) ([]detection, error)) (protocol.TerminalScreen, error) {
	e, release := e.scopeAliases()
	defer release()
	copy := screen
	copy.ANSI = ""
	copy.Lines = append([]string(nil), screen.Lines...)
	original := strings.Join(screen.Lines, "\n")
	var logical strings.Builder
	var offsets []int
	offset := 0
	for row, line := range screen.Lines {
		text := line
		// A wrapped row can end in real separator spaces. Trim padding only
		// at a hard line break; otherwise Bearer + token can fuse together.
		if row >= len(screen.Wrapped) || !screen.Wrapped[row] {
			text = strings.TrimRight(line, " ")
		}
		for i := range len(text) {
			logical.WriteByte(text[i])
			offsets = append(offsets, offset+i)
		}
		if row+1 < len(screen.Lines) && (row >= len(screen.Wrapped) || !screen.Wrapped[row]) {
			logical.WriteByte('\n')
			offsets = append(offsets, offset+len(line))
		}
		offset += len(line) + 1
	}
	text := logical.String()
	spans, err := detect(text)
	if err != nil {
		return protocol.TerminalScreen{}, err
	}
	var out strings.Builder
	pos := 0
	for _, v := range spans {
		start, end := offsets[v.Start], offsets[v.End-1]+1
		if start < pos {
			continue
		}
		out.WriteString(original[pos:start])
		out.WriteString(e.detectedAlias(v, text[v.Start:v.End]))
		out.WriteString(strings.Repeat("\n", strings.Count(original[start:end], "\n")))
		pos = end
	}
	out.WriteString(original[pos:])
	copy.Lines = strings.Split(out.String(), "\n")
	return copy, nil
}
func (e *Engine) Screen(screen protocol.TerminalScreen) protocol.TerminalScreen {
	copy, _ := e.screenPass(screen, func(s string) ([]detection, error) { return mergeDetections(detections(e.Spans(s), "rule")), nil })
	return copy
}
func (e *Engine) FilterScreen(ctx context.Context, screen protocol.TerminalScreen) (protocol.TerminalScreen, error) {
	return e.screenPass(screen, func(s string) ([]detection, error) { return e.detect(ctx, s) })
}

// Suppressed metadata fields are real outbound protection actions but have no
// reversible alias. Report only their dimensions, never their original values.
func (e *Engine) hiddenMetadata(port int, values ...string) {
	if e.report == nil {
		return
	}
	count := int64(0)
	if port != 0 {
		count++
	}
	for _, v := range values {
		if v != "" {
			count++
		}
	}
	if count > 0 {
		e.report.Hits = append(e.report.Hits, Hit{Category: "custom", Engine: "custom", Count: count})
	}
}
