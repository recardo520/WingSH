import { useMemo } from "react";
import { create } from "zustand";
import type { Host, TerminalView } from "../../../api";
import { useCoreDataStore } from "./coreDataStore";
import { usePreferencesStore } from "./preferencesStore";
import {
  browseHost,
  registerCloseConfirmationReset,
  useNavigationStore,
  type MainView,
} from "./navigationStore";

export type SessionSubView = "terminal" | "files" | "ops";

export interface HostSessionTab {
  id: string;
  hostId: string;
  view: SessionSubView;
  activeTerminalId?: string;
}

export interface SessionCloseFailureItem {
  terminalId: string;
  label: string;
  message: string;
}

export interface SessionCloseFailure {
  hostId: string;
  items: SessionCloseFailureItem[];
}

export interface PendingFileClose {
  hostId: string;
  terminateTerminals: boolean;
  returnView?: SessionSubView;
}

export function computeMountedSessions(
  sessions: HostSessionTab[],
  terminals: TerminalView[],
  hosts: Host[] | undefined,
): HostSessionTab[] {
  const out: HostSessionTab[] = [...sessions];
  const presentHosts = new Set(sessions.map((s) => s.hostId));
  const validHostIds = new Set((hosts ?? []).map((h) => h.id));
  for (const t of terminals) {
    if (
      t.state === "closed" ||
      !validHostIds.has(t.host_id) ||
      presentHosts.has(t.host_id)
    ) {
      continue;
    }
    presentHosts.add(t.host_id);
    out.push({
      id: `session:${t.host_id}`,
      hostId: t.host_id,
      view: "terminal",
      activeTerminalId: t.id,
    });
  }
  return out;
}

export function resolveActiveSession(
  mainView: MainView,
  sessions: HostSessionTab[],
  activeSessionId: string,
): HostSessionTab | undefined {
  return mainView === "session"
    ? sessions.find((s) => s.id === activeSessionId)
    : undefined;
}

export function resolveActiveTerminal(
  activeSession: HostSessionTab | undefined,
  terminals: TerminalView[],
): TerminalView | undefined {
  if (!activeSession || activeSession.view !== "terminal") return undefined;
  const hostTerms = terminals.filter((t) => t.host_id === activeSession.hostId);
  if (!hostTerms.length) return undefined;
  return (
    (activeSession.activeTerminalId
      ? hostTerms.find((t) => t.id === activeSession.activeTerminalId)
      : undefined) ??
    hostTerms.find((t) => t.state === "ready" || t.state === "opening") ??
    hostTerms[0]
  );
}

export function resolveActiveHostId(
  activeSession: HostSessionTab | undefined,
  selectedHostForLibrary: string,
  hostMap: Map<string, Host>,
  hosts: Host[] | undefined,
): string {
  if (activeSession) return activeSession.hostId;
  if (selectedHostForLibrary && hostMap.has(selectedHostForLibrary) && hosts?.some((host) => host.id === selectedHostForLibrary)) {
    return selectedHostForLibrary;
  }
  return hosts?.[0]?.id ?? "";
}

export interface SessionsState {
  sessions: HostSessionTab[];
  activeSessionId: string;
  confirmCloseTerminalId: string;
  confirmCloseSessionHostId: string;
  closingSessionHostId: string;
  sessionCloseFailure: SessionCloseFailure | null;
  pendingFileClose: PendingFileClose | null;

  setSessions: (
    next: HostSessionTab[] | ((prev: HostSessionTab[]) => HostSessionTab[]),
  ) => void;
  setActiveSessionId: (id: string) => void;
  setConfirmCloseTerminalId: (id: string) => void;
  setConfirmCloseSessionHostId: (hostId: string) => void;
  clearCloseConfirmations: () => void;
  setClosingSessionHostId: (
    next: string | ((cur: string) => string),
  ) => void;
  setSessionCloseFailure: (
    next:
      | SessionCloseFailure
      | null
      | ((cur: SessionCloseFailure | null) => SessionCloseFailure | null),
  ) => void;
  clearSessionCloseFailure: () => void;
  setPendingFileClose: (next: PendingFileClose | null) => void;

