import { getLocale, type Locale } from "./store.ts";

export type TranslationVars = Record<string, string | number | undefined>;

// Keep messages as templates until display so existing feedback follows locale changes.
export type DisplayMessage = string | {
  zh: string;
  en: string;
  vars?: Record<string, DisplayMessage | number | undefined>;
} | { backend: string };

export function message(zh: string, en: string, vars?: Record<string, DisplayMessage | number | undefined>): DisplayMessage {
  return { zh, en, vars };
}

export function backendMessage(backend: string): DisplayMessage {
  return { backend };
}

export function renderMessage(value: DisplayMessage, locale: Locale = getLocale()): string {
  if (typeof value === "string") return translateBackendText(value, locale);
  if ("backend" in value) return translateBackendText(value.backend, locale);
  const vars = Object.fromEntries(Object.entries(value.vars ?? {}).map(([key, item]) => [
    key, typeof item === "object" ? renderMessage(item, locale) : item,
  ]));
  return formatTemplate(locale === "en" ? value.en : value.zh, vars);
}

export function formatTemplate(template: string, vars?: TranslationVars): string {
  if (!vars) return template;
  return template.replace(/\{(\w+)\}/g, (match, key: string) => {
    const value = vars[key];
    return value === undefined ? match : String(value);
  });
}

export function tr(zh: string, en: string, vars?: TranslationVars): string {
  const template = getLocale() === "en" ? en : zh;
  return formatTemplate(template, vars);
}

export function formatDateLocale(locale: Locale = getLocale()): string {
  return locale === "en" ? "en-US" : "zh-CN";
}

const EXACT_RISK_MESSAGES: Record<string, string> = {
  "此解释器不在 shell 风险解析范围，须人工审阅":
    "This interpreter is outside shell risk analysis; manual review is required.",
  "脚本无法完整解析，须人工审阅；解析结果不提供只读保证":
    "Script could not be fully parsed; manual review is required and read-only safety is not guaranteed.",
  "文件重定向可能创建或修改文件":
    "File redirection may create or modify files.",
  "重定向涉及 SSH 访问控制文件":
    "Redirection touches SSH access-control files.",
  "进程替换包含额外执行，须检查嵌套命令":
    "Process substitution runs nested commands; inspect carefully.",
  "命令替换包含额外执行，须检查嵌套命令":
    "Command substitution runs nested commands; inspect carefully.",
  "动态命令名称无法静态判定":
    "Dynamic command name cannot be statically determined.",
  "涉及 SSH 访问控制文件":
    "References SSH access-control files.",
  "风险提示超过 128 项，已截断；请完整审阅脚本":
    "More than 128 risk findings (truncated); review the entire script.",
  "未发现已知风险模式；这不代表脚本只读或安全":
    "No known risk patterns detected; this does not guarantee the script is read-only or safe.",
};

const PREFIX_RISK_MESSAGES: Array<[string, string]> = [
  [
    "删除、权限、提权或系统变更命令：",
    "Deletion, permission, privilege escalation, or system-change command: ",
  ],
  [
    "此工具可能改变系统、容器或文件状态：",
    "This tool may modify system, container, or file state: ",
  ],
  [
    "动态执行、嵌入语言或数据库内容需要额外审阅：",
    "Dynamic execution, embedded language, or database command requires extra review: ",
  ],
];

export function translateRiskMessage(message: string, locale: Locale = getLocale()): string {
  if (locale !== "en" || !message) return message;
  const exact = EXACT_RISK_MESSAGES[message];
  if (exact) return exact;
  for (const [prefix, enPrefix] of PREFIX_RISK_MESSAGES) {
    if (message.startsWith(prefix)) {
      return enPrefix + message.slice(prefix.length);
    }
  }
  return message;
}

