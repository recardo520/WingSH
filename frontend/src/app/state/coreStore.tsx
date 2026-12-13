import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  type ReactNode,
} from "react";
import {
  desktopCall,
  errorText,
  type AuthChallenge,
  type Connection,
  type Host,
  type Snapshot,
  type TerminalView,
  type TrustItem,
  type Workspace,
} from "../../api";
import { useCoreRefresh } from "./useCoreRefresh";
import { ThemeSyncEffect, LanguageSyncEffect } from "./DesktopPreferenceSync";
import { useConnectionFlow } from "./useConnectionFlow";
import { useAirlockStore } from "../../features/privacy/airlockStore";
import { message } from "../../shared/i18n";
import { useCoreDataStore } from "./stores/coreDataStore";
import { useFeedbackStore } from "./stores/feedbackStore";
import {
  DEFAULT_TERM_FONT_SIZE,
  MAX_TERM_FONT_SIZE,
  MIN_TERM_FONT_SIZE,
  usePreferencesStore,
  type ResolvedTheme,
  type ThemeMode,
} from "./stores/preferencesStore";
import {
  MAX_TERMINAL_NAME_LEN,
  formatTerminalLabel,
  useTerminalNamesStore,
} from "../../features/terminal/terminalNamesStore";
import {
  getTerminalHandle,
  registerTerminalHandle,
  useTerminalRuntimeStore,
  type TerminalRuntimeHandle,
} from "../../features/terminal/terminalRuntimeStore";

export {
  DEFAULT_TERM_FONT_SIZE,
  MAX_TERMINAL_NAME_LEN,
  MAX_TERM_FONT_SIZE,
  MIN_TERM_FONT_SIZE,
  formatTerminalLabel,
  getTerminalHandle,
  registerTerminalHandle,
  useAirlockStore,
  useCoreDataStore,
  useFeedbackStore,
  usePreferencesStore,
  useTerminalNamesStore,
  useTerminalRuntimeStore,
  type ResolvedTheme,
  type TerminalRuntimeHandle,
  type ThemeMode,
};

export interface ConnectSession {
  host: Host;
  authHostID?: string;
  mode: "connect" | "expand";
  connectionID: string;
}

export interface PendingConnectTracker {
  hostID: string;
  connectionID: string;
  mode: "connect" | "expand";
  autoOpenTerminal?: boolean;
}

export interface CoreActionsContextValue {
  refresh: () => Promise<Snapshot | null>;
  action: (key: string, fn: () => Promise<unknown>) => Promise<boolean>;
  enableNotifications: () => Promise<void>;
  setConnectSession: (next: ConnectSession | null) => void;
  pendingConnections: {
    get: (id: string) => PendingConnectTracker | undefined;
    track: (entry: PendingConnectTracker) => void;
    forget: (id: string) => void;
  };
  reconcilePendingConnections: (overrideSnapshot?: Snapshot | null) => void;
  completeReadyConnection: (pending: PendingConnectTracker) => void;
  openTrustForHost: (hostID: string) => void;
  openMfaForHost: (hostID: string) => void;
  clearPreferredAuth: () => void;
  connectHost: (
    target: Host,
    opts?: { autoOpenTerminal?: boolean },
  ) => Promise<Connection | null>;
  expandHostConnection: (target: Host) => Promise<Connection | null>;
  onConnectionReadyCallbackRef: React.MutableRefObject<
    | ((
        hostID: string,
        connID: string,
        mode: "connect" | "expand",
        autoOpenTerminal?: boolean,
      ) => void)
    | null
  >;
  registerCreatedTerminal: (tv: TerminalView) => void;
  unregisterCreatedTerminal: (id: string) => void;
}

export interface CoreSnapshotContextValue extends CoreActionsContextValue {
  snapshot: Snapshot | null;
  terminals: TerminalView[];
  terminalsComplete: boolean;
  hostMap: Map<string, Host>;
  loaded: boolean;
  coreOnline: boolean;
  snapshotError: string;
  connectSession: ConnectSession | null;
  expandedConnByHost: Record<string, string>;
  activeTrust: TrustItem | undefined;
  activeChallenge: AuthChallenge | undefined;
}

const CoreSnapshotContext = createContext<CoreSnapshotContextValue | null>(
  null,
);
const CoreActionsContext = createContext<CoreActionsContextValue | null>(null);