  focusSession: (hostId: string, view?: SessionSubView) => void;
  focusTerminal: (terminalId: string) => void;
  setSessionView: (hostId: string, view: SessionSubView) => void;
  openHostFiles: (hostId: string) => void;
  openHostTools: (hostId: string) => void;
  stepSession: (delta: number) => void;
  stepTerminal: (delta: number) => void;
  activateCreatedTerminal: (hostId: string, terminalId: string) => void;
  removeSessionTab: (hostId: string) => void;
}

function readSessions(): Pick<SessionsState, "sessions" | "activeSessionId"> {
  try {
    const value = JSON.parse(localStorage.getItem("wingsh.sessions") || "null");
    const seen = new Set<string>();
    const sessions: HostSessionTab[] = [];
    for (const item of Array.isArray(value?.sessions) ? value.sessions : []) {
      if (!item || typeof item.hostId !== "string" || !item.hostId || seen.has(item.hostId)) continue;
      if (!["terminal", "files", "ops"].includes(item.view)) continue;
      seen.add(item.hostId);
      sessions.push({ id: `session:${item.hostId}`, hostId: item.hostId, view: item.view,
        activeTerminalId: typeof item.activeTerminalId === "string" ? item.activeTerminalId : undefined });
    }
    const activeSessionId = sessions.some((s) => s.id === value?.activeSessionId) ? value.activeSessionId : sessions[0]?.id ?? "";
    return { sessions, activeSessionId };
  } catch {
    return { sessions: [], activeSessionId: "" };
  }
}

