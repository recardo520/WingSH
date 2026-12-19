import type { ApprovalGrant, AuthChallenge, ConnectRequestItem, Connection, DeletedHost, Host, TestConnectionResult, TrustItem, Workspace } from "./hosts";
import type { Job } from "./jobs";
import type { PrivacySummary } from "./privacy";
import type { TerminalAttachRequestItem } from "./terminal";
import type { protocol_WorkspaceAccessRequest } from "../desktopContract";

export interface Snapshot {
  kube_bindings?: import("../desktopContract").protocol_KubeBinding[];
  pending_kube?: import("../desktopContract").protocol_KubeReview[];
  project_secrets?: import("../desktopContract").core_SecretOverview;
  pending_workspace_requests?: WorkspaceAccessRequest[];
  pending_connect_requests?: ConnectRequestItem[];
  pending_terminal_requests?: TerminalAttachRequestItem[];
  connection_tests?: TestConnectionResult[];
  privacy?: PrivacySummary;
  deleted_hosts: DeletedHost[];
  approval_grants: ApprovalGrant[];
  workspaces: Workspace[];
  pending_approvals: Job[];
  authentication?: AuthChallenge[];
  hosts: Host[];
  connections: Connection[];
  jobs: Job[];
  trust: TrustItem[];
  sleep_held: boolean;
  sleep_error?: string;
  prune_error?: string;
  storage_error?: string;
}
export type WorkspaceAccessRequest = protocol_WorkspaceAccessRequest;

export type {
  buildinfo_Info as BuildInfo,
  desktop_InstallResult as InstallResult,
  desktop_SkillDiagnostic as SkillDiagnostic,
  desktop_SkillChange as SkillChange,
} from "../desktopContract";
import type { desktop_Diagnostics } from "../desktopContract";
export type Diagnostics = desktop_Diagnostics & { skills: NonNullable<desktop_Diagnostics["skills"]> };
