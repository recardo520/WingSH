import { selectedPrivacyAlias } from "../../shared/ui/AliasContextMenu";
import { useState, type ReactNode } from "react";
import * as ContextMenu from "@radix-ui/react-context-menu";
import {
  formatAICaller,
  isMac,
  type Host,
  type TerminalView,
} from "../../api";
import { translateBackendText, useI18n, type DisplayMessage } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";

export function TerminalCollabStrip({
  terminal,
  busy,
  onHumanTakeover,
  onResumeAI,
  onRevokeAI,
  onFocusTerminal,
}: {
  terminal: TerminalView;
  busy: boolean;
  onHumanTakeover: (shield: boolean) => void;
  onResumeAI: () => void;
  onRevokeAI: () => void;
  onFocusTerminal: () => void;
}) {
  const { t } = useI18n();
  const [shieldRead, setShieldRead] = useState(true);
  if (terminal.state !== "ready") return null;

  const aiActive = terminal.control_mode === "ai_active";
  if (!aiActive && terminal.control_mode !== "human_assisting") return null;

  return (
    <div className={`term-ai-strip ${aiActive ? "is-ai" : "is-human"}`}>
      <div className="term-ai-status" role="status">
        <Icon name={aiActive ? "lock" : terminal.ai_read_paused ? "shield" : "eye"} />
        <span>{aiActive ? t(
          "{caller} 正在操作此终端 · 键盘已锁定",
          "{caller} is controlling this terminal · Keyboard locked",
          { caller: formatAICaller(terminal.bound_caller) },
        ) : terminal.ai_read_paused
          ? t("你正在操作 · AI 已暂停查看和输入", "You are in control · AI viewing and input are paused")
          : t("你正在操作 · AI 可查看屏幕，输入已暂停", "You are in control · AI can view the screen; AI input is paused")}</span>
      </div>
      <div className="term-ai-strip-actions">
        {aiActive && (
          <label
            className="term-ai-shield"
            title={t(
              "接管协助输入密码或敏感信息时，暂停 AI 读屏与相关历史补读",
              "Pause AI screen reading and history catch-up while entering passwords or sensitive input",
            )}
          >
            <input type="checkbox" checked={shieldRead} onChange={(e) => setShieldRead(e.target.checked)} />
            {t("接管时暂停 AI 读屏", "Pause AI viewing during takeover")}
          </label>
        )}
        <div className="term-ai-buttons">
          {aiActive ? (
            <button
              type="button"
              className="btn sm primary"
              title={t("临时接管键盘，完成后可让 AI 继续", "Take over the keyboard temporarily, then resume AI")}
              disabled={busy}
              onClick={() => {
                onHumanTakeover(shieldRead);
                requestAnimationFrame(() => onFocusTerminal());
              }}
            >
              {t("我来处理", "Take over")}
            </button>
          ) : (
            <button type="button" className="btn sm primary" disabled={busy} onClick={onResumeAI}>
              {t("让 AI 继续", "Let AI continue")}
            </button>
          )}
          <button
            type="button"
            className="btn sm term-ai-revoke"
            disabled={busy}
            title={t("撤销 AI 控制并禁止它读屏或再次接管", "Revoke AI control and block AI viewing and takeover")}
            onClick={onRevokeAI}
          >
            <Icon name="lock" className="sm" />
            {t("收回并锁定", "Revoke & lock")}
          </button>
        </div>
      </div>
    </div>
  );
}

