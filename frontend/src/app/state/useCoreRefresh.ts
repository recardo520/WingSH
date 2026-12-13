import { useCallback, useEffect, useRef } from "react";
import { adaptSnapshot, desktopCall, errorText, subscribeCoreChanges, type Snapshot, type TerminalView } from "../../api";
import { createRefreshCoordinator } from "./refreshCoordinator";
import { fetchAllTerminals, reconcileTerminals, type CreatedTerminals } from "./terminalRefresh";
import { sortTerminalsChronologically, useCoreDataStore } from "./stores/coreDataStore";
import { useUpdateStore } from "./stores/updateStore";
import { useFeedbackStore } from "./stores/feedbackStore";

export function useCoreRefresh() {
  const refreshStartSeqRef = useRef(0);
  const createdTerminalsRef = useRef<CreatedTerminals>(new Map());
  const coordinator = useRef<ReturnType<typeof createRefreshCoordinator<Snapshot | null>> | null>(null);
  const refresh = useCallback(() => coordinator.current?.refresh(true) ?? Promise.resolve(null), []);

  const registerCreatedTerminal = useCallback((tv: TerminalView) => {
    createdTerminalsRef.current.set(tv.id, {
      terminal: tv,
      minEpoch: refreshStartSeqRef.current + 1,
    });
    useCoreDataStore.getState().setTerminals((prev) =>
      sortTerminalsChronologically(
        prev.some((x) => x.id === tv.id)
          ? prev.map((x) => (x.id === tv.id ? tv : x))
          : [...prev, tv],
      ),
    );
  }, []);

  const unregisterCreatedTerminal = useCallback((id: string) => {
    createdTerminalsRef.current.delete(id);
    useCoreDataStore
      .getState()
      .setTerminals((prev) => prev.filter((x) => x.id !== id));
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const reader = createRefreshCoordinator(async (batch): Promise<Snapshot | null> => {
      if (signal.aborted) return null;
      const store = useCoreDataStore.getState();
      const partial = store.coreOnline && store.snapshot && batch
        ? { previous: store.snapshot, domains: batch.domains } : undefined;
      if (partial && !Object.values(partial.domains).some(Boolean)) {
        store.applyProgress(batch?.progress);
        return useCoreDataStore.getState().snapshot;
      }
      const epoch = ++refreshStartSeqRef.current;
      const withTerminals = !partial || partial.domains.terminals;
      let cancel: (() => void) | undefined;
      try {
        const call = partial ? desktopCall("SnapshotDomains", partial.domains) : desktopCall("Snapshot");
        cancel = () => call.cancel?.();
        signal.addEventListener("abort", cancel);
        const [snapshot, terminals] = await Promise.allSettled([
          call, withTerminals ? fetchAllTerminals(signal) : undefined,
        ]);
        if (signal.aborted) return null;
        const page = terminals.status === "fulfilled" ? terminals.value
          : { items: [], complete: false, error: errorText(terminals.reason) };
        const update = page && reconcileTerminals(page, createdTerminalsRef.current, epoch);
        if (snapshot.status === "rejected") {
          if (update && page) store.applyTerminalRefreshResult(update, page.error);
          throw snapshot.reason;
        }
        store.applyRefreshSuccess(adaptSnapshot(snapshot.value.snapshot, partial), update, page?.error);
        if (partial && !partial.domains.jobs) store.applyProgress(batch?.progress);
        if (!partial && snapshot.value.app_version) {
          useUpdateStore.getState().initialize(snapshot.value.app_version, snapshot.value.update_repository ?? "");
        }
        useFeedbackStore.getState().setNotificationNotice(snapshot.value.notification_notice ?? "");
        return useCoreDataStore.getState().snapshot;
      } catch (error) {
        if (!signal.aborted) store.applyRefreshFailure(errorText(error));
        return null;
      } finally {
        if (cancel) signal.removeEventListener("abort", cancel);
        if (!signal.aborted) store.markLoaded();
      }
    });
    coordinator.current = reader;
    let lastSeq = 0;
    const sync = () => void reader.refresh(true);
    const onVisible = () => { if (!document.hidden) sync(); };
    const unsubscribe = subscribeCoreChanges(change => {
      if (!change) return sync();
      // A delayed event must not overwrite progress after a gap was repaired.
      if (change.seq <= lastSeq) return;
      const gap = change.seq !== lastSeq + 1;
      lastSeq = change.seq;
      void reader.refresh(true, gap || change.full ? undefined : change);
    }, seq => {
      const missed = seq > lastSeq;
      // Returning to the foreground always starts a fresh authoritative read.
      // Remember hidden checkpoints so that read is not requested twice.
      if (missed) lastSeq = seq;
      if (document.hidden) return;
      const state = useCoreDataStore.getState();
      if (missed || !state.coreOnline) {
        sync();
      } else if (!state.terminalsComplete) {
        void reader.refresh(true, { domains: { terminals: true } });
      }
    });
    sync();
    window.addEventListener("online", sync);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      coordinator.current = null;
      controller.abort();
      unsubscribe();
      window.removeEventListener("online", sync);
      document.removeEventListener("visibilitychange", onVisible);
      useFeedbackStore.getState().clearTimers();
    };
  }, []);

  return { refresh, registerCreatedTerminal, unregisterCreatedTerminal };
}