const EXACT_BACKEND_MESSAGES: Record<string, string> = {
  "请先填写目标地址、端口和用户": "Enter the destination address, port and user first.",
  "代理程序必须是可执行的普通文件（最大 512 MiB）": "Choose a regular executable file up to 512 MiB.",
  "Windows 代理仅支持本机 .exe 程序，请使用绝对路径或系统程序名": "Use a local .exe with an absolute path or a system program name.",
  "未找到代理程序，请使用绝对路径": "Proxy program not found. Use an absolute path.",
  "请在主机设置中核对并信任本机代理程序": "Review and trust the local proxy in host settings.",
  "请在主机设置中核对本机代理程序及参数": "Review the local program and its arguments in host settings.",
  "代理程序或目标已变化，请在主机设置中重新确认": "The proxy or destination has changed. Review it again in host settings.",
  "代理程序已变化，请在主机设置中重新确认": "The proxy binary changed. Review it again in host settings.",
  "代理配置缺失或无法解密，请在主机设置中重新配置": "The proxy configuration is missing or unreadable. Reconfigure it in host settings.",
  "本机代理启动失败，请检查程序及权限": "Failed to start the local proxy. Check the program and permissions.",
  "ProxyCommand 仅支持独立程序与参数，不支持 Shell、变量或重定向": "Use a standalone program and arguments, without shell syntax, variables or redirects.",
  "ProxyCommand 参数禁止包含凭据，请使用代理工具的凭据管理": "Do not put credentials in proxy arguments. Use your proxy tool’s credential manager.",
  "ProxyCommand 仅支持 %h、%p、%r、%n 和 %%": "ProxyCommand only supports %h, %p, %r, %n and %%.",
  "ProxyCommand 目标或原始别名缺失或无效": "Missing or invalid ProxyCommand destination or original alias.",
  "配置文件移除了代理，请先在主机表单手动确认新的连接方式": "This config removes the proxy. Confirm the new route in host settings first.",
  "当前系统尚不支持安全启动代理": "Safe proxy launch is not yet supported on this platform.",
  "此会话的旧项目绑定需要由本机 CLI 重新核验目录": "This session’s existing workspace binding must be reverified by the local CLI.",
  "请求目录与本机调用进程的真实目录不一致；未创建或更改项目绑定": "The reported directory does not match the local caller’s actual directory. The workspace binding was not created or changed.",
  "无法核验本机调用进程的真实目录；请使用匹配的本机 WingSH CLI 并检查进程访问权限": "Cannot verify the local caller’s actual directory. Use a matching local WingSH CLI and check process access permissions.",
  "旧项目绑定与核验后的真实目录不匹配；请从原项目目录操作或在桌面撤销该绑定": "The existing workspace binding does not match the verified directory. Run from the original workspace directory or revoke the binding in the desktop app.",
  "项目访问请求不存在或已过期": "Workspace access request was not found or has expired.",
  "用户拒绝了此 AI 会话的项目访问请求": "Workspace access was denied for this AI session.",
  "请先在 WingSH 桌面授权此 AI 会话访问一个项目": "Authorize this AI session to access a workspace in WingSH.",
  "项目授权与 AI 会话身份不匹配": "Workspace authorization does not match this AI session.",
  "目标不在此 AI 会话获授权的项目内；跨项目访问须在 WingSH 桌面授权": "The target is outside this session’s authorized workspace. Authorize workspace access in WingSH.",
  "项目关联主机已变化，请重新读取": "Workspace hosts have changed. Read again.",
  "项目授权已变化，请重新读取": "Workspace authorization has changed. Read again.",
  "请先在「AI 审批」处理待审批的机密写入申请": "Review pending secret writes in AI Approvals first.",
  "请先在「隐私 → 项目保险库」撤销主机授权或删除相关机密": "Revoke host access or delete the secrets in Privacy → Project Vault first.",
  "项目访问请求已达上限": "Too many workspace access requests.",
  "项目请求与 AI 会话身份不匹配": "Workspace access request does not match this AI session.",

  "原文件哈希已变化": "The original file hash has changed.",
  "当前文件不匹配该变更的写后哈希，拒绝覆盖后续修改": "The current file does not match the post-write hash for this change. Later modifications will not be overwritten.",
  "该主机仍有未决任务，暂不可清理文件备份": "This host still has unresolved jobs. File backups cannot be purged yet.",
  "未决文件任务仍需此备份": "An unresolved file job still needs this backup.",
  "已有文件必须保留原权限": "Existing file permissions must be preserved.",
  "文件已变化，请从头读取": "The file has changed. Read it again from the beginning.",
  "读取期间隐私配置已变化，请重读": "Privacy settings changed during the read. Read the file again.",
  "读取期间主机权限已收回": "Host access was revoked during the read.",
  "文件操作需要 ready 连接": "File operations require a ready connection.",
  "连接信任已变化": "Connection trust has changed.",
  "任务已清理；请勿更换幂等键重放": "The job was purged. Do not replay it with a different idempotency key.",
  "已取消连接测试": "Connection test cancelled",
  "桌面核心正在初始化": "Desktop core is still initializing.",
  "系统通知不可用，请使用打包后的应用": "System notifications are unavailable. Please use the packaged app.",
  "桌面目录选择窗口不可用": "Native folder picker is unavailable.",
  "桌面文件选择窗口不可用": "Native file picker is unavailable.",
  "桌面保存窗口不可用": "Native save dialog is unavailable.",
  "不支持的文件选择类型": "Unsupported file picker type.",
  "排障包超过保存上限": "Diagnostics bundle exceeds the save size limit.",
  "必须指定结构化巡检能力": "A structured inspection capability must be specified.",
  "本地路径无效": "Invalid local path.",
  "本地文件不存在": "Local file does not exist.",
  "跳过符号链接（不跟随上传）": "Skipped symlink (not followed during upload).",
  "不支持上传特殊文件（FIFO/Socket/设备）": "Special files (FIFO/socket/device) cannot be uploaded.",
  "拖放批次已过期或已处理": "Drop batch expired or already processed.",
  "请提供测试连接凭据": "Please provide credentials to test the connection.",
  "服务器拒绝了当前凭据": "Server rejected the provided credentials.",
  "SFTP 操作需要已就绪的 SSH 连接": "An active SSH connection is required for SFTP operations.",
  "Skill 已是当前版本。": "Skill is already up to date.",
  "现有 WingSH Skill 目录是符号链接，请更新链接来源后重试；未改动原目录":
    "Existing WingSH Skill directory is a symlink. Update the symlink target and retry; no changes were made.",
  "Skill 已安装，重新打开 AI 会话后使用。":
    "Skill installed. Reopen your AI session to start using it.",
  "CLI 已安装。": "CLI installed.",
  "CLI 已安装并自动配置 PATH；重新打开终端或 AI 工具后生效。":
    "CLI installed and PATH configured automatically. Reopen your terminal or AI tool to use the change.",
  "CLI 已安装，但自动配置 PATH 失败。":
    "CLI installed, but automatic PATH setup failed.",
  "用户 Shell 尚未找到 wingsh；安装 / 更新 CLI 将自动配置 PATH":
    "Your shell could not find wingsh. Install / Update CLI configures PATH automatically.",
  "用户 PATH 尚未找到 wingsh；安装 / 更新 CLI 将自动配置 PATH":
    "Your user PATH could not find wingsh. Install / Update CLI configures PATH automatically.",
  "用户 Shell 路径必须为绝对路径": "The user shell path must be absolute.",
  "用户 Shell 未返回可识别的检查结果": "The user shell did not return a recognized check result.",
  "用户 Shell 检查结果不完整": "The shell check result is incomplete.",
  "用户 Shell 中的 wingsh 不是绝对路径，请检查同名别名或函数":
    "The shell resolved wingsh to a non-absolute path. Check for a conflicting alias or function.",
  "CLI 安装目录不能包含 PATH 分隔符或换行": "The CLI install directory cannot contain PATH separators or line breaks.",
  "ZDOTDIR 必须为绝对路径": "ZDOTDIR must be an absolute path.",
  "XDG_CONFIG_HOME 必须为绝对路径": "XDG_CONFIG_HOME must be an absolute path.",
  "Shell 配置不是可写普通文件或超过 1 MiB，未执行修改":
    "The shell configuration is not a writable regular file or exceeds 1 MiB. It was not changed.",
  "Shell 配置超过 1 MiB，未执行修改": "The shell configuration exceeds 1 MiB. It was not changed.",
  "WingSH PATH 配置标记不完整，未改动原文件": "The WingSH PATH markers are incomplete. The original file was not changed.",
  "Shell 配置在安装期间发生变化，请重试": "The shell configuration changed during installation. Please retry.",
  "用户 PATH 在安装期间发生变化，请重试": "The user PATH changed during installation. Please retry.",
  "安装包内的 CLI 与桌面端版本不一致，未执行安装":
    "Bundled CLI version does not match the desktop app; installation skipped.",
  "安装包内的 CLI 不是有效的普通文件":
    "Bundled CLI is not a valid regular file.",
  "现有 Skill 不是普通文件，未执行更新":
    "Existing skill is not a regular file; update skipped.",
  "现有 Skill 超过 1 MiB，未执行更新":
    "Existing skill exceeds 1 MiB; update skipped.",
};