export function TerminalStatusOverlays({
  host,
  terminal,
  tabNumber,
  hasReadyConn,
  confirmClose,
  busy,
  syncNotice,
  logNotice,
  resizeError,
  readError,
  readStopped,
  onCancelClose,
  onConfirmClose,
  onReconnectNew,
  onForget,
  onDismissSyncNotice,
  onDismissLogNotice,
  onRetryResize,
  onResync,
}: {
  host: Host;
  terminal: TerminalView;
  tabNumber: number;
  hasReadyConn: boolean;
  confirmClose: boolean;
  busy: boolean;
  syncNotice: string;
  logNotice: string;
  resizeError: string;
  readError: string;
  readStopped: boolean;
  onCancelClose: () => void;
  onConfirmClose: () => void;
  onReconnectNew: () => void;
  onForget: () => void;
  onDismissSyncNotice: () => void;
  onDismissLogNotice: () => void;
  onRetryResize: () => void;
  onResync: () => void;
}) {
  const { t, locale } = useI18n();
  return (
    <>
      {confirmClose && (
        <div className="term-overlay warn" role="alert">
          <span>
            {t(
              "关闭活跃终端「{name} #{num}」将终止远端 Shell？",
              'Close active terminal "{name} #{num}" and terminate the remote shell?',
              { name: host.name, num: tabNumber },
            )}
          </span>
          <button type="button" className="btn sm" onClick={onCancelClose}>
            {t("取消", "Cancel")}
          </button>
          <button
            type="button"
            className="btn sm danger"
            disabled={busy}
            onClick={onConfirmClose}
          >
            {t("确认关闭", "Close terminal")}
          </button>
        </div>
      )}

      {terminal.state === "closed" && (
        <div className="term-overlay info" role="status">
          <span>
            {t(
              "该终端会话已结束，保留最后屏幕内容供查阅。",
              "This terminal session has ended. The final screen is preserved for review.",
            )}
          </span>
          <button
            type="button"
            className="btn sm primary"
            disabled={busy}
            onClick={onReconnectNew}
          >
            {hasReadyConn
              ? t("新建终端", "New terminal")
              : t("重连并新开终端", "Reconnect & open terminal")}
          </button>
          <button
            type="button"
            className="btn sm"
            disabled={busy}
            onClick={onForget}
          >
            {t("移除标签", "Remove tab")}
          </button>
        </div>
      )}

      {syncNotice && (
        <div className="term-overlay info" role="status">
          <span>{syncNotice}</span>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("关闭同步提示", "Dismiss sync notice")}
            onClick={onDismissSyncNotice}
          >
            <Icon name="close" className="sm" />
          </button>
        </div>
      )}

      {logNotice && (
        <div className="term-overlay warn" role="status">
          <span>{logNotice}</span>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("关闭录制降级提示", "Dismiss recording notice")}
            onClick={onDismissLogNotice}
          >
            <Icon name="close" className="sm" />
          </button>
        </div>
      )}

      {resizeError && terminal.state === "ready" && (
        <div className="term-overlay warn" role="status">
          <span>{resizeError}</span>
          <button type="button" className="btn sm" onClick={onRetryResize}>
            {t("重试同步", "Retry sync")}
          </button>
        </div>
      )}

      {readError && (
        <div className="term-overlay danger" role="alert">
          <span>{readError}</span>
          <button type="button" className="btn sm" onClick={onResync}>
            {readStopped
              ? t("重新同步屏幕", "Resync screen")
              : t("立即重连同步", "Reconnect sync now")}
          </button>
        </div>
      )}

      {terminal.error && (
        <div className="term-overlay danger" role="alert">
          <span>{translateBackendText(terminal.error.message, locale)}</span>
        </div>
      )}
    </>
  );
}

export function TerminalContextMenu({
  terminal,
  hasSelection,
  getSelection,
  onCopy,
  onPaste,
  onOpenSearch,
  onClear,
  onNotifyError,
  onInspectAlias,
  children,
}: {
  terminal: TerminalView;
  hasSelection: () => boolean;
  getSelection: () => string;
  onCopy: (text: string, label: DisplayMessage) => Promise<void>;
  onPaste: (text: string) => void;
  onOpenSearch: () => void;
  onClear: () => void;
  onNotifyError: (msg: DisplayMessage) => void;
  onInspectAlias: (alias: string) => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const [alias, setAlias] = useState("");
  return (
    <ContextMenu.Root onOpenChange={(open) => { if (open) setAlias(selectedPrivacyAlias(getSelection())); }}>

      <ContextMenu.Trigger asChild>{children}</ContextMenu.Trigger>
      <ContextMenu.Portal>
        <ContextMenu.Content className="ctx-menu" collisionPadding={8}>
          <ContextMenu.Item
            className="ctx-item"
            disabled={!hasSelection()}
            onSelect={() => {
              const sel = getSelection();
              if (sel) void onCopy(sel, t("已复制终端选中文本", "Copied terminal selection"));
            }}
          >
            {t("复制选中内容", "Copy selection")}
          </ContextMenu.Item>
          <ContextMenu.Item
            className="ctx-item"
            disabled={
              terminal.input_owner !== "human" || terminal.state !== "ready"
            }
            onSelect={() => {
              void navigator.clipboard
                ?.readText()
                .then((text) => {
                  if (text) onPaste(text);
                })
                .catch(() => {
                  onNotifyError(
                    t(
                      "无法读取系统剪贴板，请使用快捷键粘贴",
                      "Cannot read clipboard; use keyboard shortcut to paste",
                    ),
                  );
                });
            }}
          >
            {t("粘贴到终端", "Paste to terminal")}
          </ContextMenu.Item>
          {alias && <ContextMenu.Item className="ctx-item" onSelect={() => onInspectAlias(alias)}>
            {t("查看脱敏详情", "View redaction details")}
          </ContextMenu.Item>}
          <ContextMenu.Separator className="ctx-sep" />
          <ContextMenu.Item className="ctx-item" onSelect={onOpenSearch}>
            {t("搜索终端输出 ({shortcut})", "Search terminal output ({shortcut})", {
              shortcut: isMac ? "⌘F" : "Ctrl+Shift+F",
            })}
          </ContextMenu.Item>
          <ContextMenu.Item className="ctx-item" onSelect={onClear}>
            {t("清空当前屏幕显示", "Clear screen")}
          </ContextMenu.Item>
        </ContextMenu.Content>
      </ContextMenu.Portal>
    </ContextMenu.Root>
  );
}
