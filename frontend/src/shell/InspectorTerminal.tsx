import { useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { formatAICaller, isMac } from "../api";
import { MAX_TERM_FONT_SIZE, MIN_TERM_FONT_SIZE } from "../app/state/coreStore";
import { useI18n } from "../shared/i18n";

import type { SessionInspectorModel } from "./useSessionInspector";

export function InspectorTerminal({ model }: {
  model: Pick<SessionInspectorModel,
    "action"
    | "expandHostConnection"
    | "pushToast"
    | "termFontSize"
    | "adjustTermFontSize"
    | "activeHost"
    | "openNewTerminal"
    | "readyConns"
    | "busy"
    | "activeTerm"
    | "termHandle"
  >;
}) {
  const { t } = useI18n();
  const [connMenuOpen, setConnMenuOpen] = useState(false);
  const {
    expandHostConnection,
    termFontSize,
    adjustTermFontSize,
    activeHost,
    openNewTerminal,
    readyConns,
    busy,
    activeTerm,
    termHandle,
  } = model;
  return (
    <>
      {/* Section 2: Active Terminal Controls (when viewing a Terminal tab) */}
      {activeTerm && (
        <div className="insp-sec">
          <div className="insp-label">
            <span>
              {activeTerm.number
                ? t("当前终端 #{num}", "Current terminal #{num}", { num: activeTerm.number })
                : t("当前终端", "Current terminal")}
            </span>
          </div>
          {activeTerm.ai_authorized && (
            <div className="footnote">
              {t("协作方：{who}", "Collaborator: {who}", { who: formatAICaller(activeTerm.bound_caller) })}
            </div>
          )}

          <div className="insp-row">
            <span>{t("终端字号", "Font size")}</span>
            <span
              style={{
                display: "inline-flex",
                alignItems: "center",
                gap: "5px",
              }}
            >
              <button
                type="button"
                className="btn sm"
                disabled={termFontSize <= MIN_TERM_FONT_SIZE}
                onClick={() => adjustTermFontSize(termFontSize - 1)}
              >
                -
              </button>
              <span
                className="mono num"
                style={{
                  minWidth: "34px",
                  textAlign: "center",
                  fontSize: "12px",
                }}
              >
                {termFontSize}
              </span>
              <button
                type="button"
                className="btn sm"
                disabled={termFontSize >= MAX_TERM_FONT_SIZE}
                onClick={() => adjustTermFontSize(termFontSize + 1)}
              >
                +
              </button>
            </span>
          </div>
          {readyConns.length > 1 && (
            <div className="insp-row">
              <span>{t("新建终端连接", "New terminal connection")}</span>
              <Popover.Root open={connMenuOpen} onOpenChange={setConnMenuOpen}>
                <Popover.Trigger asChild>
                  <button
                    type="button"
                    className="btn sm"
                    aria-haspopup="menu"
                    aria-label={t("选择连接新建终端", "Choose connection for new terminal")}
                  >
                    {t("选择连接 ▾", "Pick conn ▾")}
                  </button>
                </Popover.Trigger>
                <Popover.Portal>
                  <Popover.Content
                    side="bottom"
                    align="end"
                    sideOffset={4}
                    collisionPadding={8}
                    className="popover-menu radix-popover-surface"
                    role="menu"
                    aria-label={t("选择新建终端使用的连接", "Select connection for new terminal")}
                  >
                    <div className="popover-head">
                      {t("在指定连接上新建终端", "Open new terminal on")}
                    </div>
                    {readyConns.map((c, idx) => (
                      <button
                        key={c.id}
                        type="button"
                        role="menuitem"
                        className="popover-item"
                        onClick={() => {
                          setConnMenuOpen(false);
                          void openNewTerminal(activeHost, c.id);
                        }}
                      >
                        <span>{t("连接 #{n}", "Conn #{n}", { n: idx + 1 })}</span>
                        {c.id === activeTerm.connection_id && (
                          <span className="footnote">{t("当前", "Current")}</span>
                        )}
                      </button>
                    ))}
                  </Popover.Content>
                </Popover.Portal>
              </Popover.Root>
            </div>
          )}
          <div style={{ display: "flex", gap: "10px", flexWrap: "wrap" }}>
            <button
              type="button"
              className="link-btn subtle"
              onClick={() => termHandle?.openSearch()}
            >
              {t("搜索输出 ({key})", "Find in output ({key})", { key: isMac ? "⌘F" : "Ctrl+Shift+F" })}
            </button>
            <button
              type="button"
              className="link-btn subtle"
              onClick={() => termHandle?.resync()}
            >
              {t("重同步屏幕", "Resync screen")}
            </button>
            {readyConns.length > 0 && (
              <button
                type="button"
                className="link-btn subtle"
                disabled={busy}
                onClick={() => void expandHostConnection(activeHost)}
              >
                {t("新增连接", "Add connection")}
              </button>
            )}
          </div>
        </div>
      )}

    </>
  );
}