export const useSessionsStore = create<SessionsState>((set, get) => ({
  ...readSessions(),
  confirmCloseTerminalId: "",
  confirmCloseSessionHostId: "",
  closingSessionHostId: "",
  sessionCloseFailure: null,
  pendingFileClose: null,

  setSessions: (next) =>
    set((s) => {
      const resolved = typeof next === "function" ? next(s.sessions) : next;
      return resolved === s.sessions ? s : { sessions: resolved };
    }),

  setActiveSessionId: (id) =>
    set((s) => (s.activeSessionId === id ? s : { activeSessionId: id })),

  setConfirmCloseTerminalId: (id) =>
    set((s) =>
      s.confirmCloseTerminalId === id ? s : { confirmCloseTerminalId: id },
    ),

  setConfirmCloseSessionHostId: (hostId) =>
    set((s) =>
      s.confirmCloseSessionHostId === hostId
        ? s
        : { confirmCloseSessionHostId: hostId },
    ),

  clearCloseConfirmations: () =>
    set((s) =>
      !s.confirmCloseTerminalId && !s.confirmCloseSessionHostId
        ? s
        : { confirmCloseTerminalId: "", confirmCloseSessionHostId: "" },
    ),

  setClosingSessionHostId: (next) =>
    set((s) => {
      const resolved =
        typeof next === "function" ? next(s.closingSessionHostId) : next;
      return resolved === s.closingSessionHostId
        ? s
        : { closingSessionHostId: resolved };
    }),

  setSessionCloseFailure: (next) =>
    set((s) => {
      const resolved =
        typeof next === "function" ? next(s.sessionCloseFailure) : next;
      return resolved === s.sessionCloseFailure
        ? s
        : { sessionCloseFailure: resolved };
    }),

  clearSessionCloseFailure: () =>
    set((s) =>
      s.sessionCloseFailure === null ? s : { sessionCloseFailure: null },
    ),

  setPendingFileClose: (next) =>
    set((s) =>
      s.pendingFileClose === next ? s : { pendingFileClose: next },
    ),

  focusSession: (hostId, view) => {
    browseHost(hostId);
    const id = `session:${hostId}`;
    const terminals = useCoreDataStore.getState().terminals;
    set((s) => {
      const idx = s.sessions.findIndex((item) => item.id === id);
      let nextSessions = s.sessions;
      if (idx >= 0) {
        if (view && s.sessions[idx].view !== view) {
          nextSessions = [...s.sessions];
          nextSessions[idx] = { ...nextSessions[idx], view };
        }
      } else {
        const hostTerms = terminals.filter((t) => t.host_id === hostId);
        const preferredTerm =
          hostTerms.find((t) => t.state === "ready" && t.input_owner === "ai") ??
          hostTerms.find((t) => t.state === "ready" || t.state === "opening") ??
          hostTerms[0];
        nextSessions = [
          ...s.sessions,
          {
            id,
            hostId,
            view: view ?? "terminal",
            activeTerminalId: preferredTerm?.id,
          },
        ];
      }
      return {
        sessions: nextSessions,
        activeSessionId: id,
        confirmCloseTerminalId: "",
        confirmCloseSessionHostId: "",
      };
    });
    const nav = useNavigationStore.getState();
    nav.setSelectedHostForLibrary(hostId);
    nav.setMainView("session");
  },

  focusTerminal: (terminalId) => {
    const tv = useCoreDataStore
      .getState()
      .terminals.find((t) => t.id === terminalId);
    if (!tv) return;
    browseHost(tv.host_id);
    const id = `session:${tv.host_id}`;
    set((s) => {
      const idx = s.sessions.findIndex((item) => item.id === id);
      let nextSessions: HostSessionTab[];
      if (idx >= 0) {
        nextSessions = [...s.sessions];
        nextSessions[idx] = {
          ...nextSessions[idx],
          view: "terminal",
          activeTerminalId: terminalId,
        };
      } else {
        nextSessions = [
          ...s.sessions,
          {
            id,
            hostId: tv.host_id,
            view: "terminal",
            activeTerminalId: terminalId,
          },
        ];
      }
      return {
        sessions: nextSessions,
        activeSessionId: id,
        confirmCloseTerminalId: "",
        confirmCloseSessionHostId: "",
      };
    });
    const nav = useNavigationStore.getState();
    nav.setSelectedHostForLibrary(tv.host_id);
    nav.setMainView("session");
  },

  setSessionView: (hostId, view) => {
    set((s) => ({
      confirmCloseTerminalId: "",
      sessions: s.sessions.map((item) =>
        item.hostId === hostId ? { ...item, view } : item,
      ),
    }));
  },

  openHostFiles: (hostId) => {
    get().focusSession(hostId, "files");
  },

  openHostTools: (hostId) => {
    get().focusSession(hostId, "ops");
  },

  stepSession: (delta) => {
    const { sessions, activeSessionId } = get();
    if (sessions.length === 0) return;
    const nav = useNavigationStore.getState();
    if (nav.mainView !== "session") {
      const target =
        sessions.find((s) => s.id === activeSessionId) ?? sessions[0];
      if (target) {
        set({ activeSessionId: target.id });
        nav.setMainView("session");
      }
      return;
    }
    if (sessions.length <= 1) return;
    const cur = sessions.findIndex((s) => s.id === activeSessionId);
    const next =
      sessions[(Math.max(0, cur) + delta + sessions.length) % sessions.length];
    if (next) {
      set({
        confirmCloseTerminalId: "",
        confirmCloseSessionHostId: "",
        activeSessionId: next.id,
      });
      browseHost(next.hostId);
      nav.setSelectedHostForLibrary(next.hostId);
    }
  },

  stepTerminal: (delta) => {
    const { sessions, activeSessionId, focusTerminal } = get();
    const { mainView } = useNavigationStore.getState();
    const activeSession = resolveActiveSession(
      mainView,
      sessions,
      activeSessionId,
    );
    if (!activeSession) return;
    const terminals = useCoreDataStore.getState().terminals;
    const hostTerms = terminals.filter(
      (t) => t.host_id === activeSession.hostId,
    );
    if (hostTerms.length === 0) return;
    const activeTerminal = resolveActiveTerminal(activeSession, terminals);
    if (activeSession.view !== "terminal") {
      const target = activeTerminal ?? hostTerms[0];
      if (target) focusTerminal(target.id);
      return;
    }
    if (hostTerms.length <= 1) return;
    const cur = hostTerms.findIndex((t) => t.id === activeTerminal?.id);
    const next =
      hostTerms[
        (Math.max(0, cur) + delta + hostTerms.length) % hostTerms.length
      ];
    if (next) focusTerminal(next.id);
  },

  activateCreatedTerminal: (hostId, terminalId) => {
    browseHost(hostId);
    const id = `session:${hostId}`;
    set((s) => {
      const idx = s.sessions.findIndex((item) => item.id === id);
      let nextSessions: HostSessionTab[];
      if (idx >= 0) {
        nextSessions = [...s.sessions];
        nextSessions[idx] = {
          ...nextSessions[idx],
          view: "terminal",
          activeTerminalId: terminalId,
        };
      } else {
        nextSessions = [
          ...s.sessions,
          {
            id,
            hostId,
            view: "terminal",
            activeTerminalId: terminalId,
          },
        ];
      }
      return {
        sessions: nextSessions,
        activeSessionId: id,
      };
    });
    const nav = useNavigationStore.getState();
    nav.setSelectedHostForLibrary(hostId);
    nav.setMainView("session");
  },

  removeSessionTab: (hostId) => {
    const id = `session:${hostId}`;
    let fallbackEmpty = false;
    set((s) => {
      const idx = s.sessions.findIndex((item) => item.id === id);
      if (idx < 0) return s;
      const next = [...s.sessions.slice(0, idx), ...s.sessions.slice(idx + 1)];
      if (s.activeSessionId === id) {
        const fallback = next[Math.max(0, idx - 1)]?.id ?? "";
        if (!fallback) fallbackEmpty = true;
        return { sessions: next, activeSessionId: fallback };
      }
      return { sessions: next };
    });
    if (fallbackEmpty) {
      useNavigationStore.getState().setMainView("library");
    }
  },
}));

