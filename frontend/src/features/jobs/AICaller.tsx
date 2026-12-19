import { formatAICaller } from "../../api/labels";
import { useI18n } from "../../shared/i18n";
import codex from "../../shared/assets/ai-tools/codex.svg";
import claude from "../../shared/assets/ai-tools/claude-code.svg";
import opencode from "../../shared/assets/ai-tools/opencode.svg";
import antigravity from "../../shared/assets/ai-tools/antigravity.svg";

const icons = new Map([
  ["Codex", codex], ["Claude Code", claude],
  ["OpenCode", opencode], ["Antigravity", antigravity],
]);

export function AICaller({ caller }: { caller?: string }) {
  const { t } = useI18n();
  const name = formatAICaller(caller);
  const icon = icons.get(name);
  return <span className="ai-caller" title={t(
    "工具名称来自运行环境或命令参数，不代表身份已验证。",
    "Tool label from the environment or command options, not a verified identity.",
  )}>
    {icon && <img src={icon} alt="" width="15" height="15" className={name === "Codex" ? "monochrome" : undefined} />}
    {name === "Cursor" && <svg width="15" height="15" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
      <path d="M3 2 18 9l-6 2-2 7Z" />
    </svg>}
    {name}
  </span>;
}
