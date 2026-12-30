import type { AuthMethod, Host } from "./types/hosts";
import type { Job } from "./types/jobs";
import type { TerminalView } from "./types/terminal";

function isEnLocale(): boolean {
  if (typeof document !== "undefined") {
    const attr = document.documentElement?.dataset?.locale || document.documentElement?.lang;
    if (attr) return attr.toLowerCase().startsWith("en");
  }
  try {
    const stored = typeof localStorage !== "undefined" ? localStorage.getItem("wingsh.language") : null;
    if (stored === "en") return true;
    if (stored === "zh-CN") return false;
  } catch {
    // Ignore storage errors.
  }
  if (typeof navigator !== "undefined") {
    const lang = (navigator.languages?.[0] || navigator.language || "").toLowerCase();
    if (lang) return !lang.startsWith("zh");
  }
  return false;
}

export function formatAICaller(caller?: string): string {
  const en = isEnLocale();
  const raw = (caller ?? "").trim();
  switch (raw.toLowerCase()) {
    case "":
    case "unspecified":
      return en ? "Unknown caller" : "未知调用方";
    case "codex":
      return "Codex";
    case "claude":
    case "claude-code":
    case "claude_code":
      return "Claude Code";
    case "cursor":
      return "Cursor";
    case "opencode":
      return "OpenCode";
    case "antigravity":
      return "Antigravity";
    case "desktop":
      return en ? "WingSH Desktop" : "WingSH 桌面端";
    case "cli":
    case "wingsh":
      return "WingSH CLI";
    default:
      return raw;
  }
}

export function inspectionKindLabel(kind?: string): string {
  const en = isEnLocale();
  switch ((kind ?? "").trim()) {
    case "disk":
      return en ? "Disk usage" : "磁盘空间";
    case "memory":
      return en ? "Memory usage" : "内存占用";
    case "service":
      return en ? "Service status" : "服务状态";
    case "pulse":
      return en ? "CPU & load" : "CPU 与系统负载";
    case "logs":
      return en ? "Application logs" : "业务日志";
    case "processes":
      return en ? "Processes" : "进程列表";
    case "containers":
      return en ? "Containers" : "容器列表";
    default:
      return kind?.trim() || (en ? "System inspection" : "系统巡检");
  }
}

export function terminalControlStatus(t: TerminalView, hostPolicy?: string): {
  label: string;
  description: string;
  tone: "live" | "warn" | "muted";
} {
  const en = isEnLocale();
  if (t.state !== "ready") {
    const label = t.state === "closed" ? (en ? "Ended" : "已结束") : connectionLabel(t.state);
    return {
      label,
      description: en ? `Terminal ${label.toLowerCase()}` : `终端${label}`,
      tone: "muted",
    };
  }
  if (hostPolicy === "deny") {
    return {
      label: en ? "AI disabled" : "禁止 AI",
      description: en
        ? "Host policy blocks AI screen reading and control"
        : "主机禁止 AI 读屏与操作",
      tone: "muted",
    };
  }
  if (t.ai_access === "locked") {
    return {
      label: en ? "AI locked" : "AI 已锁定",
      description: en
        ? "Terminal is locked; AI screen reading and takeover are blocked"
        : "终端已锁定，禁止 AI 读屏与接管",
      tone: "muted",
    };
  }
  // ReadAllowed is the saved grant; assistance can temporarily suspend it.
  if (t.control_mode === "human_assisting") {
    return {
      label: en ? "Human assisting" : "人工协助",
      description: t.ai_read_paused
        ? en
          ? "Human assisting; AI input, screen reading, and history catch-up are paused"
          : "人工协助中，AI 输入、读屏与历史补读已暂停"
        : en
          ? "Human assisting; AI input is paused"
          : "人工协助中，AI 输入已暂停",
      tone: "muted",
    };
  }
  if (t.ai_read_paused) {
    return {
      label: en ? "Read paused" : "读屏已暂停",
      description: en ? "AI screen reading is paused" : "AI 读屏已暂停",
      tone: "muted",
    };
  }
  if (t.input_owner === "ai") {
    return {
      label: en ? "AI input" : "AI 输入",
      description: en
        ? "AI controls terminal input; watch live or take over anytime"
        : "AI 正在控制终端输入，可旁观或人工接管",
      tone: "warn",
    };
  }
  if (t.read_allowed) {
    return {
      label: en ? "AI read-only" : "AI 只读",
      description: en
        ? "Human controls input; AI can read the terminal screen"
        : "人工控制输入，AI 可读取终端屏幕",
      tone: "live",
    };
  }
  return {
    label: en ? "Human" : "人工",
    description: en
      ? "Human controls terminal; AI screen reading is not granted"
      : "人工控制终端，未授予 AI 读屏权限",
    tone: "muted",
  };
}

