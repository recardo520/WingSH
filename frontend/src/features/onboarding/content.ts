import type { MainView } from "../../app/state/stores/navigationStore";

export type TourKind = "intro" | "release";
export type TourCopy = readonly [zh: string, en: string];
export type TourStep = {
  id: string;
  title: TourCopy;
  body: TourCopy;
  note: TourCopy;
  target: string;
  fallback?: string;
  view: MainView;
  sidebar?: boolean;
};

const hostTransfer: TourStep = {
  id: "host-transfer", view: "library", target: "host-transfer",
  title: ["批量导入与导出主机", "Import and export hosts"],
  body: ["选择主机，导出为一个加密 .wingsh 文件。在另一台电脑上选择该文件并输入口令，即可导入。依赖的跳板机会一并导出。", "Export selected hosts to one encrypted .wingsh file, including any required jump hosts. To import them on another computer, select the file and enter its passphrase."],
  note: ["文件包含已保存的密码和私钥，请保管好口令。SSH Agent、硬件密钥和 MFA 仍需目标设备支持。", "The file includes saved passwords and private keys. Keep its passphrase safe. SSH Agent, hardware keys and MFA still need support on the destination."],
};

export const introSteps: readonly TourStep[] = [
  {
    id: "hosts", view: "library", target: "add-host",
    title: ["添加主机", "Add hosts"],
    body: ["点击“添加主机”填写服务器连接信息，也可以通过“导入 / 导出”批量导入。SSH 密码和私钥保存在本机，无需提供给 AI。", "Click Add host to enter server connection details, or use Import / Export to import hosts in bulk. SSH passwords and private keys are stored locally and do not need to be shared with AI."],
    note: ["查看引导不会连接服务器或修改配置。", "This tour does not connect to servers or change settings."],
  },
  {
    id: "projects", view: "library", target: "projects", fallback: "hosts-nav", sidebar: true,
    title: ["项目级主机隔离", "Project-scoped host access"],
    body: ["创建项目并关联主机，然后授权 AI 会话。AI 通过 WingSH 操作服务器时，只能访问当前会话获准使用的项目主机。", "Create a project, assign hosts and authorize an AI session. Through WingSH, the session can only access its authorized project hosts."],
    note: ["这里的项目筛选只切换浏览范围，不会更改 AI 的访问授权。", "The project filter changes what you browse, not what AI is authorized to access."],
  },
  {
    id: "ai", view: "ai-setup", target: "ai-setup", fallback: "ai-nav",
    title: ["配置 AI 接入", "Set up AI access"],
    body: ["在“AI 接入”中安装 CLI，并为使用的 AI 工具安装 WingSH Skill。配置完成后，即可在该工具中让 AI 通过 WingSH 操作服务器。", "Install the CLI and the WingSH Skill for your AI tool from AI setup. Your AI tool can then use WingSH to operate servers."],
    note: ["WingSH 不内置 AI 模型或 Agent。", "WingSH does not include an AI model or agent."],
  },
  {
    id: "permissions", view: "library", target: "host-policy", fallback: "add-host",
    title: ["设置操作权限", "Set operation permissions"],
    body: ["在主机设置中选择 AI 操作权限：自动执行、逐条审批或禁止操作。需要确认后再执行的主机，选择“逐条审批”。", "Choose an AI permission mode in host settings: automatic execution, approval for each operation, or no access. Use approval mode if you want to review operations before they run."],
    note: ["添加主机时可以设置权限，之后也可修改。", "Set permissions when adding a host, or change them later."],
  },
  {
    id: "privacy", view: "privacy", target: "privacy-nav",
    title: ["配置隐私脱敏", "Configure data redaction"],
    body: ["在“隐私防护”中设置脱敏范围和规则。匹配到的服务器 IP、数据库密码、API 密钥等信息会替换为代号；AI 使用代号执行命令时，WingSH 会自动还原。", "Set the scope and rules in Privacy protection. Matching data, such as server IPs, database passwords and API keys, is replaced with aliases. WingSH restores those aliases when AI uses them in commands."],
    note: ["脱敏范围由你的设置决定，并非默认隐藏所有内容。", "Redaction follows your settings; it does not hide all information by default."],
  },
  {
    id: "handoff", view: "history", target: "history-nav",
    title: ["任务记录与终端接管", "Job history and terminal takeover"],
    body: ["在任务页查看 Job 状态和执行记录。需要手动操作时，可以接管 AI 创建的终端，完成后再交还 AI。", "View Job status and execution records on the Jobs page. To operate a terminal manually, take over an AI-created terminal and return control to AI when finished."],
    note: ["接管和交还按钮位于 AI 终端中。", "Takeover and return controls are in the AI terminal."],
  },
];

// Release highlights belong to the shipped version, not to a remote feed.
// Versions without a curated entry get an honest, short orientation instead.
const releaseSteps: Readonly<Record<string, readonly TourStep[]>> = {
  "1.0.2": [hostTransfer],
};

export function stepsFor(kind: TourKind, version: string): readonly TourStep[] {
  if (kind === "intro") return introSteps;
  return releaseSteps[version] ?? [{
    id: "release", view: "library", target: "hosts-nav",
    title: ["功能入口", "Feature navigation"],
    body: ["在主机库管理服务器。左侧导航可进入 AI 接入、隐私防护和任务记录；设置中可重新查看使用引导。", "Manage servers in the host library. Use the sidebar for AI setup, privacy protection and job records. Replay the tour from Settings."],
    note: ["本版本没有单独的新功能引导。", "There is no separate new-feature tour for this version."],
  }];
}
