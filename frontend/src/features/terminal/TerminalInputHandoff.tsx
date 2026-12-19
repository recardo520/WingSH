import { Button, LinkButton } from "../../shared/ui/Controls";
import { desktopCall, type Host, type TerminalView } from "../../api";
import { useCoreActions, useFeedbackStore } from "../../app/state/coreStore";
import { useI18n, message } from "../../shared/i18n";

export function TerminalInputHandoff({ host, terminal, compact = false }: {
  host: Host;
  terminal: TerminalView;
  compact?: boolean;
}) {
  const { t } = useI18n();
  const { action } = useCoreActions();
  const busy = useFeedbackStore((s) => s.busyKeys.has(`term:${terminal.id}`));
  const pushToast = useFeedbackStore((s) => s.pushToast);
  if (terminal.state !== "ready") return null;

  if (terminal.control_mode === "human_assisting") return null;
  if (terminal.control_mode === "ai_active" || terminal.input_owner === "ai") return null;
  if (host.policy === "deny") return compact ? null : <span className="muted">{t("主机禁止 AI 访问", "AI access disabled for this host")}</span>;
  const locked = terminal.ai_access === "locked";
  const title = locked
    ? t("恢复后 AI 可读屏，接管仍遵循主机策略", "Allow AI to read screen again; takeover still follows host policy")
    : t("禁止 AI 在此终端读屏与接管", "Block AI from reading or taking over this terminal");
  const onClick = () => void action(`term:${terminal.id}`, async () => {
    await desktopCall("TerminalSetAIAccess", terminal.id, locked ? "default" : "locked");
    pushToast(locked
      ? message("已恢复本终端 AI 访问，接管仍遵循主机策略", "AI access restored for this terminal; takeover still follows host policy")
      : message("已禁止 AI 访问此终端，无法读屏或接管", "AI blocked on this terminal; cannot read or take over"));
  });
  const label = busy ? t("处理中…", "Working…") : locked ? t("已禁止 · 允许", "Blocked · Allow") : t("禁止 AI", "Block AI");
  const props = { loading: busy, onClick, title };
  return compact
    ? <Button {...props} size="sm">{label}</Button>
    : <LinkButton {...props} tone="subtle">{label}</LinkButton>;
}