export function CoreProvider({ children }: { children: ReactNode }) {
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const terminals = useCoreDataStore((s) => s.terminals);
  const terminalsComplete = useCoreDataStore((s) => s.terminalsComplete);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const expandedConnByHost = useCoreDataStore((s) => s.expandedConnByHost);
  const loaded = useCoreDataStore((s) => s.loaded);
  const coreOnline = useCoreDataStore((s) => s.coreOnline);
  const snapshotError = useCoreDataStore((s) => s.snapshotError);

  const restoredWorkspaceCheckedRef = useRef(false);
  const { refresh, registerCreatedTerminal, unregisterCreatedTerminal } = useCoreRefresh();
  const { connectSession, setConnectSession, pendingConnections, onConnectionReadyCallbackRef,
    completeReadyConnection, reconcilePendingConnections, connectHost, expandHostConnection,
    activeTrust, activeChallenge, openTrustForHost, openMfaForHost, clearPreferredAuth } = useConnectionFlow(snapshot, refresh);

  useEffect(() => {
    if (!snapshot || restoredWorkspaceCheckedRef.current) return;
    restoredWorkspaceCheckedRef.current = true;
    const { activeWorkspaceId, setActiveWorkspaceId } =
      usePreferencesStore.getState();
    if (
      activeWorkspaceId &&
      !snapshot.workspaces?.some((w) => w.id === activeWorkspaceId)
    ) {
      setActiveWorkspaceId("");
    }
  }, [snapshot]);

  const action = useCallback(
    async (key: string, fn: () => Promise<unknown>): Promise<boolean> => {
      const fb = useFeedbackStore.getState();
      fb.addBusy(key);
      fb.setError("");
      try {
        await fn();
        if (!(await refresh())) {
          useFeedbackStore.getState().setError(message(
            "操作已完成，但最新状态读取失败，请刷新状态。",
            "The operation completed, but the latest state could not be loaded. Refresh to check it.",
          ));
        }
        return true;
      } catch (e) {
        useFeedbackStore.getState().setError(errorText(e));
        return false;
      } finally {
        useFeedbackStore.getState().removeBusy(key);
      }
    },
    [refresh],
  );

  const enableNotifications = useCallback(async () => {
    await action("notifications", async () => {
      const fb = useFeedbackStore.getState();
      try {
        fb.dismissNotice("");
        const enabled = await desktopCall("EnableNotifications");
        fb.setNotificationsEnabled(enabled);
        fb.setNotificationError(
          enabled
            ? ""
            : message(
                "未授予系统通知权限，请在系统设置中允许 WingSH 发送通知。",
                "System notification permission was not granted. Please allow WingSH notifications in System Settings.",
              ),
        );
        if (enabled) fb.pushToast(message("已开启系统通知", "System notifications enabled"));
      } catch (e) {
        fb.setNotificationsEnabled(false);
        fb.setNotificationError(errorText(e));
      }
    });
  }, [action]);

  const actionsValue = useMemo<CoreActionsContextValue>(
    () => ({
      refresh,
      action,
      enableNotifications,
      setConnectSession,
      pendingConnections,
      reconcilePendingConnections,
      completeReadyConnection,
      openTrustForHost,
      openMfaForHost,
      clearPreferredAuth,
      connectHost,
      expandHostConnection,
      onConnectionReadyCallbackRef,
      registerCreatedTerminal,
      unregisterCreatedTerminal,
    }),
    [
      refresh,
      action,
      enableNotifications,
      pendingConnections,
      reconcilePendingConnections,
      completeReadyConnection,
      openTrustForHost,
      openMfaForHost,
      clearPreferredAuth,
      connectHost,
      expandHostConnection,
      registerCreatedTerminal,
      unregisterCreatedTerminal,
    ],
  );

  const value = useMemo<CoreSnapshotContextValue>(
    () => ({
      ...actionsValue,
      snapshot,
      terminals,
      terminalsComplete,
      hostMap,
      loaded,
      coreOnline,
      snapshotError,
      connectSession,
      expandedConnByHost,
      activeTrust,
      activeChallenge,
    }),
    [
      actionsValue,
      snapshot,
      terminals,
      terminalsComplete,
      hostMap,
      loaded,
      coreOnline,
      snapshotError,
      connectSession,
      expandedConnByHost,
      activeTrust,
      activeChallenge,
    ],
  );

  return (
    <CoreActionsContext.Provider value={actionsValue}>
      <CoreSnapshotContext.Provider value={value}>
        <ThemeSyncEffect />
        <LanguageSyncEffect />
        {children}
      </CoreSnapshotContext.Provider>
    </CoreActionsContext.Provider>
  );
}

/**
 * Subscribe only to referentially stable core actions & refs (never triggers
 * re-renders on snapshot/terminal/toast/preference updates).
 */
export function useCoreActions(): CoreActionsContextValue {
  const ctx = useContext(CoreActionsContext);
  if (!ctx) throw new Error("useCoreActions must be used inside CoreProvider");
  return ctx;
}

/**
 * Targeted workspace selector subscribing only to workspaces list + activeWorkspaceId.
 */
export function useActiveWorkspace(): Workspace | undefined {
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  return useMemo(
    () => workspaces?.find((w) => w.id === activeWorkspaceId),
    [workspaces, activeWorkspaceId],
  );
}

/**
 * Subscribe only to core snapshot & connection coordination (no re-renders from
 * toasts, busy keys, terminal dimensions, preferences, or airlock cursor).
 */
export function useCoreSnapshot(): CoreSnapshotContextValue {
  const ctx = useContext(CoreSnapshotContext);
  if (!ctx) throw new Error("useCoreSnapshot must be used inside CoreProvider");
  return ctx;
}