const PREFIX_BACKEND_MESSAGES: Array<[string, string]> = [
  ["系统通知不可用: ", "System notifications unavailable: "],
  ["审批通知未送达，请在应用内查看: ", "Approval notification failed to deliver; check inside the app: "],
  ["无法读取本地路径: ", "Unable to read local path: "],
  ["读取 CLI 版本失败: ", "Failed to read CLI version: "],
  ["CLI 未返回可识别的版本信息: ", "CLI did not return a recognized version: "],
  ["无法读取安装包内的 CLI，请使用完整安装包：", "Unable to read bundled CLI; please use the full installer: "],
  ["安装 CLI 失败，原文件未被截断：", "Failed to install CLI (existing file untouched): "],
  ["无法检查用户 Shell：", "Unable to check the user shell: "],
  ["暂不支持自动配置 Shell：", "Automatic setup is not supported for this shell: "],
  ["无法完整读取 Shell 配置，未执行修改：", "Unable to read the entire shell configuration; it was not changed: "],
  ["PATH 配置已保存，但新 Shell 仍未使用已安装的 CLI：", "PATH configuration was saved, but a new shell still selects another CLI: "],
  ["用户 PATH 已保存，但无法通知桌面环境更新：", "User PATH was saved, but the desktop environment could not be notified: "],
];

