import type { DesktopMethods, core_SnapshotDomains, protocol_SFTPDropBatch } from "./desktopContract";
import type { Snapshot } from "./types/app";
import type { Host, TestConnectionResult } from "./types/hosts";
import type {
  SFTPDropBatch,
  SFTPDropCommitResult,
  SFTPEntry,
  SFTPListResult,
  SFTPTransferSnapshot,
  SFTPTransferView,
} from "./types/sftp";

type SnapshotWire = DesktopMethods["Snapshot"]["result"]["snapshot"];

type SFTPTransferWire = DesktopMethods["SFTPCancelTransfer"]["result"];

function requiredList<T>(value: T[] | null, field: string): T[] {
  if (!Array.isArray(value)) {
    throw new Error(`Invalid desktop snapshot: ${field} must be an array`);
  }
  return value;
}

export function adaptHost(host: DesktopMethods["SaveHost"]["result"]): Host {
  const { policy, auth_method } = host;
  if (policy !== "auto" && policy !== "deny" && policy !== "confirm") throw new Error("Invalid host policy");
  if (auth_method !== undefined && auth_method !== "" && auth_method !== "password" && auth_method !== "private_key" && auth_method !== "agent" && auth_method !== "keyboard_interactive") throw new Error("Invalid authentication method");
  return { ...host, policy, auth_method, inspect_allow: host.inspect_allow ?? undefined };
}

export function adaptConnectionTest(result: DesktopMethods["ConnectionTest"]["result"]): TestConnectionResult {
  const challenge = result.challenge;
  return { ...result, challenge: challenge && { ...challenge, questions: challenge.questions ?? [], echo: challenge.echo ?? [] } };
}

export function adaptPrivacyDashboard(data: DesktopMethods["PrivacyStats"]["result"]) {
  return { ...data, categories: data.categories ?? [], hosts: data.hosts ?? [], channels: data.channels ?? [],
    series: data.series ?? [], live_events: data.live_events ?? [], guard_events: data.guard_events ?? [] };
}

// A missing optional field in a selected domain clears it. Unselected domains
// retain their previous references, even if the wire DTO contains zero values.
export function adaptSnapshot(snapshot: SnapshotWire, partial?: { previous: Snapshot; domains: core_SnapshotDomains }): Snapshot {
  const keep = (domain: keyof core_SnapshotDomains) => partial && !partial.domains[domain] ? partial.previous : undefined;
  const hosts = keep("hosts");
  const connections = keep("connections");
  const jobs = keep("jobs");
  const workspaces = keep("workspaces");
  const terminals = keep("terminals");
  return {
    sleep_held: snapshot.sleep_held,
    sleep_error: snapshot.sleep_error,
    prune_error: snapshot.prune_error,
    storage_error: snapshot.storage_error,
    privacy: keep("privacy") ? partial?.previous.privacy : snapshot.privacy,
    hosts: hosts?.hosts ?? requiredList(snapshot.hosts, "hosts").map(adaptHost),
    deleted_hosts: hosts?.deleted_hosts ?? requiredList(snapshot.deleted_hosts, "deleted_hosts"),
    approval_grants: hosts?.approval_grants ?? requiredList(snapshot.approval_grants, "approval_grants").map(grant => ({
      ...grant, capabilities: grant.capabilities ?? undefined,
    })),
    connections: connections?.connections ?? requiredList(snapshot.connections, "connections"),
    trust: connections?.trust ?? requiredList(snapshot.trust, "trust"),
    authentication: connections ? connections.authentication : snapshot.authentication?.map(challenge => ({
      ...challenge, questions: challenge.questions ?? [], echo: challenge.echo ?? [],
    })),
    connection_tests: connections ? connections.connection_tests : snapshot.connection_tests?.map(adaptConnectionTest),
    pending_connect_requests: connections ? connections.pending_connect_requests : snapshot.pending_connect_requests ?? undefined,
    pending_terminal_requests: terminals ? terminals.pending_terminal_requests : snapshot.pending_terminal_requests ?? undefined,
    project_secrets: workspaces ? workspaces.project_secrets : snapshot.project_secrets,
    kube_bindings: workspaces ? workspaces.kube_bindings : snapshot.kube_bindings ?? undefined,
    pending_kube: workspaces ? workspaces.pending_kube : snapshot.pending_kube ?? undefined,
    pending_workspace_requests: workspaces ? workspaces.pending_workspace_requests : snapshot.pending_workspace_requests ?? undefined,
    workspaces: workspaces?.workspaces ?? requiredList(snapshot.workspaces, "workspaces").map(workspace => ({
      ...workspace, host_ids: requiredList(workspace.host_ids, "workspaces[].host_ids"),
    })),
    jobs: jobs?.jobs ?? requiredList(snapshot.jobs, "jobs"),
    pending_approvals: jobs?.pending_approvals ?? requiredList(snapshot.pending_approvals, "pending_approvals"),
  };
}

function oneOf<const T extends string>(value: string, allowed: readonly T[], field: string): T {
  const match = allowed.find(item => item === value);
  if (!match) throw new Error(`Invalid SFTP response: unknown ${field} ${value}`);
  return match;
}

const entryTypes = ["file", "dir", "symlink", "other"] as const;

export function adaptSFTPDrop(batch: protocol_SFTPDropBatch): SFTPDropBatch {
  return { ...batch, items: (batch.items ?? []).map(item => ({
    ...item, kind: oneOf(item.kind, entryTypes, "drop item type"),
  })) };
}

export function adaptSFTPList(result: DesktopMethods["SFTPList"]["result"]): SFTPListResult {
  if (!Array.isArray(result.entries)) throw new Error("Invalid SFTP response: entries must be an array");
  const entries = result.entries.map((entry): SFTPEntry => ({
    ...entry,
    type: oneOf(entry.type, entryTypes, "entry type"),
    target_type: entry.target_type ? oneOf(entry.target_type, ["file", "dir", "broken", "other"], "link target type") : undefined,
  }));
  return { ...result, entries };
}

export function adaptSFTPTransfer(view: SFTPTransferWire): SFTPTransferView {
  const conflict = view.conflict;
  return {
    ...view,
    direction: oneOf(view.direction, ["upload", "download"], "direction"),
    scope: oneOf(view.scope, ["file", "directory"], "scope"),
    state: oneOf(view.state, ["queued", "awaiting_conflict", "running", "canceling", "completed", "skipped", "failed", "canceled"], "state"),
    skipped_entries: view.skipped_entries ?? undefined,
    failed_entries: view.failed_entries ?? undefined,
    conflict: conflict && {
      ...conflict,
      kind: oneOf(conflict.kind, ["exists", "non_atomic_overwrite", "case_collision"], "conflict"),
      existing_type: conflict.existing_type ? oneOf(conflict.existing_type, entryTypes, "existing type") : undefined,
    },
  };
}

export function adaptSFTPTransferSnapshot(
  snapshot: DesktopMethods["SFTPTransfers"]["result"],
): SFTPTransferSnapshot {
  if (!Number.isSafeInteger(snapshot.seq) || snapshot.seq < 0) throw new Error("Invalid SFTP snapshot sequence");
  if (!Array.isArray(snapshot.items)) {
    throw new Error("Invalid SFTP response: transfer items must be an array");
  }
  return { seq: snapshot.seq, items: snapshot.items.map(adaptSFTPTransfer) };
}

export function adaptSFTPDropCommitResult(
  result: DesktopMethods["SFTPCommitDrop"]["result"],
): SFTPDropCommitResult {
  return {
    transfers: (result.transfers ?? []).map(adaptSFTPTransfer),
    errors: result.errors ?? undefined,
  };
}
