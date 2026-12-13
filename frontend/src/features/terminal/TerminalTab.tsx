import { memo, useState } from "react";
import {
  desktopCall,
  readyConnectionsForHost,
  type Host,
  type TerminalView,
} from "../../api";
import {
  registerTerminalHandle,
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
  usePreferencesStore,
  useTerminalRuntimeStore,
  type TerminalRuntimeHandle,
} from "../../app/state/coreStore";
import { useNavigationStore, useSessionActions, useSessionsStore } from "../../app/state/tabsStore";
import { useI18n, type DisplayMessage, message } from "../../shared/i18n";
import {
  TerminalCollabStrip,
  TerminalContextMenu,
  TerminalStatusOverlays,
} from "./TerminalOverlays";
import { TerminalSearchBar } from "./TerminalSearchBar";
import { useTerminalStream } from "./useTerminalStream";
import { useTerminalXterm } from "./useTerminalXterm";

export const TerminalTab = memo(function TerminalTab({
  host,
  terminal,
  visible,
}: {
  host: Host;
  terminal: TerminalView;
  visible: boolean;
}) {
  const hasReadyConn = useCoreDataStore(
    (s) => readyConnectionsForHost(s.snapshot?.connections ?? [], host.id).length > 0,
  );
  const { refresh, action, unregisterCreatedTerminal } = useCoreActions();
  const termBusy = useFeedbackStore((s) => s.busyKeys.has(`term:${terminal.id}`));
  const copyText = useFeedbackStore((s) => s.copyText);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const termFontSize = usePreferencesStore((s) => s.termFontSize);
  const adjustTermFontSize = usePreferencesStore((s) => s.adjustTermFontSize);
  const resolvedTheme = usePreferencesStore((s) => s.resolvedTheme);
  const updateTerminalDims = useTerminalRuntimeStore((s) => s.updateTerminalDims);
  const confirmClose = useSessionsStore(
    (s) => s.confirmCloseTerminalId === terminal.id,
  );
  const setConfirmCloseTerminalId = useSessionsStore(
    (s) => s.setConfirmCloseTerminalId,
  );
  const { openNewTerminal } = useSessionActions();

  const [resyncNonce, setResyncNonce] = useState(0);

  return (
    <TerminalViewport
      key={`${terminal.id}:${resyncNonce}`}
      host={host}
      terminal={terminal}
      visible={visible}
      tabNumber={terminal.number ?? 0}
      fontSize={termFontSize}
      resolvedTheme={resolvedTheme}
      hasReadyConn={hasReadyConn}
      confirmClose={confirmClose}
      busy={termBusy}
      onCancelClose={() => setConfirmCloseTerminalId("")}
      onConfirmClose={() => {
        setConfirmCloseTerminalId("");
        void action(`term:${terminal.id}`, async () => {
          await desktopCall("TerminalClose", terminal.id);
          pushToast(message("已关闭终端会话", "Terminal session closed"));
        });
      }}
      onForget={() => {
        void action(`term:${terminal.id}`, async () => {
          unregisterCreatedTerminal(terminal.id);
          await desktopCall("TerminalForget", terminal.id);
        });
      }}
      onReconnectNew={() => void openNewTerminal(host)}
      onHumanTakeover={(shield) => {
        void action(`term:${terminal.id}`, async () => {
          await desktopCall("TerminalHumanTakeover", terminal.id, shield);

        });
      }}
      onResumeAI={() => {
        void action(`term:${terminal.id}`, async () => {
          await desktopCall("TerminalResumeAI", terminal.id);

        });
      }}
      onRevokeAI={() => {
        void action(`term:${terminal.id}`, async () => {
          await desktopCall("TerminalRevokeAI", terminal.id);

        });
      }}
      onAdjustFont={adjustTermFontSize}
      onResync={() => setResyncNonce((n) => n + 1)}
      onRefresh={refresh}
      onCopy={copyText}
      onNotifyError={(msg) => pushToast(msg, "error")}
      registerHandle={registerTerminalHandle}
      updateDims={updateTerminalDims}
    />
  );
});