export function connectionLabel(state = "closed") {
  const en = isEnLocale();
  if (state === "closed") return en ? "Disconnected" : "未连接";
  if (state === "failed") return en ? "Connection failed" : "连接失败";
  return labels[state] ?? state;
}

export function authMethodLabel(method?: AuthMethod) {
  const en = isEnLocale();
  switch (method) {
    case "private_key":
      return en ? "Private key" : "私钥认证";
    case "agent":
      return "SSH Agent";
    case "keyboard_interactive":
      return en ? "Interactive MFA" : "交互式 MFA";
    default:
      return en ? "Password" : "密码认证";
  }
}

export const isMac =
  typeof navigator !== "undefined" &&
  /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);

export const isWindows =
  typeof navigator !== "undefined" &&
  /Win/i.test(navigator.platform || navigator.userAgent);

export function jobName(job: Job): string {
  const en = isEnLocale();
  const explicit = job.name?.trim();
  if (explicit) return explicit;
  if (job.file_apply?.path) {
    const clean = job.file_apply.path.replace(/\/+$/, "");
    const base = clean.split("/").pop() || job.file_apply.path;
    const prefix = job.file_apply.delete
      ? en ? "Delete file" : "删除文件"
      : en ? "Edit file" : "修改文件";
    return `${prefix} · ${base}`;
  }
  if (job.inspection?.kind) {
    return `${en ? "Inspect" : "巡检"} · ${inspectionKindLabel(job.inspection.kind)}`;
  }
  return en ? "AI Task" : "AI 执行任务";
}

export const terminal = (state: string) =>
  [
    "succeeded",
    "failed",
    "cancelled",
    "expired",
    "rejected",
    "unknown",
  ].includes(state);

const labelsZh: Record<string, string> = {
  deny: "禁止 AI",
  confirm: "逐条审批",
  auto: "自动执行",
  opening: "打开中",
  connecting: "连接中",
  ready: "已连接",
  awaiting_user_action: "等待确认",
  closing: "关闭中",
  closed: "已关闭",
  failed: "失败",
  pending_approval: "待审批",
  queued: "排队中",
  preparing: "准备中",
  running: "运行中",
  cancelling: "取消中",
  succeeded: "已完成",
  cancelled: "已取消",
  expired: "已过期",
  rejected: "已拒绝",
  unknown: "远端状态未知",
};

const labelsEn: Record<string, string> = {
  deny: "AI disabled",
  confirm: "Ask by default",
  auto: "Auto-run",
  opening: "Opening",
  connecting: "Connecting",
  ready: "Connected",
  awaiting_user_action: "Action required",
  closing: "Closing",
  closed: "Closed",
  failed: "Failed",
  pending_approval: "Pending approval",
  queued: "Queued",
  preparing: "Preparing",
  running: "Running",
  cancelling: "Cancelling",
  succeeded: "Succeeded",
  cancelled: "Cancelled",
  expired: "Expired",
  rejected: "Rejected",
  unknown: "Remote state unknown",
};

export function stateLabel(state: string, locale: "zh-CN" | "en"): string {
  return (locale === "en" ? labelsEn[state] : labelsZh[state]) ?? state;
}

export function hostPolicyLabel(host: Host, locale: "zh-CN" | "en"): string {
  const policy = stateLabel(host.policy, locale);
  const count = host.inspect_allow?.length ?? 0;
  if (host.policy !== "confirm" || !count) return policy;
  return locale === "en"
    ? `${policy} · ${count} read-only ${count === 1 ? "exemption" : "exemptions"}`
    : `${policy} · ${count} 项只读免审`;
}

export const labels: Record<string, string> = new Proxy(labelsZh, {
  get(_target, prop) {
    if (typeof prop !== "string") return undefined;
    return isEnLocale() ? labelsEn[prop] : labelsZh[prop];
  },
  ownKeys() {
    return Object.keys(labelsZh);
  },
  getOwnPropertyDescriptor(_target, prop) {
    if (typeof prop !== "string" || !(prop in labelsZh)) return undefined;
    return {
      configurable: true,
      enumerable: true,
      value: isEnLocale() ? labelsEn[prop] : labelsZh[prop],
    };
  },
});

