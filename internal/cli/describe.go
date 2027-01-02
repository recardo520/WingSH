package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"
	"time"

	"wingsh/internal/buildinfo"
	"wingsh/internal/protocol"
)

// Command metadata supplements flag.FlagSet only where flags cannot express
// the contract: operands, relationships, policy and outcome paths.
type commandSpec struct {
	Name        string              `json:"name"`
	Usage       string              `json:"usage"`
	Approval    string              `json:"approval"`
	Result      *resultSpec         `json:"result,omitempty"`
	Requires    map[string][]string `json:"requires,omitempty"`
	Exclusive   [][]string          `json:"mutually_exclusive,omitempty"`
	Constraints []string            `json:"constraints,omitempty"`
	Flags       []flagSpec          `json:"flags,omitempty"`
}
type resultSpec struct {
	Shape  string   `json:"shape"`
	Fields []string `json:"fields,omitempty"`
}
type flagSpec struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Usage      string `json:"usage"`
	Default    string `json:"default,omitempty"`
	Repeatable bool   `json:"repeatable,omitempty"`
}

const jobFields = "job_id state recovery? remote_exit_code? error.code? job? job.remote_exit_code? job.error.code? job.wait_timed_out? output? output_error? evidence.file? evidence.exec?"
const secretFields = "host_id environment state? request_id? items[] scope? target_granted? wait_timed_out? recovery?"
const screenFields = "state terminal screen? input? wait_timed_out? recovery?"
const secretExecutionPolicy = "vault uses inherit host auto/confirm/deny and valid temporary execution grants; follow-host secrets need no separate approval for new targets; always-ask requires review; blocked secrets are denied; missing values require Desktop entry; inspection-only grants do not permit secret use"

