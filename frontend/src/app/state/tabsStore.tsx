import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useRef,
  type ReactNode,
  type RefObject,
} from "react";
import {
  desktopCall,
  errorText,
  readyConnectionsForHost,
  type Host,
} from "../../api";
import { Modal } from "../../shared/ui/Modal";
import { tr, useI18n, message } from "../../shared/i18n";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
  useTerminalRuntimeStore,
} from "./coreStore";
import {
  discardScopeGuards,
  getScopeGuardStatus,
} from "./stores/dirtyGuardStore";
import {
  registerPrivacyNavigator,
  useNavigationStore,
  type DockMode,
  type MainView,
  type PrivacySubtab,
  type TaskCenterTarget,
} from "./stores/navigationStore";
import {
  resolveActiveSession,
  resolveActiveTerminal,
  useActiveHost,
  useActiveSession,
  useActiveTerminal,
  useMountedSessions,
  useSessionsStore,
  type HostSessionTab,
  type PendingFileClose,
  type SessionCloseFailure,
  type SessionCloseFailureItem,
  type SessionSubView,
} from "./stores/sessionsStore";
import { useCoreEventBridge } from "./useCoreEventBridge";

export {
  registerPrivacyNavigator,
  useActiveHost,
  useActiveSession,
  useActiveTerminal,
  useMountedSessions,
  useNavigationStore,
  useSessionsStore,
  type DockMode,
  type HostSessionTab,
  type MainView,
  type PendingFileClose,
  type PrivacySubtab,
  type SessionCloseFailure,
  type SessionCloseFailureItem,
  type SessionSubView,
  type TaskCenterTarget,
};

export interface SessionActionsValue {
  openNewTerminal: (host: Host, connectionId?: string) => Promise<void>;
  focusOrOpenHost: (host: Host, forceNewTerminal?: boolean) => void;
  requestCloseTerminal: (terminalId: string) => void;
  requestCloseSession: (hostId: string) => void;
  closeSessionTab: (
    hostId: string,
    terminateTerminals?: boolean,
  ) => Promise<void>;
}

const SessionActionsContext = createContext<SessionActionsValue | null>(null);

function CoreEventBridgeHost({
  seenTerminalIdsRef,
  openNewTerminal,
}: {
  seenTerminalIdsRef: RefObject<Set<string>>;
  openNewTerminal: (host: Host, explicitConnId?: string) => Promise<void>;
}) {
  useCoreEventBridge({ seenTerminalIdsRef, openNewTerminal });
  return null;
}

function PendingFileCloseModal({
  closeSessionTab,
}: {
  closeSessionTab: (
    hostId: string,
    terminateTerminals?: boolean,
  ) => Promise<void>;
}) {
  const pendingFileClose = useSessionsStore((s) => s.pendingFileClose);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const { t } = useI18n();
  if (!pendingFileClose) return null;

  return (
    <Modal
      title={t("关闭会话前确认", "Confirm closing session")}
      close={() => useSessionsStore.getState().setPendingFileClose(null)}
      size="sm"
    >
      <div className="dialog-body">
        <p>
          {t(
            "「{host}」有未保存的文件修改。关闭会话将放弃这份草稿。",
            "\"{host}\" has unsaved file changes. Closing the session will discard this draft.",
            { host: hostMap.get(pendingFileClose.hostId)?.name ?? t("此主机", "this host") },
          )}
        </p>
        {pendingFileClose.terminateTerminals && (
          <p className="msg-warn">{t("该主机下的终端也将结束。", "Terminals on this host will also be closed.")}</p>
        )}
      </div>
      <div className="dialog-foot">
        <button
          type="button"
          className="btn"
          onClick={() => {
            useSessionsStore
              .getState()
              .focusSession(
                pendingFileClose.hostId,
                pendingFileClose.returnView ?? "ops",
              );
            useSessionsStore.getState().setPendingFileClose(null);
          }}
        >
          {t("继续编辑", "Keep editing")}
        </button>
        <button
          type="button"
          className="btn danger"
          onClick={() => {
            const { hostId, terminateTerminals } = pendingFileClose;
            const guard = getScopeGuardStatus(`session:${hostId}`);
            useSessionsStore.getState().setPendingFileClose(null);
            // Recheck at confirmation: a file operation may have started since the prompt opened.
            if (guard.busy) {
              useFeedbackStore
                .getState()
                .pushToast(message("文件操作尚未结束，请确认结果后再关闭会话。", "A file operation is still in progress. Wait for it to finish before closing."));
              useSessionsStore
                .getState()
                .focusSession(hostId, pendingFileClose.returnView ?? "ops");
              return;
            }
            discardScopeGuards(`session:${hostId}`);
            discardScopeGuards(`session-files:${hostId}`);
            void closeSessionTab(hostId, terminateTerminals);
          }}
        >
          {t("放弃草稿并关闭", "Discard draft & close")}
        </button>
      </div>
    </Modal>
  );
}