export function translateBackendText(text: string, locale: Locale = getLocale()): string {
  if (locale !== "en" || !text) return text;
  const exact = EXACT_BACKEND_MESSAGES[text];
  if (exact) return exact;
  const pathSetupFailure = text.match(/^配置 (.+) 失败：([\s\S]+)$/);
  if (pathSetupFailure) return `Failed to configure ${pathSetupFailure[1]}: ${translateBackendText(pathSetupFailure[2], locale)}`;
  for (const [prefix, enPrefix] of PREFIX_BACKEND_MESSAGES) {
    if (text.startsWith(prefix)) {
      return enPrefix + text.slice(prefix.length);
    }
  }
  if (text.startsWith("CLI 已安装；若 AI 提示找不到 wingsh，请将 ") && text.endsWith(" 加入终端 PATH 并重新打开 AI 工具。")) {
    const dir = text.slice("CLI 已安装；若 AI 提示找不到 wingsh，请将 ".length, -" 加入终端 PATH 并重新打开 AI 工具。".length);
    return `CLI installed. If your AI tool cannot find wingsh, add ${dir} to PATH and reopen the AI tool.`;
  }
  if (text.startsWith("Skill 已安装，重新打开 AI 会话后使用。 原 Skill 已备份至 ") && text.endsWith("。")) {
    const backup = text.slice("Skill 已安装，重新打开 AI 会话后使用。 原 Skill 已备份至 ".length, -1);
    return `Skill installed. Reopen your AI session to use it. Previous skill backed up to ${backup}.`;
  }
  return text;
}