func commandSpecs() []commandSpec {
	var specs []commandSpec
	add := func(name, usage, approval, result string, rules ...string) {
		shape := "object"
		if strings.HasPrefix(result, "[] ") {
			shape = "array"
			result = strings.TrimPrefix(result, "[] ")
		}
		if result == "string" {
			shape = "string"
			result = ""
		}
		specs = append(specs, commandSpec{Name: name, Usage: strings.TrimSpace(name + " " + usage), Approval: approval, Result: &resultSpec{Shape: shape, Fields: strings.Fields(result)}, Constraints: rules})
	}
	add("describe", "[COMMAND [SUBCOMMAND]]", "local", "commands[] cli_capabilities[]")
	add("version", "", "local", "app_version protocol_version build_id capabilities[]")
	add("help", "", "local", "string")
	add("status", "", "desktop", "build_match? cli_capabilities[] capabilities[] directory_checked")
	add("workspaces", "", "workspace", "[] id name host_ids")
	add("ls", "", "workspace", "[] id name policy connections[] active_terminals")
	add("k8s clusters", "", "workspace", "[] id workspace_id context namespaces read_policy log_policy scale_policy terminal_policy mutation_policy resources[]?", "requires Desktop "+protocol.KubeCapability, "immutable project bindings; use exact IDs")
	add("k8s list", "CLUSTER_ID NAMESPACE RESOURCE", "cluster_read_policy", "cluster_id namespace resource items[] truncated next_page_token?", "pods|deployments|statefulsets|services by default; --api-version and --group select an explicitly authorized namespaced resource and return metadata only; up to 100 per page; pass next_page_token as --page-token for the same session and query; each page is authorized separately. KUBE_PAGE_EXPIRED: restart from page one; truncated without token: incomplete")
	add("k8s logs", "CLUSTER_ID NAMESPACE POD CONTAINER", "cluster_log_policy", "cluster_id namespace resource text? truncated", "bounded filtered sample only: last hour, 200 lines, 64 KiB; separate approval")
	const streamFields = "id query caller state owner next_after sequence text? truncated gap"
	add("k8s follow", "CLUSTER_ID NAMESPACE POD CONTAINER", "cluster_log_policy", streamFields, "requires k8s-ops-v1; running container; partial tail plus live logs; poll by ID; max 10 min / 4 MiB")
	add("k8s terminal", "CLUSTER_ID NAMESPACE POD CONTAINER", "cluster_terminal_policy", streamFields, "requires k8s-ops-v1; fixed /bin/sh over WebSocket v5; --control includes input consent in the initial request (requires k8s-policy-v2); otherwise request control separately; 10 min / 4 MiB max")
	add("k8s poll", "STREAM_ID [AFTER]", "same_session", streamFields, "logs: pass next_after; gap indicates lost output. Terminal: filtered text screen. Stop on takeover, refusal or interruption.")
	add("k8s control", "STREAM_ID", "input_review", streamFields, "terminal auto|confirm|deny policy applies; control covers this terminal only; poll before sending")
	add("k8s input", "STREAM_ID SEQUENCE", "terminal_owner", streamFields, "read 1-4096 UTF-8 bytes from stdin including any newline; use sequence from poll. Never retry uncertain input.")
	add("k8s close", "STREAM_ID", "same_session", streamFields, "explicitly stop an owned stream; never reconnect implicitly")
	const scaleFields = "id cluster_id namespace deployment before? desired state ready? converged readback?"
	const scaleOutcomes = " State: pending|written|unknown|conflict|rejected|denied|preflight_failed|stopped|interrupted|failed. Only written confirms persistence; readback: ready|progressing|failed|replaced|desired_changed. Only converged confirms replica readiness. Never replay unknown."
	add("k8s scale", "CLUSTER_ID NAMESPACE DEPLOYMENT REPLICAS KEY", "cluster_scale_policy", scaleFields, "requires k8s-ops-v1; scale auto|confirm|deny policy applies; replicas 0..2147483647; unique key [A-Za-z0-9._:-]{1,128}; dry-run before approval; on error check details.scale_state and receipt by key."+scaleOutcomes)
	add("k8s receipt", "(ID | --key KEY)", "workspace", scaleFields, "durable evidence only, not a live read. unknown: check deployment separately, never infer causation or repeat the write."+scaleOutcomes)
	add("k8s get", "CLUSTER_ID NAMESPACE RESOURCE NAME", "cluster_read_policy", "cluster_id namespace resource items[]", "requires k8s-resources-v1; explicit --api-version and --group; resource must be in the binding resources list; metadata summary only, including UID and resource_version")
	for _, operation := range []string{"create", "update", "patch", "delete"} {
		add("k8s "+operation, "CLUSTER_ID NAMESPACE RESOURCE NAME --key KEY", "cluster_mutation_policy", "id query digest uid? version? state readback?", "requires k8s-resources-v1; explicit resource scope and mutation auto|confirm|deny policy; create/update/patch require --file with JSON <=1 MiB; patch uses JSON Merge Patch semantics and a version-guarded update", "dry-run precedes approval; review shows the submitted object, changed fields and before/after digests; UID/resourceVersion rechecked before write; no cluster resources or subresources; unknown writes are never replayed; readback does not establish workload readiness")
	}
	add("k8s mutation-receipt", "(ID | --key KEY)", "workspace", "id query digest uid? version? state readback?", "durable receipt only; unknown requires authorized read-only verification; missing receipt does not authorize replay")
	add("pending", "", "workspace", "items[].kind items[].id items[].state items[].host_id? items[].environment? items[].recovery next_page_token?", "requires desktop "+protocol.PendingCapability, "discovery only; not a transfer of permission or proof of non-execution")
	add("connect", "HOST", "desktop_connection", "id host_id state wait_timed_out error?")
	add("disconnect", "HOST_OR_CONNECTION", "workspace", "id host_id state")
	add("run", "HOST (SCRIPT | --stdin | --file PATH | --sudo-secret KEY --environment ENV -- /absolute/program ARG...)", "host_policy", jobFields,
		"--run-timeout 1ms–24h; --wait-timeout 1ms–120s", fmt.Sprintf("only one stdin source; script <=%d bytes, remote stdin sees EOF", protocol.MaxScriptBytes),
		"sudo requires sudo-exec-v2 and remote /usr/bin/python3 plus sudo permission to run the fixed helper; program argv stays separated; scripts use --stdin or --file and a supported interpreter; --run-as defaults root; --cwd and nonsecret --env are frozen; authentication is isolated from business stdin",
		"--provision-purpose only with sudo and explicit user intent; secrets_saved_only means NOT executed", secretExecutionPolicy)
	add("auth http", "HOST HTTPS_URL --secret KEY --environment ENV", "host_policy_and_secret_review", jobFields,
		"requires credential-use-v1; connects from Desktop using system TLS roots, with no proxy or redirects; host connection identifies project and policy scope, not a tunnel", "--auth bearer|basic; for basic, an account_password entry supplies both fields when --user is omitted; single password values require --user; method, headers and optional body-file are frozen; no credential values in arguments; response <=256 KiB UTF-8; an uncertain request is never replayed", secretExecutionPolicy)
	add("auth postgres", "HOST postgresql://SERVER/DATABASE --secret KEY --environment ENV --statement-file FILE", "host_policy_and_secret_review", jobFields,
		"requires credential-use-v1; PostgreSQL only, direct from Desktop with verified TLS; account_password supplies both fields when --user is omitted; single password values require --user; no URL credentials, query parameters or ambient authentication", "one SQL statement in an explicit transaction; optional --read-only; <=100 rows, <=100 columns, <=256 KiB; commit receipt loss is unknown; never replay to discover its result", secretExecutionPolicy)
	add("jobs", "", "workspace", "items[] next_page_token? recovery?", "use --host and --idempotency-key to reconcile; empty does not permit retry")
	add("job", "ID", "workspace", jobFields, "--timeout requires --wait (1ms–120s)", "--cancel excludes --wait, --timeout, --after, --raw", "cancel only on explicit request")
	add("inspect", "(HOST | --hosts H1,H2) KIND", "host_policy", "[] host state job_id? remote_exit_code? idempotency_key? output? error_code? output_error? recovery? evidence? next_after? wait_timed_out?",
		"kinds: "+strings.Join(protocol.InspectKinds, ", "), "--unit required only for service/logs; --limit 1–200 only for logs/processes", "--hosts max 20, excludes --connection; --parallel requires --hosts", "recover each host by its own key")
	add("secrets request", "[HOST] --file MANIFEST [--wait [--timeout D]]", "secret_review", secretFields,
		"metadata only: environment + items[1..32] with unique key ^[A-Z][A-Z0-9_]{0,63}$, type and purpose (1–240 bytes); no values", "types: text password account_password token api_key private_key certificate file; account_password is provisioned locally in one Desktop form and used by auth http basic or auth postgres",
		"HOST requires target on every item: {kind:env,path:ABS,field:FIELD} or {kind:file,path:ABS}; omit all targets for local storage; file types cannot target env fields; account_password entries use local provisioning", "--timeout requires --wait (1ms–120s); timeout never cancels", "storage or remembered-scope request only; not a prerequisite for execution with an existing key")
	add("secrets list", "[HOST] --environment ENV [--request-id ID | --idempotency-key K --file MANIFEST]", "workspace", secretFields,
		"--wait requires exact lookup; --timeout requires --wait (1ms–120s)", "same host and environment; key lookup requires identical manifest; host overview is not consent")
	add("secrets apply", "HOST --environment ENV (--env ABS --set FIELD=KEY ... | --file ABS --from KEY)", "host_policy_and_secret_review", jobFields,
		"one target only; --set fields must be distinct; --file replaces the entire file", "--provision-purpose allows Desktop to collect missing values in the same review", "follow job; require succeeded and file evidence applied", secretExecutionPolicy)
	add("file get", "HOST ABS", "host_policy", "remote_sha256 text? redacted? saved_sha256? path?", "--binary requires --out and is blocked on protected hosts", fmt.Sprintf("text <=%d bytes; download <=%d bytes", protocol.MaxTextFileBytes, protocol.MaxFileBytes))
	add("file put", "HOST ABS --file LOCAL_OR_DASH", "host_policy", jobFields, "full replacement; guard existing text with --if-sha256 remote_sha256; --binary for artifacts")
	add("file patch", "HOST ABS --file DIFF_OR_DASH", "host_policy", jobFields, "single nonempty UTF-8 unified diff; guard with --if-sha256 remote_sha256; re-read on FILE_CONFLICT")
	add("file rollback", "HOST CHANGE_ID", "host_policy", jobFields, "use file_apply.change_id, not job_id")
	add("report export", "--jobs ID1,ID2", "workspace", "text? path? mode truncated redacted", "up to 20 jobs; --out creates a new file")
	add("term ls", "", "workspace", "[] id host_id state read_allowed input_owner", "--history adds readable archived terminals; no input")
	add("term open", "HOST", "host_policy", screenFields, "auto opens directly; confirm reserves terminal ID and waits up to 120s for Desktop approval; deny stops; timeout retains the original terminal; selects terminal unless --no-use")
	add("term attach", "(HOST NUMBER | HOST#NUMBER | --id ID)", "terminal_policy", screenFields, "prefer ID; use --read-only unless control required; busy/locked: stop")
	add("term screen", "[--id ID]", "terminal_policy", screenFields, "--idle and --timeout require --wait; after handoff read the safe screen first")
	add("term send", "[--id ID] (--line TEXT | --text TEXT | --key KEY | --stdin | --file PATH)", "session_control", "state? terminal? screen? input? wait_timed_out? recovery? status? accepted_bytes? written_bytes? buffered_bytes?", "buffered input returns only a write receipt", "--no-wait excludes --idle and --timeout; --line adds Enter; max 64 KiB", "never replay after timeout or ownership change")
	add("term close", "[--id ID]", "session_control", "id state", "never close a human terminal")
	return specs
}

