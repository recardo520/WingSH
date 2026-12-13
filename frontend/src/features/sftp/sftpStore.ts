import { create } from "zustand";
import {
  adaptSFTPTransferSnapshot,
  desktopCall,
  errorText,
  subscribeSFTPDrops,
  subscribeSFTPTransfers,
  type SFTPDropBatch,
  type SFTPTransferEvent,
  type SFTPTransferSnapshot,
  type SFTPTransferView,
} from "../../api";
import { message, type DisplayMessage } from "../../shared/i18n";
import { isTerminalTransferState } from "./format";

export interface SFTPTransferStoreState {
  itemsById: Record<string, SFTPTransferView>;
  itemSeqById: Record<string, number>;
  order: string[];
  lastSeq: number;
  repairThrough: number;
  syncError: DisplayMessage;
  globalSnapshotWatermark: number;
  snapshotWatermarkByHost: Record<string, number>;
  pendingDrops: SFTPDropBatch[];
  applyEvent: (evt: SFTPTransferEvent) => boolean;
  applySnapshot: (hostID: string, snap: SFTPTransferSnapshot) => void;
  upsertItem: (item: SFTPTransferView) => void;
  enqueueDrop: (batch: SFTPDropBatch) => void;
  removeDrop: (dropID: string) => void;
  reconcile: (hostID?: string) => Promise<void>;
  resetForTests: () => void;
}

type SyncRequest = { done: Promise<void>; cancel?: () => void };
const inFlight = new Map<string, SyncRequest>();

function stopRequests() {
  for (const request of inFlight.values()) request.cancel?.();
  inFlight.clear();
}

function hostWatermark(
  s: Pick<SFTPTransferStoreState, "globalSnapshotWatermark" | "snapshotWatermarkByHost">,
  hostID: string,
): number {
  return Math.max(s.globalSnapshotWatermark, s.snapshotWatermarkByHost[hostID] ?? 0);
}

