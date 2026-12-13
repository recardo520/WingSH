import { formatDateLocale, tr } from "../../shared/i18n";

export interface PrivacyCategoryMeta {
  readonly key: "secret" | "host" | "network" | "pii" | "custom";
  readonly label: string;
  readonly desc: string;
  readonly color: string;
}

export const PRIVACY_CATEGORIES: readonly PrivacyCategoryMeta[] = [
  {
    key: "secret",
    get label() {
      return tr("凭据与密钥", "Secrets & Credentials");
    },
    get desc() {
      return tr(
        "API Key · PEM · DSN · Cookie",
        "API Key · PEM · DSN · Cookie",
      );
    },
    color: "var(--pv-amber)",
  },
  {
    key: "host",
    get label() {
      return tr("主机元信息", "Host Metadata");
    },
    get desc() {
      return tr("登录账号 · 指纹 · 密钥路径", "Login · Fingerprint · Key path");
    },
    color: "var(--pv-cyan)",
  },
  {
    key: "network",
    get label() {
      return tr("网络地址", "Network Addresses");
    },
    get desc() {
      return tr(
        "内网 IP · 域名 · URL",
        "Private IP · Domain · URL",
      );
    },
    color: "var(--pv-cyan)",
  },
  {
    key: "pii",
    get label() {
      return tr("个人隐私 PII", "Personal PII");
    },
    get desc() {
      return tr(
        "邮箱 · 手机 · 姓名 · 证件 · 地址",
        "Email · Phone · Name · ID · Address",
      );
    },
    color: "var(--pv-violet)",
  },
  {
    key: "custom",
    get label() {
      return tr("自定义词条", "Custom Terms");
    },
    get desc() {
      return tr("手动配置的专有词条", "Manually configured terms");
    },
    color: "var(--pv-emerald)",
  },
];

export function categoryMeta(key?: string) {
  const found = PRIVACY_CATEGORIES.find((c) => c.key === (key ?? ""));
  if (found) {
    return {
      key: found.key,
      label: found.label,
      desc: found.desc,
      color: found.color,
    };
  }
  return {
    label: key || tr("其他", "Other"),
    desc: tr("受保护内容", "Protected content"),
    color: "var(--pv-cyan)",
  };
}

export function engineLabel(engine?: string, _modelBackend?: string): string {
  switch (engine) {
    case "rule":
      return tr("内置规则", "Built-in rules");
    case "rule+model":
      return tr("规则与模型共同命中", "Rules + model");
    case "model_only":
      return tr("模型独立命中", "Model only");
    case "custom":
      return tr("自定义词", "Custom terms");
    case "mapper":
      return tr("内存映射表", "Memory mapper");
    case "guard":
      return tr("边界守卫", "Boundary guard");
    default:
      return engine || tr("脱敏引擎", "Redaction engine");
  }
}

export function channelLabel(channel?: string): string {
  switch (channel) {
    case "job_output":
      return tr("命令任务输出", "Task output");
    case "terminal":
      return tr("交互终端读屏", "Terminal screen read");
    case "file_read":
      return tr("受控文件读取", "Controlled file read");
    case "pulse":
      return tr("服务器状态采样", "Server telemetry");
    case "report":
      return tr("脱敏排障包导出", "Redacted diagnostics export");
    case "metadata":
      return tr("主机与任务元信息", "Host & task metadata");
    case "job_start":
      return tr("任务提交还原", "Task submit restore");
    case "terminal_write":
      return tr("终端写入还原", "Terminal write restore");
    case "file_write":
      return tr("文件写入还原", "File write restore");
    default:
      return channel || tr("其他通道", "Other channel");
  }
}

export function denyReasonLabel(reason?: string): { tag: string; desc: string } {
  switch (reason) {
    case "unsafe_shell_context":
      return {
        tag: tr("含危险字符", "Unsafe chars"),
        desc: tr(
          "原值含 shell 特殊字符，拒绝直接展开（需走 --env-file）",
          "Original value contains shell metacharacters; direct expansion blocked (use --env-file)",
        ),
      };
    case "cross_host_denied":
      return {
        tag: tr("跨主机拦截", "Cross-host blocked"),
        desc: tr(
          "来源受限凭据代号试图用于非来源主机，已拦截",
          "Source-restricted credential alias used on a different host; blocked",
        ),
      };
    case "target_unprotected":
      return {
        tag: tr("目标未受保护", "Unprotected target"),
        desc: tr(
          "目标主机未启用隐私保护，拒绝还原敏感代号",
          "Target host does not have privacy protection enabled; alias restore blocked",
        ),
      };
    case "category_disabled":
      return {
        tag: tr("类别已关闭", "Category disabled"),
        desc: tr(
          "对应敏感类别保护开关已关闭，拒绝还原代号",
          "Protection for this sensitive category is disabled; alias restore blocked",
        ),
      };
    case "alias_unknown":
      return {
        tag: tr("无效代号", "Unknown alias"),
        desc: tr(
          "代号未知或格式无效，拒绝还原",
          "Alias is unknown or malformed; restore blocked",
        ),
      };
    case "alias_expired":
      return {
        tag: tr("代号已过期", "Alias expired"),
        desc: tr(
          "代号已过期、被淘汰或随应用重启失效，拒绝还原",
          "Alias expired, evicted, or cleared on app restart; restore blocked",
        ),
      };
    case "alias_capacity":
      return {
        tag: tr("容量已满", "Capacity full"),
        desc: tr(
          "内存映射表已达容量上限，该遮挡值不可引用",
          "In-memory alias table reached capacity; masked value cannot be referenced",
        ),
      };
    default:
      return {
        tag: tr("边界拦截", "Guard blocked"),
        desc: tr("边界规则拒绝还原", "Boundary policy denied alias restoration"),
      };
  }
}

export function formatCount(n: number | undefined): string {
  return (n ?? 0).toLocaleString(formatDateLocale());
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

export function formatBucketLabel(bucketStart: string, window: string): string {
  const d = new Date(bucketStart);
  if (Number.isNaN(d.getTime())) return bucketStart;
  if (window === "session") {
    const hh = String(d.getHours()).padStart(2, "0");
    const mm = String(d.getMinutes()).padStart(2, "0");
    return `${hh}:${mm}`;
  }
  const now = new Date();
  if (
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate()
  ) {
    return tr("今日", "Today");
  }
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return `${mm}/${dd}`;
}

export function formatBucketFull(bucketStart: string, window: string): string {
  const d = new Date(bucketStart);
  if (Number.isNaN(d.getTime())) return bucketStart;
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  if (window === "session") {
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${mm}/${dd} ${hh}:${mi}`;
  }
  return `${d.getFullYear()}-${mm}-${dd}`;
}

export function formatShortTime(ts?: string): string {
  if (!ts) return "—";
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  return d.toLocaleString(formatDateLocale(), {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}