// Each requires entry is conditional on its flag being used. Positionals
// and value-dependent constraints remain in usage and constraints.
func (s *commandSpec) relationships() {
	switch s.Name {
	case "connect":
		s.Exclusive = [][]string{{"--no-wait", "--timeout"}}
	case "run":
		s.Exclusive = [][]string{{"--async", "--wait-timeout"}, {"--stdin", "--file"}}
		s.Requires = map[string][]string{"--sudo-secret": {"--environment"}, "--environment": {"--sudo-secret"}, "--provision-purpose": {"--sudo-secret"}, "--run-as": {"--sudo-secret"}}
	case "job":
		s.Requires = map[string][]string{"--timeout": {"--wait"}}
		for _, flag := range []string{"--wait", "--timeout", "--after", "--raw"} {
			s.Exclusive = append(s.Exclusive, []string{"--cancel", flag})
		}
	case "inspect":
		s.Requires = map[string][]string{"--parallel": {"--hosts"}}
		s.Exclusive = [][]string{{"--hosts", "--connection"}}
	case "secrets request", "secrets list":
		s.Requires = map[string][]string{"--timeout": {"--wait"}}
		if s.Name == "secrets list" {
			s.Requires["--file"] = []string{"--idempotency-key"}
			s.Requires["--idempotency-key"] = []string{"--file"}
			s.Exclusive = [][]string{{"--request-id", "--idempotency-key"}}
		}
	case "secrets apply":
		s.Requires = map[string][]string{"--file": {"--from"}, "--from": {"--file"}, "--env": {"--set"}, "--set": {"--env"}}
		s.Exclusive = [][]string{{"--file", "--env"}}
	case "file get", "file put", "file patch", "file rollback":
		s.Requires = map[string][]string{"--sudo-secret": {"--environment"}, "--environment": {"--sudo-secret"}, "--run-as": {"--sudo-secret"}}
		if s.Name == "file get" || s.Name == "file put" {
			s.Exclusive = append(s.Exclusive, []string{"--sudo-secret", "--binary"})
		}
		if s.Name == "file get" {
			s.Exclusive = append(s.Exclusive, []string{"--sudo-secret", "--out"})
		}
		if s.Name == "file get" {
			s.Requires["--binary"] = []string{"--out"}
		}
		s.Constraints = append(s.Constraints, "privileged text access requires file-sudo-v1; returns a job receipt including get (read FilePage from job output); writes preserve file backup and evidence; --if-sha256 is mandatory for existing files; unsupported metadata leaves the original intact")
	case "auth http", "auth postgres":
		s.Requires = map[string][]string{"--secret": {"--environment"}, "--environment": {"--secret"}}
	case "term screen":
		s.Requires = map[string][]string{"--timeout": {"--wait"}, "--idle": {"--wait"}}
	case "term send":
		s.Exclusive = [][]string{{"--line", "--text", "--key", "--file", "--stdin"}, {"--no-wait", "--idle"}, {"--no-wait", "--timeout"}}
	}
}