function TerminalViewport({
  host,
  terminal,
  visible,
  tabNumber,
  fontSize,
  resolvedTheme,
  hasReadyConn,
  confirmClose,
  busy,
  onCancelClose,
  onConfirmClose,
  onForget,
  onReconnectNew,
  onHumanTakeover,
  onResumeAI,
  onRevokeAI,
  onAdjustFont,
  onResync,
  onRefresh,
  onCopy,
  onNotifyError,
  registerHandle,
  updateDims,
}: {
  host: Host;
  terminal: TerminalView;
  visible: boolean;
  tabNumber: number;
  fontSize: number;
  resolvedTheme: "light" | "dark";
  hasReadyConn: boolean;
  confirmClose: boolean;
  busy: boolean;
  onCancelClose: () => void;
  onConfirmClose: () => void;
  onForget: () => void;
  onReconnectNew: () => void;
  onHumanTakeover: (shield: boolean) => void;
  onResumeAI: () => void;
  onRevokeAI: () => void;
  onAdjustFont: (next: number) => void;
  onResync: () => void;
  onRefresh: () => Promise<unknown>;
  onCopy: (text: string, label: DisplayMessage) => Promise<void>;
  onNotifyError: (msg: DisplayMessage) => void;
  registerHandle: (id: string, handle: TerminalRuntimeHandle | null) => void;
  updateDims: (id: string, cols: number, rows: number) => void;
}) {
  const { t } = useI18n();
  const {
    containerRef,
    termRef,
    stateRef,
    visibleRef,
    lastSentSizeRef,
    applyingOutputRef,
    sizeSyncGateRef,
    syncSize,
    resizeError,
    pasteIntoTerminal,
    focusTerminal,
    clearTerminal,
    search,
  } = useTerminalXterm({
    terminal,
    visible,
    fontSize,
    resolvedTheme,
    onAdjustFont,
    onResync,
    onRefresh,
    onCopy,
    onNotifyError,
    registerHandle,
    updateDims,
  });

  const {
    syncNotice,
    dismissSyncNotice,
    logNotice,
    dismissLogNotice,
    readError,
    readStopped,
  } = useTerminalStream({
    terminalId: terminal.id,
    visible,
    termRef,
    stateRef,
    visibleRef,
    lastSentSizeRef,
    applyingOutputRef,
    sizeSyncGateRef,
    syncSize,
    onRefresh,
  });

  return (
    <div
      className="terminal-keepalive"
      aria-label={t("{name} 终端 #{num}", "{name} terminal #{num}", {
        name: host.name,
        num: tabNumber,
      })}
      hidden={!visible}
    >
      <TerminalCollabStrip
        terminal={terminal}
        busy={busy}
        onHumanTakeover={onHumanTakeover}
        onResumeAI={onResumeAI}
        onRevokeAI={onRevokeAI}
        onFocusTerminal={focusTerminal}
      />

      {/* Terminal canvas with floating overlays inside the frame */}
      <div
        className={`xterm-frame ${terminal.input_owner === "ai" ? "ai-owned" : ""}`}
      >
        <div className="term-float-stack">
          <TerminalSearchBar search={search} />
          <TerminalStatusOverlays
            host={host}
            terminal={terminal}
            tabNumber={tabNumber}
            hasReadyConn={hasReadyConn}
            confirmClose={confirmClose}
            busy={busy}
            syncNotice={syncNotice}
            logNotice={logNotice}
            resizeError={resizeError}
            readError={readError}
            readStopped={readStopped}
            onCancelClose={onCancelClose}
            onConfirmClose={onConfirmClose}
            onReconnectNew={onReconnectNew}
            onForget={onForget}
            onDismissSyncNotice={dismissSyncNotice}
            onDismissLogNotice={dismissLogNotice}
            onRetryResize={() => syncSize(true)}
            onResync={onResync}
          />
        </div>

        <TerminalContextMenu
          terminal={terminal}
          hasSelection={() => Boolean(termRef.current?.hasSelection())}
          getSelection={() => termRef.current?.getSelection() ?? ""}
          onInspectAlias={(alias) => useNavigationStore.getState().openPrivacyMapping(alias, host.id, { terminalId: terminal.id })}
          onCopy={onCopy}
          onPaste={pasteIntoTerminal}
          onOpenSearch={search.openSearch}
          onClear={clearTerminal}
          onNotifyError={onNotifyError}
        >
          <div
            className="xterm-host"
            ref={containerRef}
            onClick={focusTerminal}
          />
        </TerminalContextMenu>
      </div>
    </div>
  );
}
