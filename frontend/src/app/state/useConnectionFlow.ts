import { useCallback, useEffect, useRef, useState } from "react";
import { createStore, useStore } from "zustand";
import { connectionForHost, desktopCall, errorText, type Connection, type Host, type Snapshot } from "../../api";
import { backendMessage, message } from "../../shared/i18n";
import { useFeedbackStore } from "./stores/feedbackStore";
import { useCoreDataStore } from "./stores/coreDataStore";
import { useAuthenticationSelection } from "./useAuthenticationSelection";
import type { ConnectSession, PendingConnectTracker, CoreActionsContextValue } from "./coreStore";

// RPC callbacks need synchronous lookup; authentication dialogs must also
// rerender when the tracked connection changes without a new snapshot.
function createPendingConnections() {
  const store = createStore<ReadonlyMap<string, PendingConnectTracker>>(() => new Map());
  const actions = {
    get: (id: string) => store.getState().get(id),
    track: (entry: PendingConnectTracker) => {
      store.setState(new Map(store.getState()).set(entry.connectionID, entry), true);
    },
    forget: (id: string) => {
      const current = store.getState();
      if (!current.has(id)) return;
      const next = new Map(current);
      next.delete(id);
      store.setState(next, true);
    },
  };
  return { store, actions };
}

export function useConnectionFlow(snapshot: Snapshot | null, refresh: CoreActionsContextValue["refresh"]) {
  const [connectSession, setConnectSession] = useState<ConnectSession | null>(
    null,
  );
  const startingConnectionRef = useRef(new Set<string>());
  const [{ store, actions: pendingConnections }] = useState(createPendingConnections);
  const tracked = useStore(store);
  const auth = useAuthenticationSelection(snapshot, tracked, setConnectSession);
  const { openTrustForHost, openMfaForHost } = auth;
  const completedReadyConnIdsRef = useRef(new Set<string>());
  const onConnectionReadyCallbackRef = useRef<
    | ((
        hostID: string,
        connID: string,
        mode: "connect" | "expand",
        autoOpenTerminal?: boolean,
      ) => void)
    | null
  >(null);

  const markExpandedConn = useCallback((hostID: string, connID: string) => {
    useCoreDataStore.getState().markExpandedConn(hostID, connID);
  }, []);

  const completeReadyConnection = useCallback(
    (pending: PendingConnectTracker) => {
      pendingConnections.forget(pending.connectionID);
      if (completedReadyConnIdsRef.current.has(pending.connectionID)) return;
      const completed = completedReadyConnIdsRef.current;
      completed.add(pending.connectionID);
      if (completed.size > 256) {
        const oldest = completed.values().next();
        if (!oldest.done) completed.delete(oldest.value);
      }

      if (pending.mode === "expand") {
        markExpandedConn(pending.hostID, pending.connectionID);
        const hostName =
          useCoreDataStore.getState().hostMap.get(pending.hostID)?.name ??
          pending.hostID;
        useFeedbackStore
          .getState()
          .pushToast(
            message(
              "已为「{name}」新增独立连接",
              "Opened a dedicated connection for \"{name}\"",
              { name: hostName },
            ),
          );
      }
      onConnectionReadyCallbackRef.current?.(
        pending.hostID,
        pending.connectionID,
        pending.mode,
        pending.autoOpenTerminal,
      );
    },
    [markExpandedConn, pendingConnections],
  );

  const reconcilePendingConnections = useCallback(
    (overrideSnapshot?: Snapshot | null) => {
      const snap = overrideSnapshot ?? useCoreDataStore.getState().snapshot;
      if (!snap) return;
      const map = useCoreDataStore.getState().hostMap;
      const fb = useFeedbackStore.getState();

      // CLI connections may start after the GUI approves their waiter. Discover
      // credential prompts from subsequent snapshots, not just the click response.
      for (const conn of snap.connections) {
        if (
          conn.state === "awaiting_user_action" &&
          conn.error?.code === "AUTH_USER_ACTION_REQUIRED" &&
          !pendingConnections.get(conn.id)
        ) {
          pendingConnections.track({
            hostID: conn.host_id,
            connectionID: conn.id,
            mode: "connect",
            autoOpenTerminal: false,
          });
        }
      }

      for (const pending of store.getState().values()) {
        const conn = snap.connections.find((c) => c.id === pending.connectionID);
        if (!conn) continue;
        const hasTrust = snap.trust.some((t) => t.connection_id === conn.id);
        const hasMfa = snap.authentication?.some(
          (a) => a.connection_id === conn.id,
        );
        if (hasTrust || hasMfa) continue;
        if (
          conn.state === "awaiting_user_action" &&
          conn.error?.code === "AUTH_USER_ACTION_REQUIRED"
        ) {
          const target = snap.hosts.find((h) => h.id === pending.hostID);
          if (target) {
            setConnectSession((cur) =>
              cur &&
              cur.connectionID !== conn.id &&
              snap.connections.some(
                (item) =>
                  item.id === cur.connectionID &&
                  (item.state === "connecting" ||
                    item.state === "awaiting_user_action"),
              )
                ? cur
                : {
                    host: target,
                    mode: pending.mode,
                    connectionID: conn.id,
                    authHostID:
                      typeof conn.error?.details?.host_id === "string"
                        ? conn.error.details.host_id
                        : target.id,
                  },
            );
          }
        } else if (["ready", "failed", "closed"].includes(conn.state)) {
          if (conn.state === "ready") completeReadyConnection(pending);
          else pendingConnections.forget(conn.id);
          if (conn.state === "failed") {
            fb.setError(
              message(
                "连接「{name}」失败：{reason}",
                "Failed to connect to \"{name}\": {reason}",
                {
                  name: map.get(pending.hostID)?.name ?? pending.hostID,
                  reason: conn.error
                    ? backendMessage(errorText(conn.error))
                    : message("连接未完成，请重试", "Connection did not complete; please try again"),
                },
              ),
            );
          }
          setConnectSession((cur) =>
            cur?.connectionID === conn.id ? null : cur,
          );
        }
      }
    },
    [completeReadyConnection, pendingConnections, store],
  );

  const connectHost = useCallback(
    async (
      target: Host,
      opts?: { autoOpenTerminal?: boolean },
    ): Promise<Connection | null> => {
      if (startingConnectionRef.current.has(target.id)) return null;
      const curSnapshot = useCoreDataStore.getState().snapshot;
      const existing = connectionForHost(curSnapshot?.connections ?? [], target.id);
      if (existing?.state === "awaiting_user_action") {
        const hasTrust = Boolean(
          curSnapshot?.trust.some((t) => t.connection_id === existing.id),
        );
        const hasMfa = Boolean(
          curSnapshot?.authentication?.some((a) => a.connection_id === existing.id),
        );
        if (hasTrust) {
          openTrustForHost(target.id);
          return existing;
        }
        if (hasMfa) {
          openMfaForHost(target.id);
          return existing;
        }
        if (existing.error?.code === "AUTH_USER_ACTION_REQUIRED") {
          pendingConnections.track({
            hostID: target.id,
            connectionID: existing.id,
            mode: "connect",
            autoOpenTerminal: opts?.autoOpenTerminal,
          });
          setConnectSession({
            host: target,
            mode: "connect",
            connectionID: existing.id,
          });
          return existing;
        }
      }

      startingConnectionRef.current.add(target.id);
      const opKey = `host:${target.id}`;
      const fb = useFeedbackStore.getState();
      fb.addBusy(opKey);
      fb.setError("");
      try {
        const conn = await desktopCall("Connect", target.id, "");
        const tracker: PendingConnectTracker = {
          hostID: target.id,
          connectionID: conn.id,
          mode: "connect",
          autoOpenTerminal: opts?.autoOpenTerminal,
        };
        pendingConnections.track(tracker);
        if (
          conn.state === "awaiting_user_action" &&
          conn.error?.code === "AUTH_USER_ACTION_REQUIRED"
        ) {
          setConnectSession({
            host: target,
            mode: "connect",
            connectionID: conn.id,
          });
        } else if (conn.state === "ready") {
          completeReadyConnection(tracker);
        } else {
          // A ready/failed snapshot may already have landed before Connect resolved.
          reconcilePendingConnections();
        }
        const latest = await refresh();
        reconcilePendingConnections(latest);
        return conn;
      } catch (e) {
        useFeedbackStore.getState().setError(errorText(e));
        return null;
      } finally {
        startingConnectionRef.current.delete(target.id);
        useFeedbackStore.getState().removeBusy(opKey);
      }
    },
    [refresh, pendingConnections, completeReadyConnection, reconcilePendingConnections, openTrustForHost, openMfaForHost],
  );

  const expandHostConnection = useCallback(
    async (target: Host): Promise<Connection | null> => {
      const opKey = `host:${target.id}`;
      const fb = useFeedbackStore.getState();
      fb.addBusy(opKey);
      fb.setError("");
      try {
        const conn = await desktopCall("ExpandTerminalConnection", target.id);
        const tracker: PendingConnectTracker = {
          hostID: target.id,
          connectionID: conn.id,
          mode: "expand",
        };
        pendingConnections.track(tracker);
        if (conn.state === "ready") {
          completeReadyConnection(tracker);
        } else if (
          conn.state === "awaiting_user_action" &&
          conn.error?.code === "AUTH_USER_ACTION_REQUIRED"
        ) {
          setConnectSession({
            host: target,
            mode: "expand",
            connectionID: conn.id,
          });
        } else {
          reconcilePendingConnections();
        }
        const latest = await refresh();
        reconcilePendingConnections(latest);
        return conn;
      } catch (e) {
        useFeedbackStore.getState().setError(errorText(e));
        return null;
      } finally {
        useFeedbackStore.getState().removeBusy(opKey);
      }
    },
    [refresh, pendingConnections, completeReadyConnection, reconcilePendingConnections],
  );

  useEffect(() => {
    reconcilePendingConnections();
  }, [snapshot?.connections, snapshot?.hosts, snapshot?.trust, snapshot?.authentication, reconcilePendingConnections]);

  return { ...auth, connectSession, setConnectSession, pendingConnections, onConnectionReadyCallbackRef,
    completeReadyConnection, reconcilePendingConnections, connectHost, expandHostConnection };
}
