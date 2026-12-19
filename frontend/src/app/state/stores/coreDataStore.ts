import { create } from "zustand";
import type { core_DesktopChanges } from "../../../api/desktopContract";
import type { Host, Snapshot, TerminalView } from "../../../api";
import type { DisplayMessage } from "../../../shared/i18n/translate";

function sameValue(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (
    typeof a !== "object" ||
    typeof b !== "object" ||
    a === null ||
    b === null
  ) {
    return false;
  }
  try {
    return JSON.stringify(a) === JSON.stringify(b);
  } catch {
    return false;
  }
}

function stabilizeListById<T>(
  prev: T[] | undefined,
  next: T[] | undefined,
  getId: (item: T) => string,
): T[] | undefined {
  if (!next || prev === next) return next;
  if (!prev || prev.length === 0) return next;
  const prevById = new Map<string, T>();
  for (const item of prev) prevById.set(getId(item), item);

  let anyChanged = prev.length !== next.length;
  const out = next.map((item, idx) => {
    const existing = prevById.get(getId(item));
    if (existing && sameValue(existing, item)) {
      if (prev[idx] !== existing) anyChanged = true;
      return existing;
    }
    anyChanged = true;
    return item;
  });
  return anyChanged ? out : prev;
}

export function sortTerminalsChronologically(list: TerminalView[]): TerminalView[] {
  return [...list].sort((a, b) => {
    const ta = Date.parse(a.created_at || "") || 0;
    const tb = Date.parse(b.created_at || "") || 0;
    if (ta !== tb) return ta - tb;
    const rawCmp = (a.created_at || "").localeCompare(b.created_at || "");
    if (rawCmp !== 0) return rawCmp;
    return a.id.localeCompare(b.id);
  });
}

function mergePartialTerminals(
  prev: TerminalView[],
  partialItems: TerminalView[],
): TerminalView[] {
  const byId = new Map<string, TerminalView>();
  for (const item of prev) byId.set(item.id, item);
  for (const incoming of partialItems) {
    const existing = byId.get(incoming.id);
    byId.set(
      incoming.id,
      existing && sameValue(existing, incoming) ? existing : incoming,
    );
  }
  const merged = sortTerminalsChronologically(Array.from(byId.values()));
  return stabilizeListById(prev, merged, (t) => t.id) ?? merged;
}

type TerminalRefreshUpdate = { items: TerminalView[]; complete: boolean };

function mergeTerminalRefresh(
  prev: TerminalView[],
  update: TerminalRefreshUpdate | null,
): { terminals: TerminalView[]; terminalsComplete: boolean } {
  if (!update) return { terminals: prev, terminalsComplete: false };
  if (update.complete) {
    return {
      terminals:
        stabilizeListById(prev, update.items, (t) => t.id) ?? update.items,
      terminalsComplete: true,
    };
  }
  return {
    terminals: mergePartialTerminals(prev, update.items),
    terminalsComplete: false,
  };
}

function stabilizeSnapshot(prev: Snapshot | null, next: Snapshot): Snapshot {
  if (!prev) return next;
  const prevRec = prev as unknown as Record<string, unknown>;
  const nextRec = next as unknown as Record<string, unknown>;
  const keys = new Set([...Object.keys(prevRec), ...Object.keys(nextRec)]);
  let anyChanged = false;
  const out: Record<string, unknown> = {};

  const stabilizedLists: Record<string, unknown> = {
    hosts: stabilizeListById(prev.hosts, next.hosts, (h) => h.id),
    connections: stabilizeListById(
      prev.connections,
      next.connections,
      (c) => c.id,
    ),
    kube_bindings: stabilizeListById(prev.kube_bindings, next.kube_bindings, b => b.id),
    workspaces: stabilizeListById(
      prev.workspaces,
      next.workspaces,
      (w) => w.id,
    ),
    jobs: stabilizeListById(prev.jobs, next.jobs, (j) => j.job_id),
    pending_approvals: stabilizeListById(
      prev.pending_approvals,
      next.pending_approvals,
      (j) => j.job_id,
    ),
  };

  for (const key of keys) {
    const pv = prevRec[key];
    const nv =
      key in stabilizedLists ? stabilizedLists[key] : nextRec[key];
    if (Object.is(pv, nv) || sameValue(pv, nv)) {
      if (pv !== undefined) out[key] = pv;
    } else {
      anyChanged = true;
      if (nv !== undefined) out[key] = nv;
    }
  }
  return anyChanged ? (out as unknown as Snapshot) : prev;
}

function buildHostMap(hosts?: Host[]): Map<string, Host> {
  const map = new Map<string, Host>();
  for (const h of hosts ?? []) map.set(h.id, h);
  return map;
}

