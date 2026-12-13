import { useEffect, useRef, type RefObject } from "react";
import { formatAICaller, type Host, type TerminalView } from "../../api";
import { message } from "../../shared/i18n";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
  useTerminalNamesStore,
} from "./coreStore";
import { useNavigationStore } from "./stores/navigationStore";
import { useSessionsStore, type HostSessionTab } from "./stores/sessionsStore";

/**
 * Decouples reactive backend-to-UI side effects from pure UI stores:
 * - Auto-opens the AI approval drawer when new pending approvals arrive
 * - Prunes saved custom terminal names once a complete terminal list has loaded
 * - Syncs open host sessions with backend hosts/terminals & emits AI takeover toasts
 * - Cleans up stale close confirmations, close failures, and activeSessionId
 * - Wires async `autoOpenTerminal` connect completion callback
 */
export function useCoreEventBridge({
  seenTerminalIdsRef,
  openNewTerminal,
}: {
  seenTerminalIdsRef: RefObject<Set<string>>;
  openNewTerminal: (host: Host, explicitConnId?: string) => Promise<void>;
}): void {
  const hasSnapshot = useCoreDataStore((s) => s.snapshot !== null);
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const pendingApprovals = useCoreDataStore(
    (s) => s.snapshot?.pending_approvals,
  );
  const terminals = useCoreDataStore((s) => s.terminals);
  const terminalsComplete = useCoreDataStore((s) => s.terminalsComplete);
  const loaded = useCoreDataStore((s) => s.loaded);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const { onConnectionReadyCallbackRef } = useCoreActions();

  const mainView = useNavigationStore((s) => s.mainView);
  const sessions = useSessionsStore((s) => s.sessions);
  const activeSessionId = useSessionsStore((s) => s.activeSessionId);
  const confirmCloseTerminalId = useSessionsStore(
    (s) => s.confirmCloseTerminalId,
  );
  const confirmCloseSessionHostId = useSessionsStore(
    (s) => s.confirmCloseSessionHostId,
  );
  const sessionCloseFailure = useSessionsStore((s) => s.sessionCloseFailure);

  const prevControlModeRef = useRef<Map<string, string>>(new Map());
  const initializedTerminalsRef = useRef(false);
  const seenApprovalIdsRef = useRef<Set<string>>(new Set());
  const initializedApprovalsRef = useRef(false);

  // Auto-open the approval drawer when a new pending AI approval arrives during runtime.
  useEffect(() => {
    if (!hasSnapshot) return;
    const pending = pendingApprovals ?? [];
    if (!initializedApprovalsRef.current) {
      initializedApprovalsRef.current = true;
      for (const j of pending) seenApprovalIdsRef.current.add(j.job_id);
      return;
    }
    let newlyArrived = 0;
    for (const j of pending) {
      if (!seenApprovalIdsRef.current.has(j.job_id)) {
        seenApprovalIdsRef.current.add(j.job_id);
        newlyArrived++;
      }
    }
    seenApprovalIdsRef.current = new Set(pending.map(j => j.job_id));
    if (newlyArrived > 0) {
      useNavigationStore.getState().setDockMode("approvals");
    }
  }, [hasSnapshot, pendingApprovals]);

  // Only prune saved custom names once a complete, non-truncated terminal list has loaded.
  useEffect(() => {
    if (!loaded || !hasSnapshot || !terminalsComplete) return;
    const validIds = new Set(terminals.map((t) => t.id));
    useTerminalNamesStore.getState().pruneTerminalNames(validIds);
    for (const id of seenTerminalIdsRef.current) {
      if (!validIds.has(id)) seenTerminalIdsRef.current.delete(id);
    }
  }, [loaded, hasSnapshot, terminalsComplete, terminals]);

  // Sync open host sessions with backend hosts and newly appearing terminals (including AI-opened PTYs).
  useEffect(() => {
    if (!hasSnapshot) return;
    const hostList = hosts ?? [];
    const validHostIds = new Set(hostList.map((h) => h.id));
    const newlyAppeared: TerminalView[] = [];

    for (const t of terminals) {
      if (!validHostIds.has(t.host_id)) continue;
      if (!seenTerminalIdsRef.current.has(t.id)) {
        seenTerminalIdsRef.current.add(t.id);
        newlyAppeared.push(t);
      }
    }

    const isInitialLoad = !initializedTerminalsRef.current;
    if (terminalsComplete && (terminals.length > 0 || hostList.length > 0)) {
      initializedTerminalsRef.current = true;
    }

    // Notify when AI opens a terminal or attaches to an existing human terminal.
    if (!isInitialLoad) {
      const pushToast = useFeedbackStore.getState().pushToast;
      const navigation = useNavigationStore.getState();
      const sessionState = useSessionsStore.getState();
      const current = sessionState.sessions.find((s) => s.id === sessionState.activeSessionId);
      const isVisibleTerminal = (t: TerminalView) => navigation.mainView === "session" &&
        current?.view === "terminal" && current.activeTerminalId === t.id;
      for (const t of newlyAppeared) {
        if (t.created_by_ai && !isVisibleTerminal(t)) {
          const h = hostMap.get(t.host_id);
          const num = t.number && t.number > 0 ? ` #${t.number}` : "";
          pushToast(
            message(
              "AI 在「{host}」打开了交互终端{num}",
              "AI opened terminal{num} on \"{host}\"",
              { host: h?.name ?? t.host_id, num },
            ),
            "ok",
          );
        }
      }
      for (const t of terminals) {
        if (!validHostIds.has(t.host_id)) continue;
        const prev = prevControlModeRef.current.get(t.id);
        if (
          prev === "human" &&
          t.control_mode === "ai_active" &&
          !t.created_by_ai && !isVisibleTerminal(t)
        ) {
          const h = hostMap.get(t.host_id);
          const num = t.number && t.number > 0 ? `#${t.number}` : "";
          const who = formatAICaller(t.bound_caller);
          pushToast(
            message(
              "{who} 已接管「{host}」终端 {num}，可随时点击「我来处理」或「收回并锁定」",
              "{who} took control of terminal {num} on \"{host}\". Click \"Take over\" or \"Reclaim & lock\" anytime.",
              { who, host: h?.name ?? t.host_id, num },
            ),
            "ok",
          );
        }
      }
    }
    if (terminalsComplete) {
      const nextModes = new Map<string, string>();
      for (const t of terminals) {
        if (t.control_mode) nextModes.set(t.id, t.control_mode);
      }
      prevControlModeRef.current = nextModes;
    } else {
      for (const t of terminals) {
        if (t.control_mode) prevControlModeRef.current.set(t.id, t.control_mode);
      }
    }

    useSessionsStore.getState().setSessions((prev) => {
      let changed = false;
      const next: HostSessionTab[] = [];
      const byHost = new Map<string, number>();

      for (const s of prev) {
        if (!validHostIds.has(s.hostId)) {
          changed = true;
          continue;
        }
        const hostTerms = terminals.filter((t) => t.host_id === s.hostId);
        let activeTerminalId = s.activeTerminalId;
        // Reconcile activeTerminalId exclusively when terminalsComplete is true.
        if (
          terminalsComplete &&
          activeTerminalId &&
          !hostTerms.some((t) => t.id === activeTerminalId)
        ) {
          activeTerminalId =
            hostTerms.find(
              (t) => t.state === "ready" || t.state === "opening",
            )?.id ?? hostTerms[0]?.id;
          changed = true;
        }
        const updated =
          activeTerminalId !== s.activeTerminalId
            ? { ...s, activeTerminalId }
            : s;
        byHost.set(updated.hostId, next.length);
        next.push(updated);
      }

      // Auto-register a Host Session whenever a new backend terminal appears (e.g. AI-opened PTY or restored session).
      for (const t of newlyAppeared) {
        const shouldOpenSession =
          !isInitialLoad || t.state !== "closed" || t.created_by_ai;
        if (!shouldOpenSession) continue;

        const existingIdx = byHost.get(t.host_id);
        if (existingIdx === undefined) {
          byHost.set(t.host_id, next.length);
          next.push({
            id: `session:${t.host_id}`,
            hostId: t.host_id,
            view: "terminal",
            activeTerminalId: t.id,
          });
          changed = true;
        } else if (!next[existingIdx].activeTerminalId) {
          next[existingIdx] = {
            ...next[existingIdx],
            activeTerminalId: t.id,
          };
          changed = true;
        }
      }

      return changed ? next : prev;
    });
  }, [
    hasSnapshot,
    hosts,
    terminals,
    terminalsComplete,
    hostMap,
    seenTerminalIdsRef,
  ]);

  // Keep activeSessionId valid when sessions are closed or pruned.
  useEffect(() => {
    if (!hasSnapshot) return;
    if (activeSessionId && !sessions.some((s) => s.id === activeSessionId)) {
      const fallback = sessions[sessions.length - 1]?.id ?? "";
      useSessionsStore.getState().setActiveSessionId(fallback);
      if (!fallback && mainView === "session") {
        useNavigationStore.getState().setMainView("library");
      }
    }
  }, [hasSnapshot, sessions, activeSessionId, mainView]);

  useEffect(() => {
    if (!hasSnapshot) return;
    const nav = useNavigationStore.getState();
    if (nav.selectedHostForLibrary && !hostMap.has(nav.selectedHostForLibrary)) nav.setSelectedHostForLibrary("");
    if (nav.mainView === "session" && !useSessionsStore.getState().sessions.length) nav.setMainView("library");
  }, [hasSnapshot, hosts, hostMap]);

  // Clear stale close confirmations when terminals/hosts change.
  // Only treat an omitted terminal as vanished when the terminal list is complete.
  useEffect(() => {
    if (!confirmCloseTerminalId) return;
    const found = terminals.find((t) => t.id === confirmCloseTerminalId);
    const explicitlyClosed = Boolean(
      found && (found.state === "closed" || found.state === "closing"),
    );
    const confirmedVanished = terminalsComplete && !found;
    if (explicitlyClosed || confirmedVanished) {
      useSessionsStore.getState().setConfirmCloseTerminalId("");
    }
  }, [terminals, terminalsComplete, confirmCloseTerminalId]);

  useEffect(() => {
    if (
      confirmCloseSessionHostId &&
      !sessions.some((s) => s.hostId === confirmCloseSessionHostId)
    ) {
      useSessionsStore.getState().setConfirmCloseSessionHostId("");
    }
  }, [sessions, confirmCloseSessionHostId]);

  // Clear close-failure notice automatically once all remaining terminals on that host have closed/vanished.
  useEffect(() => {
    if (!sessionCloseFailure) return;
    const stillOpen = sessionCloseFailure.items.filter((item) => {
      const found = terminals.find((t) => t.id === item.terminalId);
      if (found) return found.state !== "closed";
      // When the list is incomplete, assume an omitted terminal may still be open.
      return !terminalsComplete;
    });
    if (stillOpen.length === 0) {
      useSessionsStore.getState().clearSessionCloseFailure();
    }
  }, [terminals, terminalsComplete, sessionCloseFailure]);

  // When an async connect finishes with autoOpenTerminal=true, open a terminal automatically.
  useEffect(() => {
    onConnectionReadyCallbackRef.current = (
      hostID,
      connID,
      mode,
      autoOpenTerminal,
    ) => {
      if (mode === "connect" && autoOpenTerminal) {
        const target = useCoreDataStore.getState().hostMap.get(hostID);
        if (target) {
          void openNewTerminal(target, connID);
        }
      }
    };
    return () => {
      onConnectionReadyCallbackRef.current = null;
    };
  }, [onConnectionReadyCallbackRef, openNewTerminal]);
}