func describeFlags(fs *flag.FlagSet) []flagSpec {
	var out []flagSpec
	fs.VisitAll(func(f *flag.Flag) {
		if f.Name == "input-lease" {
			return
		} // Legacy transport option, not an agent capability.
		v := flagSpec{Name: "--" + f.Name, Usage: f.Usage, Type: "string", Default: f.DefValue}
		if _, ok := f.Value.(repeatableFlag); ok {
			v.Repeatable = true
		}
		if getter, ok := f.Value.(flag.Getter); ok {
			switch getter.Get().(type) {
			case bool:
				v.Type = "bool"
			case time.Duration:
				v.Type = "duration"
			case int:
				v.Type = "int"
			case uint, uint64:
				v.Type = "uint"
			}
		}
		if f.Name == "session" {
			v.Default = ""
		}
		out = append(out, v)
	})
	return out
}

func (c *cli) describe(args []string) error {
	query := strings.Join(args, " ")
	if len(args) > 2 || len(args) > 0 && strings.TrimSpace(query) == "" {
		return invalid("Usage: describe [COMMAND [SUBCOMMAND]]")
	}
	var commands []commandSpec
	for _, spec := range commandSpecs() {
		if query != "" && query != spec.Name && !strings.HasPrefix(spec.Name, query+" ") {
			continue
		}
		if query != "" {
			fs := flag.NewFlagSet(spec.Name, flag.ContinueOnError)
			if new(cli).registerCommand(fs, spec.Name) == nil {
				return fmt.Errorf("Unregistered command: %s", spec.Name)
			}
			spec.Flags = describeFlags(fs)
			spec.relationships()
		} else {
			spec.Constraints, spec.Result = nil, nil
		}
		commands = append(commands, spec)
	}
	if len(commands) == 0 {
		return invalid("Unknown command; see wingsh describe --json")
	}
	global := flag.NewFlagSet("global", flag.ContinueOnError)
	globalFlags(global, new(cli))
	result := map[string]any{"schema_version": 1, "build": buildinfo.Current(), "cli_capabilities": cliCapabilities(), "commands": commands,
		"scope": "local CLI contract, not permission; use status for desktop capabilities; describe COMMAND for flags"}
	if query != "" {
		result["global_flags"] = describeFlags(global)
		result["result_notation"] = "selected JSON paths; ? optional, [] array; for array results paths are relative to each row"
		result["global_constraints"] = []string{"--workspace excludes --all", "--ansi only for terminal open/attach/screen/send", "never pass raw secrets or leases"}
		result["errors"] = map[string]string{"SESSION_REQUIRED": "use one stable --session per conversation", "PERMISSION_DENIED": "stop; check Desktop", "CAPABILITY_UNSUPPORTED": "check status and update; never replay", "REMOTE_EXIT_NONZERO": "remote command failed; inspect remote_exit_code and stderr, do not automatically retry", "REMOTE_STATE_UNKNOWN": "verify_remote", "OUTPUT_NOT_RETAINED": "report_unavailable", "CURSOR_EXPIRED": "use recovery.next_after if provided; disclose gap", "FILE_CONFLICT": "compare current file; keep hash guard"}
		result["recovery"] = map[string]string{"path": "recovery (or each result row); JSON even on nonzero exit", "admission": "not_submitted | accepted | unknown; never replay uncertain work", "order": "wait_for then next_action; respect manual_required and stop on unknown actions", "error": "error.code; output_error is independent of execution"}
	}
	if c.json {
		return c.emit(result, nil)
	}
	encoder := json.NewEncoder(c.out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}