const terminationLabelsZh: Record<string, string> = {
  natural: "自然退出",
  secrets_saved_only: "机密已保存，未执行",
  user: "用户取消",
  timeout: "运行超时",
  permission_revoked: "权限已撤销",
  host_key_changed: "主机密钥已变化",
  link_lost: "心跳失联",
  control_eof: "控制通道断开",
  output_failed: "输出通道失败",
  start_failed: "启动失败",
  protocol_error: "控制协议异常",
  execution_error: "执行异常",
  evidence_missing: "清理证据缺失",
  app_exit: "应用退出",
  app_restart: "应用重启",
};

const terminationLabelsEn: Record<string, string> = {
  natural: "Normal exit",
  secrets_saved_only: "Secrets saved, job not run",
  user: "Cancelled by user",
  timeout: "Timed out",
  permission_revoked: "Permission revoked",
  host_key_changed: "Host key changed",
  link_lost: "Heartbeat lost",
  control_eof: "Control channel closed",
  output_failed: "Output stream failed",
  start_failed: "Failed to start",
  protocol_error: "Control protocol error",
  execution_error: "Execution error",
  evidence_missing: "Cleanup evidence missing",
  app_exit: "App exited",
  app_restart: "App restarted",
};

export const terminationLabels: Record<string, string> = new Proxy(terminationLabelsZh, {
  get(_target, prop) {
    if (typeof prop !== "string") return undefined;
    return isEnLocale() ? terminationLabelsEn[prop] : terminationLabelsZh[prop];
  },
  ownKeys() {
    return Object.keys(terminationLabelsZh);
  },
  getOwnPropertyDescriptor(_target, prop) {
    if (typeof prop !== "string" || !(prop in terminationLabelsZh)) return undefined;
    return {
      configurable: true,
      enumerable: true,
      value: isEnLocale() ? terminationLabelsEn[prop] : terminationLabelsZh[prop],
    };
  },
});

export function terminationLabel(reason?: string) {
  if (!reason) return isEnLocale() ? "Unknown" : "未知";
  return terminationLabels[reason] ?? reason;
}

export function credentialStatusLabel(status?: string): string {
  const en = isEnLocale();
  switch (status) {
    case "saved":
      return en ? "Saved" : "已记住";
    case "session":
      return en ? "Session only" : "仅本次运行";
    case "needs_update":
      return en ? "Needs update" : "需要更新";
    default:
      return en ? "Not saved" : "未记住";
  }
}

export function credentialKindLabel(kind?: string): string {
  const en = isEnLocale();
  switch (kind) {
    case "passphrase":
      return en ? "Key passphrase" : "私钥解密口令";
    case "private_key":
      return en ? "Private key" : "私钥";
    case "agent":
      return "SSH Agent";
    case "mfa":
      return en ? "Interactive MFA" : "交互式 MFA";
    default:
      return en ? "Login password" : "登录密码";
  }
}

export function connectRequestMethodLabel(method?: string): string {
  const en = isEnLocale();
  switch (method) {
    case "jobs.start":
      return en ? "Run remote command" : "执行远程命令";
    case "file.read":
      return en ? "Read remote file" : "读取远端文件";
    case "file.change.create":
      return en ? "Apply file change" : "提交文件修改";
    case "file.rollback":
      return en ? "Rollback remote file" : "回滚远端文件";
    case "file.upload.start":
    case "file.upload.commit":
      return en ? "Upload remote file" : "上传远端文件";
    case "terminals.open":
      return en ? "Open terminal" : "打开交互终端";
    case "inspect.pulse":
      return en ? "Inspect server status" : "查询服务器状态";
    case "connections.open":
      return en ? "Open SSH connection" : "建立 SSH 连接";
    default:
      return method || (en ? "Remote operation" : "远程操作");
  }
}

export function privacyModeLabel(mode?: string) {
  const en = isEnLocale();
  switch (mode) {
    case "rules":
      return en ? "Built-in rules" : "内置规则";
    case "rules+model":
      return en ? "Rules + Local model" : "规则 + 本地模型";
    default:
      return en ? "Off" : "已关闭";
  }
}