registerCloseConfirmationReset(() => {
  useSessionsStore.getState().clearCloseConfirmations();
});

export function useMountedSessions(): HostSessionTab[] {
  const sessions = useSessionsStore((s) => s.sessions);
  const terminals = useCoreDataStore((s) => s.terminals);
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  return useMemo(
    () => computeMountedSessions(sessions, terminals, hosts),
    [sessions, terminals, hosts],
  );
}

export function useActiveSession(): HostSessionTab | undefined {
  const mainView = useNavigationStore((s) => s.mainView);
  const sessions = useSessionsStore((s) => s.sessions);
  const activeSessionId = useSessionsStore((s) => s.activeSessionId);
  return useMemo(
    () => resolveActiveSession(mainView, sessions, activeSessionId),
    [mainView, sessions, activeSessionId],
  );
}

export function useActiveTerminal(): TerminalView | undefined {
  const activeSession = useActiveSession();
  const terminals = useCoreDataStore((s) => s.terminals);
  return useMemo(
    () => resolveActiveTerminal(activeSession, terminals),
    [activeSession, terminals],
  );
}

export function useActiveHost(): Host | undefined {
  const activeSession = useActiveSession();
  const mainView = useNavigationStore((s) => s.mainView);
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const selectedHostForLibrary = useNavigationStore(
    (s) => s.selectedHostForLibrary,
  );
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const browsingHosts = useMemo(() => {
    const workspace = mainView === "library" ? workspaces?.find((item) => item.id === activeWorkspaceId) : undefined;
    return workspace ? hosts?.filter((host) => workspace.host_ids.includes(host.id)) : mainView === "library" && activeWorkspaceId ? [] : hosts;
  }, [mainView, activeWorkspaceId, workspaces, hosts]);
  const activeHostId = useMemo(
    () =>
      resolveActiveHostId(activeSession, selectedHostForLibrary, hostMap, browsingHosts),
    [activeSession, selectedHostForLibrary, hostMap, browsingHosts],
  );
  return activeHostId ? hostMap.get(activeHostId) : undefined;
}

let savedSessions = "";
useSessionsStore.subscribe((state) => {
  const value = JSON.stringify({ sessions: state.sessions, activeSessionId: state.activeSessionId });
  if (value === savedSessions) return;
  savedSessions = value;
  try { localStorage.setItem("wingsh.sessions", value); } catch {
    // Session restoration is optional; SSH state is owned by the backend.
  }
});