export interface CoreDataState {
  snapshot: Snapshot | null;
  terminals: TerminalView[];
  terminalsComplete: boolean;
  hostMap: Map<string, Host>;
  expandedConnByHost: Record<string, string>;
  loaded: boolean;
  coreOnline: boolean;
  snapshotError: string;
  terminalListError: DisplayMessage;
  applyProgress: (progress: core_DesktopChanges["progress"]) => void;
  applyRefreshSuccess: (
    nextSnapshot: Snapshot,
    terminalsUpdate: TerminalRefreshUpdate | null | undefined,
    terminalListError?: DisplayMessage,
  ) => void;
  applyTerminalRefreshResult: (
    terminalsUpdate: TerminalRefreshUpdate | null,
    terminalListError: DisplayMessage,
  ) => void;
  setTerminals: (
    updater: TerminalView[] | ((prev: TerminalView[]) => TerminalView[]),
  ) => void;
  markExpandedConn: (hostID: string, connID: string) => void;
  applyRefreshFailure: (message: string) => void;
  markLoaded: () => void;
}

const emptyHostMap = new Map<string, Host>();

export const useCoreDataStore = create<CoreDataState>((set) => ({
  snapshot: null,
  terminals: [],
  terminalsComplete: false,
  hostMap: emptyHostMap,
  expandedConnByHost: {},
  loaded: false,
  coreOnline: false,
  snapshotError: "",
  terminalListError: "",

  applyProgress: (progress) => set((state) => {
    if (!progress || !state.snapshot) return state;
    let changed = false;
    const jobs = state.snapshot.jobs.map(job => {
      const evidence = progress[job.job_id];
      if (!evidence || (job.state !== "running" && job.state !== "preparing")) return job;
      changed = true;
      return { ...job, file_evidence: evidence };
    });
    return changed ? { snapshot: { ...state.snapshot, jobs } } : state;
  }),

  applyRefreshSuccess: (nextSnapshot, terminalsUpdate, terminalListError) =>
    set((prev) => {
      const snapshot = stabilizeSnapshot(prev.snapshot, nextSnapshot);
      const hostsChanged = snapshot.hosts !== prev.snapshot?.hosts;
      const hostMap = hostsChanged ? buildHostMap(snapshot.hosts) : prev.hostMap;
      const { terminals, terminalsComplete } = terminalsUpdate === undefined
        ? prev : mergeTerminalRefresh(prev.terminals, terminalsUpdate);
      const nextTerminalListError =
        terminalListError === undefined
          ? terminalsUpdate
            ? ""
            : prev.terminalListError
          : terminalListError;

      if (
        snapshot === prev.snapshot &&
        hostMap === prev.hostMap &&
        terminals === prev.terminals &&
        terminalsComplete === prev.terminalsComplete &&
        prev.coreOnline &&
        prev.snapshotError === "" &&
        nextTerminalListError === prev.terminalListError
      ) {
        return prev;
      }

      return {
        snapshot,
        hostMap,
        terminals,
        terminalsComplete,
        coreOnline: true,
        snapshotError: "",
        terminalListError: nextTerminalListError,
      };
    }),

  applyTerminalRefreshResult: (terminalsUpdate, terminalListError) =>
    set((prev) => {
      const { terminals, terminalsComplete } = mergeTerminalRefresh(
        prev.terminals,
        terminalsUpdate,
      );
      if (
        terminals === prev.terminals &&
        terminalsComplete === prev.terminalsComplete &&
        terminalListError === prev.terminalListError
      ) {
        return prev;
      }
      return { terminals, terminalsComplete, terminalListError };
    }),

  setTerminals: (updater) =>
    set((prev) => {
      const next =
        typeof updater === "function" ? updater(prev.terminals) : updater;
      if (next === prev.terminals) return prev;
      const stabilized =
        stabilizeListById(prev.terminals, next, (t) => t.id) ?? next;
      if (stabilized === prev.terminals) return prev;
      return { terminals: stabilized };
    }),

  markExpandedConn: (hostID, connID) =>
    set((prev) => {
      if (prev.expandedConnByHost[hostID] === connID) return prev;
      return {
        expandedConnByHost: { ...prev.expandedConnByHost, [hostID]: connID },
      };
    }),

  applyRefreshFailure: (message) =>
    set((prev) => {
      if (
        !prev.coreOnline &&
        prev.snapshotError === message &&
        !prev.terminalsComplete
      ) {
        return prev;
      }
      return {
        coreOnline: false,
        snapshotError: message,
        terminalsComplete: false,
      };
    }),

  markLoaded: () =>
    set((prev) => (prev.loaded ? prev : { loaded: true })),
}));