export function TabsProvider({ children }: { children: ReactNode }) {
  const {
    connectHost,
    refresh,
    registerCreatedTerminal,
    unregisterCreatedTerminal,
  } = useCoreActions();

  const seenTerminalIdsRef = useRef<Set<string>>(new Set());

  const openNewTerminal = useCallback(
    async (host: Host, explicitConnId?: string) => {
      useSessionsStore.getState().focusSession(host.id, "terminal");
      const coreData = useCoreDataStore.getState();
      const readyConns = readyConnectionsForHost(
        coreData.snapshot?.connections ?? [],
        host.id,
      );
      const preferred = coreData.expandedConnByHost[host.id];
      const connId =
        explicitConnId ||
        (preferred && readyConns.some((c) => c.id === preferred)
          ? preferred
          : readyConns[0]?.id);
      if (!connId) {
        await connectHost(host, { autoOpenTerminal: true });
        return;
      }
      const { mainView } = useNavigationStore.getState();
      const { sessions, activeSessionId } = useSessionsStore.getState();
      const activeSession = resolveActiveSession(
        mainView,
        sessions,
        activeSessionId,
      );
      const activeTerminal = resolveActiveTerminal(
        activeSession,
        coreData.terminals,
      );
      const activeDims = activeTerminal
        ? useTerminalRuntimeStore.getState().terminalMeta[activeTerminal.id]
        : undefined;
      const cols = Math.max(2, Math.min(400, activeDims?.cols ?? 100));
      const rows = Math.max(2, Math.min(200, activeDims?.rows ?? 30));
      const fb = useFeedbackStore.getState();
      fb.setError("");
      try {
        const created = await desktopCall("TerminalOpen", {
          connection_id: connId,
          columns: cols,
          rows,
        });
        seenTerminalIdsRef.current.add(created.id);
        registerCreatedTerminal(created);
        useSessionsStore.getState().activateCreatedTerminal(host.id, created.id);
        await refresh();
      } catch (e) {
        useFeedbackStore.getState().setError(errorText(e));
      }
    },
    [connectHost, registerCreatedTerminal, refresh],
  );

  const focusOrOpenHost = useCallback(
    (host: Host, forceNewTerminal = false) => {
      useNavigationStore.getState().setSelectedHostForLibrary(host.id);
      const coreData = useCoreDataStore.getState();
      const readyConns = readyConnectionsForHost(
        coreData.snapshot?.connections ?? [],
        host.id,
      );
      if (forceNewTerminal) {
        void openNewTerminal(host);
        return;
      }
      const hostTerms = coreData.terminals.filter((t) => t.host_id === host.id);
      const liveTerm =
        hostTerms.find((t) => t.state === "ready" && t.input_owner === "ai") ??
        hostTerms.find((t) => t.state === "ready" || t.state === "opening");
      if (liveTerm) {
        useSessionsStore.getState().focusSession(host.id, "terminal");
        return;
      }
      if (readyConns.length > 0) {
        void openNewTerminal(host);
        return;
      }
      // Open the host session tab immediately so the user sees session context while connecting.
      useSessionsStore.getState().focusSession(host.id, "terminal");
      if (hostTerms.length === 0) {
        void connectHost(host, { autoOpenTerminal: true });
      }
    },
    [openNewTerminal, connectHost],
  );

  const requestCloseTerminal = useCallback(
    (terminalId: string) => {
      const tv = useCoreDataStore
        .getState()
        .terminals.find((x) => x.id === terminalId);
      if (!tv || tv.state === "closed") {
        unregisterCreatedTerminal(terminalId);
        void desktopCall("TerminalForget", terminalId)
          .then(() => refresh())
          .catch((e) => useFeedbackStore.getState().setError(errorText(e)));
        return;
      }
      if (tv.state === "closing") return;
      const store = useSessionsStore.getState();
      store.focusTerminal(terminalId);
      store.setConfirmCloseTerminalId(terminalId);
    },
    [unregisterCreatedTerminal, refresh],
  );

  const closeSessionTab = useCallback(
    async (hostId: string, terminateTerminals = false) => {
      const pushToast = useFeedbackStore.getState().pushToast;
      const store = useSessionsStore.getState();
      const guard = getScopeGuardStatus(`session:${hostId}`);
      const filesGuard = getScopeGuardStatus(`session-files:${hostId}`);
      const returnView: SessionSubView =
        filesGuard.dirty || filesGuard.busy ? "files" : "ops";
      if (guard.busy) {
        pushToast(message("文件操作尚未结束，请确认结果后再关闭会话。", "A file operation is still in progress. Wait for it to finish before closing."));
        store.focusSession(hostId, returnView);
        return;
      }
      if (guard.dirty) {
        store.setPendingFileClose({ hostId, terminateTerminals, returnView });
        return;
      }
      const id = `session:${hostId}`;
      store.clearCloseConfirmations();

      const terminals = useCoreDataStore.getState().terminals;
      const hostTerms = terminals.filter((t) => t.host_id === hostId);
      for (const t of hostTerms) {
        seenTerminalIdsRef.current.add(t.id);
      }

      if (!terminateTerminals) {
        // Collapse the top-level tab only: keep active TerminalTab instances mounted via mountedSessions
        // so queued TerminalWrite chunks finish draining and xterm scrollback stays intact.
        store.setSessionCloseFailure((cur) =>
          cur?.hostId === hostId ? null : cur,
        );
        store.removeSessionTab(hostId);
        const closedTerms = hostTerms.filter((t) => t.state === "closed");
        if (closedTerms.length > 0) {
          for (const t of closedTerms) {
            unregisterCreatedTerminal(t.id);
            void desktopCall("TerminalForget", t.id).catch(() => {});
          }
          void refresh();
        }
        return;
      }

      // Batch termination: close each terminal independently to completion, refresh backend
      // state, and retain the session tab with retry controls on partial failure.
      store.setClosingSessionHostId(hostId);
      store.setSessionCloseFailure((cur) =>
        cur?.hostId === hostId ? null : cur,
      );
      const failures: SessionCloseFailureItem[] = [];
      try {
        for (const t of hostTerms) {
          const num = t.number ?? 0;
          const label = t.created_by_ai
            ? tr("AI 终端 #{num}", "AI Terminal #{num}", { num })
            : tr("终端 #{num}", "Terminal #{num}", { num });
          try {
            if (t.state === "closed") {
              unregisterCreatedTerminal(t.id);
              await desktopCall("TerminalForget", t.id);
            } else if (t.state !== "closing") {
              await desktopCall("TerminalClose", t.id);
            }
          } catch (e) {
            failures.push({
              terminalId: t.id,
              label,
              message: errorText(e),
            });
          }
        }
      } finally {
        try {
          await refresh();
        } finally {
          useSessionsStore
            .getState()
            .setClosingSessionHostId((cur) => (cur === hostId ? "" : cur));
        }
      }

      if (failures.length > 0) {
        // Keep session open and focused so unclosed terminals (including AI-owned ones) remain visible & retryable.
        const latest = useSessionsStore.getState();
        latest.setSessionCloseFailure({ hostId, items: failures });
        latest.setActiveSessionId(id);
        const nav = useNavigationStore.getState();
        nav.setSelectedHostForLibrary(hostId);
        nav.setMainView("session");
        return;
      }

      const latest = useSessionsStore.getState();
      latest.setSessionCloseFailure((cur) =>
        cur?.hostId === hostId ? null : cur,
      );
      latest.removeSessionTab(hostId);
      pushToast(message("已关闭会话及全部终端", "Closed session and all terminals"));
    },
    [unregisterCreatedTerminal, refresh],
  );

  const requestCloseSession = useCallback(
    (hostId: string) => {
      if (getScopeGuardStatus(`session:${hostId}`).busy) {
        useFeedbackStore
          .getState()
          .pushToast(message("文件操作尚未结束，请确认结果后再关闭会话。", "A file operation is still in progress. Wait for it to finish before closing."));
        useSessionsStore.getState().focusSession(hostId, "ops");
        return;
      }
      const terminals = useCoreDataStore.getState().terminals;
      const activeTerms = terminals.filter(
        (t) =>
          t.host_id === hostId &&
          t.state !== "closed" &&
          t.state !== "closing",
      );
      if (activeTerms.length > 0) {
        const store = useSessionsStore.getState();
        store.focusSession(hostId);
        store.setConfirmCloseSessionHostId(hostId);
        return;
      }
      void closeSessionTab(hostId, false);
    },
    [closeSessionTab],
  );

  const actions = useMemo<SessionActionsValue>(
    () => ({
      openNewTerminal,
      focusOrOpenHost,
      requestCloseTerminal,
      requestCloseSession,
      closeSessionTab,
    }),
    [
      openNewTerminal,
      focusOrOpenHost,
      requestCloseTerminal,
      requestCloseSession,
      closeSessionTab,
    ],
  );

  return (
    <SessionActionsContext.Provider value={actions}>
      <CoreEventBridgeHost
        seenTerminalIdsRef={seenTerminalIdsRef}
        openNewTerminal={openNewTerminal}
      />
      {children}
      <PendingFileCloseModal closeSessionTab={closeSessionTab} />
    </SessionActionsContext.Provider>
  );
}

export function useSessionActions(): SessionActionsValue {
  const ctx = useContext(SessionActionsContext);
  if (!ctx) throw new Error("useSessionActions must be used inside TabsProvider");
  return ctx;
}
