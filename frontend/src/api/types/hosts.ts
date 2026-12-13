import type { DesktopMethods, protocol_SSHSettings, protocol_Host, protocol_TestConnectionResult, protocol_TestAuthChallenge, core_AuthChallenge, core_ApprovalGrant, protocol_Workspace } from "../desktopContract";
export type HostInput = DesktopMethods["SaveHost"]["args"][0];

export type AuthMethod =
  | ""
  | "password"
  | "private_key"
  | "agent"
  | "keyboard_interactive";

export type SSHSettings = Omit<protocol_SSHSettings, "auth_method"> & { auth_method?: AuthMethod };

export type Host = Omit<protocol_Host, "policy" | "auth_method" | "inspect_allow"> & SSHSettings & {
  policy: "deny" | "confirm" | "auto";
  inspect_allow?: string[];
};
export type {
  core_PrivateKeyInspection as PrivateKeyInspection,
  protocol_Connection as Connection,
  protocol_ConnectRequestItem as ConnectRequestItem,
  protocol_ConnectRequestResult as ConnectRequestResult,
  sshconn_AgentKey as AgentKey,
  core_TrustView as TrustItem,
  store_DeletedHost as DeletedHost,
  core_ConnectionSummary as ConnectionSummary,
} from "../desktopContract";
export type TestAuthChallenge = protocol_TestAuthChallenge & { questions: string[]; echo: boolean[] };
export type TestConnectionResult = protocol_TestConnectionResult & { challenge?: TestAuthChallenge };
export type AuthChallenge = core_AuthChallenge & { questions: string[]; echo: boolean[] };
export type ApprovalGrant = core_ApprovalGrant & { capabilities?: string[] };
export type Workspace = protocol_Workspace & { host_ids: string[] };