export const useSFTPTransferStore = create<SFTPTransferStoreState>((set, get) => ({
  itemsById: {},
  itemSeqById: {},
  order: [],
  lastSeq: 0,
  repairThrough: 0,
  syncError: "",
  globalSnapshotWatermark: 0,
  snapshotWatermarkByHost: {},
  pendingDrops: [],

  applyEvent: (evt) => {
    const evtSeq = Math.max(evt.seq ?? 0, evt.transfer.seq ?? 0);
    const gap = evtSeq > get().lastSeq + 1;
    if (evtSeq > get().lastSeq) {
      set({ lastSeq: evtSeq, ...(gap ? { repairThrough: evtSeq - 1 } : {}) });
    }
    get().upsertItem({ ...evt.transfer, seq: evtSeq });
    return gap;
  },

  upsertItem: (item) => {
    const itemSeq = item.seq ?? 0;
    set((s) => {
      const existing = s.itemsById[item.id];
      const wm = hostWatermark(s, item.host_id);

      if (!existing) {
        if (itemSeq > 0 && itemSeq <= wm) {
          return s;
        }
        const recordedSeq =
          itemSeq > 0 ? itemSeq : Math.max(s.lastSeq, wm) + 1;
        return {
          itemsById: { ...s.itemsById, [item.id]: item },
          itemSeqById: { ...s.itemSeqById, [item.id]: recordedSeq },
          order: [item.id, ...s.order],
        };
      }

      if (item.version <= existing.version) {
        return s;
      }
      const prevItemSeq = s.itemSeqById[item.id] ?? existing.seq ?? 0;
      const recordedSeq = Math.max(prevItemSeq, itemSeq);
      return {
        itemsById: { ...s.itemsById, [item.id]: item },
        itemSeqById: { ...s.itemSeqById, [item.id]: recordedSeq },
      };
    });
  },

  applySnapshot: (hostID, snap) => {
    const snapSeq = snap.seq ?? 0;
    set((s) => {
      const scopeWatermark = hostID
        ? hostWatermark(s, hostID)
        : s.globalSnapshotWatermark;
      // Ignore an older snapshot when this scope already applied a newer one.
      if (snapSeq < scopeWatermark) {
        return s;
      }

      const inScope = (itemHostId: string): boolean => {
        if (hostID && itemHostId !== hostID) return false;
        // Apply a global snapshot to a host only when snapSeq >= that host's watermark.
        const wm = hostWatermark(s, itemHostId);
        return snapSeq >= wm;
      };

      const nextById: Record<string, SFTPTransferView> = {};
      const nextSeqById: Record<string, number> = {};
      const seen = new Set<string>();
      const newerInScopeOrder: string[] = [];
      const snapOrder: string[] = [];
      const outOfScopeOrder: string[] = [];

      const snapById = new Map<string, SFTPTransferView>();
      for (const item of snap.items ?? []) {
        snapById.set(item.id, item);
      }

      // 1. Preserve out-of-scope items verbatim, and preserve in-scope items
      //    whose observed sequence is strictly newer than this snapshot.
      for (const id of s.order) {
        const existing = s.itemsById[id];
        if (!existing) continue;
        const existingSeq = s.itemSeqById[id] ?? existing.seq ?? 0;

        if (!inScope(existing.host_id)) {
          nextById[id] = existing;
          nextSeqById[id] = existingSeq;
          seen.add(id);
          outOfScopeOrder.push(id);
          continue;
        }

        if (!snapById.has(id) && existingSeq > snapSeq) {
          nextById[id] = existing;
          nextSeqById[id] = existingSeq;
          seen.add(id);
          newerInScopeOrder.push(id);
        }
      }

      // 2. Apply authoritative snapshot items for in-scope hosts, preserving
      //    any strictly newer version already delivered by events/RPCs.
      for (const item of snap.items ?? []) {
        if (!inScope(item.host_id)) continue;
        const existing = s.itemsById[item.id];
        const existingSeq = s.itemSeqById[item.id] ?? existing?.seq ?? 0;
        const itemSeq = item.seq ?? snapSeq;
        const chosen =
          existing && (existingSeq > snapSeq || existing.version > item.version) ? existing : item;
        nextById[item.id] = chosen;
        nextSeqById[item.id] = Math.max(existingSeq, itemSeq);
        if (!seen.has(item.id)) {
          seen.add(item.id);
          snapOrder.push(item.id);
        }
      }

      const nextGlobalWatermark = !hostID
        ? Math.max(s.globalSnapshotWatermark, snapSeq)
        : s.globalSnapshotWatermark;
      const nextHostWatermarks = hostID
        ? {
            ...s.snapshotWatermarkByHost,
            [hostID]: Math.max(s.snapshotWatermarkByHost[hostID] ?? 0, snapSeq),
          }
        : Object.fromEntries(Object.entries(s.snapshotWatermarkByHost).filter(([, seq]) => seq > snapSeq));

      return {
        itemsById: nextById,
        itemSeqById: nextSeqById,
        order: [...newerInScopeOrder, ...snapOrder, ...outOfScopeOrder],
        // A per-host read cannot acknowledge missing events on other hosts.
        lastSeq: hostID ? s.lastSeq : Math.max(s.lastSeq, snapSeq),
        repairThrough: !hostID && snapSeq >= s.repairThrough ? 0 : s.repairThrough,
        globalSnapshotWatermark: nextGlobalWatermark,
        snapshotWatermarkByHost: nextHostWatermarks,
      };
    });
  },

  enqueueDrop: (batch) =>
    set((s) => {
      if (s.pendingDrops.some((d) => d.drop_id === batch.drop_id)) return s;
      return { pendingDrops: [...s.pendingDrops, batch] };
    }),

  removeDrop: (dropID) =>
    set((s) => ({
      pendingDrops: s.pendingDrops.filter((d) => d.drop_id !== dropID),
    })),

  reconcile: (hostID = "") => {
    const scope = get().repairThrough || get().syncError ? "" : hostID;
    const existing = inFlight.get(scope);
    if (existing) return existing.done;
    const current = () => inFlight.get(scope) === request;
    const request: SyncRequest = {
      done: Promise.resolve().then(async () => {
        // Coalesce gaps opened during the read into at most one successor.
        for (let attempt = 0; attempt < 2 && current(); attempt++) {
          const call = desktopCall("SFTPTransfers", scope);
          request.cancel = () => call.cancel?.();
          const snapshot = adaptSFTPTransferSnapshot(await call);
          if (!current()) return;
          get().applySnapshot(scope, snapshot);
          if (scope || !get().repairThrough) {
            if (!scope) set({ syncError: "" });
            return;
          }
        }
        if (current()) set({ syncError: message("快照尚未覆盖缺失的事件。", "The snapshot does not cover the missing events yet.") });
      }).catch((error) => {
        if (current()) set({ syncError: errorText(error) || message("同步失败。", "Sync failed.") });
      }).finally(() => {
        if (current()) inFlight.delete(scope);
      }),
    };
    inFlight.set(scope, request);
    return request.done;
  },

  resetForTests: () => {
    stopRequests();
    set(useSFTPTransferStore.getInitialState());
  },
}));

export function ensureSFTPTransferBridge(): () => void {
  const sync = () => void useSFTPTransferStore.getState().reconcile();
  const transfers = subscribeSFTPTransfers((evt) => {
    const state = useSFTPTransferStore.getState();
    if (state.applyEvent(evt) && !state.syncError) sync();
  });
  const drops = subscribeSFTPDrops((batch) => useSFTPTransferStore.getState().enqueueDrop(batch));
  window.addEventListener("focus", sync);
  window.addEventListener("online", sync);
  sync();
  return () => {
    transfers();
    drops();
    window.removeEventListener("focus", sync);
    window.removeEventListener("online", sync);
    stopRequests();
  };
}

export function selectHostTransfers(
  itemsById: Record<string, SFTPTransferView>,
  order: string[],
  hostID: string,
): SFTPTransferView[] {
  const out: SFTPTransferView[] = [];
  for (const id of order) {
    const item = itemsById[id];
    if (item && item.host_id === hostID) {
      out.push(item);
    }
  }
  return out;
}

export function countHostTransferBadges(
  state: Pick<SFTPTransferStoreState, "itemsById" | "order">,
  hostID: string,
): { active: number; conflicts: number } {
  let active = 0;
  let conflicts = 0;
  for (const id of state.order) {
    const item = state.itemsById[id];
    if (!item || item.host_id !== hostID) continue;
    if (!isTerminalTransferState(item.state)) {
      active++;
      if (item.state === "awaiting_conflict") {
        conflicts++;
      }
    }
  }
  return { active, conflicts };
}
