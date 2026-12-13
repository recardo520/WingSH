import type { store_AppPrivacy, privacymodel_Status } from "../../../api/desktopContract";
import { tr } from "../../../shared/i18n";

export interface PrivacyAllowTerm {
  value: string;
  category: "pii" | "network";
  host_id?: string;
}

export interface PrivacyConfig {
  mode: "off" | "rules" | "rules+model";
  scope: "all" | "production" | "selected";
  host_ids: string[];
  redact_secrets: boolean;
  redact_network: boolean;
  redact_pii: boolean;
  model_score: number;
  alias_ttl_hours: number;
  allow_terms: PrivacyAllowTerm[];
  hide_host_meta: boolean;
  custom_terms: string[];
  revision: number;
}

export const ALIAS_TTL_OPTIONS: readonly { value: number; label: string }[] = [
  {
    value: 1,
    get label() {
      return tr("1 小时", "1 hour");
    },
  },
  {
    value: 6,
    get label() {
      return tr("6 小时", "6 hours");
    },
  },
  {
    value: 12,
    get label() {
      return tr("12 小时（默认）", "12 hours (default)");
    },
  },
  {
    value: 24,
    get label() {
      return tr("24 小时", "24 hours");
    },
  },
  {
    value: 72,
    get label() {
      return tr("3 天（72 小时）", "3 days (72 hours)");
    },
  },
  {
    value: 168,
    get label() {
      return tr("7 天（168 小时）", "7 days (168 hours)");
    },
  },
];

export interface ModelStatus {
  state:
    | "not_installed"
    | "installed"
    | "downloading"
    | "verifying"
    | "ready"
    | "error"
    | "unsupported";
  version: string;
  download_bytes: number;
  installed_bytes: number;
  downloaded_bytes: number;
  error?: string;
  detail?: string;
  backend?: string;
  backend_detail?: string;
  cache_bytes?: number;
}

export function modelStateLabel(state: string | undefined): string {
  switch (state) {
    case "not_installed":
      return tr("未安装", "Not installed");
    case "installed":
      return tr("已安装（首次读取时加载）", "Installed (loads on first read)");
    case "downloading":
      return tr("正在下载", "Downloading");
    case "verifying":
      return tr("正在校验并加载", "Verifying & loading");
    case "ready":
      return tr("模型已就绪", "Model ready");
    case "error":
      return tr("模型暂不可用", "Model unavailable");
    case "unsupported":
      return tr("当前平台暂不支持", "Unsupported on this platform");
    default:
      return tr("模型状态未知", "Model status unknown");
  }
}

export const modelStates: Record<ModelStatus["state"], string> = {
  get not_installed() {
    return modelStateLabel("not_installed");
  },
  get installed() {
    return modelStateLabel("installed");
  },
  get downloading() {
    return modelStateLabel("downloading");
  },
  get verifying() {
    return modelStateLabel("verifying");
  },
  get ready() {
    return modelStateLabel("ready");
  },
  get error() {
    return modelStateLabel("error");
  },
  get unsupported() {
    return modelStateLabel("unsupported");
  },
};

export const formatMiB = (bytes: number) =>
  `${(bytes / 1024 / 1024).toFixed(1)} MiB`;

export const defaultPrivacyConfig: PrivacyConfig = {
  mode: "off",
  scope: "all",
  host_ids: [],
  redact_secrets: true,
  redact_network: false,
  redact_pii: false,
  model_score: 0.8,
  alias_ttl_hours: 12,
  allow_terms: [],
  hide_host_meta: false,
  custom_terms: [],
  revision: 0,
};

export function normalizedPayload(c: PrivacyConfig): PrivacyConfig {
  return {
    ...c,
    host_ids: c.scope === "selected" ? [...new Set(c.host_ids)].sort() : [],
  };
}

export function sameDraft(a: PrivacyConfig, b: PrivacyConfig): boolean {
  if (
    a.mode !== b.mode ||
    a.scope !== b.scope ||
    a.redact_secrets !== b.redact_secrets ||
    a.redact_network !== b.redact_network ||
    a.redact_pii !== b.redact_pii ||
    a.model_score !== b.model_score ||
    a.alias_ttl_hours !== b.alias_ttl_hours ||
    JSON.stringify(a.allow_terms) !== JSON.stringify(b.allow_terms) ||
    a.hide_host_meta !== b.hide_host_meta ||
    a.host_ids.length !== b.host_ids.length ||
    a.custom_terms.length !== b.custom_terms.length
  ) {
    return false;
  }
  for (let i = 0; i < a.host_ids.length; i++) {
    if (a.host_ids[i] !== b.host_ids[i]) return false;
  }
  for (let i = 0; i < a.custom_terms.length; i++) {
    if (a.custom_terms[i] !== b.custom_terms[i]) return false;
  }
  return true;
}

export function adaptPrivacyConfig(data: store_AppPrivacy): PrivacyConfig {
  const { mode, scope } = data;
  if (mode !== "off" && mode !== "rules" && mode !== "rules+model") throw new Error("Invalid privacy mode");
  if (scope !== "all" && scope !== "production" && scope !== "selected") throw new Error("Invalid privacy scope");
  const allow_terms = (data.allow_terms ?? []).map((term): PrivacyAllowTerm => {
    const { category } = term;
    if (category !== "pii" && category !== "network") throw new Error("Invalid privacy exception category");
    return { ...term, category };
  });
  return { ...data, mode, scope, allow_terms, custom_terms: data.custom_terms ?? [], host_ids: data.host_ids ?? [] };
}

export function adaptModelStatus(status: privacymodel_Status): ModelStatus {
  const state = status.state;
  if (state !== "not_installed" && state !== "installed" && state !== "downloading" && state !== "verifying" && state !== "ready" && state !== "error" && state !== "unsupported") throw new Error("Invalid model state");
  return { ...status, state };
}
