import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import type { Terminal } from "@xterm/xterm";
import {
  desktopCall,
  decodeBase64ToBytes,
  errorText,
  type TerminalEvent,
  type TerminalRead,
} from "../../api";
import { outputLogReasonText } from "../output/OutputLogNotice";
import { message, backendMessage, useMessageState, useI18n } from "../../shared/i18n";
import {
  clamp,
  isNonRetryableReadError,
  MAX_HIDDEN_BUFFER_BYTES,
  MAX_HIDDEN_BUFFER_EVENTS,
  MAX_READ_RETRIES,
  mergeByteChunks,
  type PendingTerminalChunk,
  type SizeSyncGate,
} from "./terminalUtils";

export interface UseTerminalStreamOptions {
  terminalId: string;
  visible: boolean;
  termRef: RefObject<Terminal | null>;
  stateRef: RefObject<string>;
  visibleRef: RefObject<boolean>;
  lastSentSizeRef: RefObject<{ cols: number; rows: number }>;
  applyingOutputRef: RefObject<boolean>;
  sizeSyncGateRef: RefObject<SizeSyncGate>;
  syncSize: (force?: boolean) => void;
  onRefresh: () => Promise<unknown>;
}

interface HiddenBufferState {
  items: PendingTerminalChunk[];
  bytes: number;
}

export function useTerminalStream({
  terminalId,
  visible,
  termRef,
  stateRef,
  visibleRef,
  lastSentSizeRef,
  applyingOutputRef,
  sizeSyncGateRef,
  syncSize,
  onRefresh,
}: UseTerminalStreamOptions) {
  const { t } = useI18n();
  const [hasSyncNotice, setHasSyncNotice] = useState(false);
  const [logReason, setLogReason] = useState<string | null>(null);
  const dismissedLogRef = useRef<string | null>(null);
  const [readError, setReadError] = useMessageState();
  const [readStopped, setReadStopped] = useState(false);

  const onRefreshRef = useRef(onRefresh);
  onRefreshRef.current = onRefresh;

  const hiddenBufferRef = useRef<HiddenBufferState>({
    items: [],
    bytes: 0,
  });
  const renderChainRef = useRef<Promise<void>>(Promise.resolve());
  const wakeVisibilityRef = useRef<(() => void) | null>(null);
  const flushHiddenRef = useRef<(() => void) | null>(null);

  const dismissSyncNotice = useCallback(() => setHasSyncNotice(false), []);
  const dismissLogNotice = useCallback(() => {
    setLogReason((current) => {
      if (current !== null) dismissedLogRef.current = current;
      return null;
    });
  }, []);

  // Core VT snapshot + incremental raw stream loop with coordinated viewport size gating
  // and bounded coalesced hidden-tab throttling (preserving local scrollback).
  useEffect(() => {
    let alive = true;
    let cursor = 0;
    let needScreen = true;
    let hasMoreRaw = false;
    let queuedRenderTasks = 0;
    let lastObservedState = stateRef.current;
    let consecutiveErrors = 0;

    hiddenBufferRef.current = { items: [], bytes: 0 };
    renderChainRef.current = Promise.resolve();
    sizeSyncGateRef.current.blocked = true;
    sizeSyncGateRef.current.deferred = { pending: false, force: false };
    setReadError("");
    setReadStopped(false);

    const updateSizeSyncGate = () => {
      sizeSyncGateRef.current.blocked =
        applyingOutputRef.current ||
        needScreen ||
        hasMoreRaw ||
        queuedRenderTasks > 0 ||
        hiddenBufferRef.current.items.length > 0;
    };

    const flushDeferredSizeSync = (requestSync = false, force = false) => {
      const gate = sizeSyncGateRef.current;
      if (requestSync) {
        gate.deferred.pending = true;
        if (force) gate.deferred.force = true;
      }
      updateSizeSyncGate();
      if (!alive || !visibleRef.current || gate.blocked) return;
      if (!gate.deferred.pending) return;
      const shouldForce = gate.deferred.force;
      gate.deferred.pending = false;
      gate.deferred.force = false;
      syncSize(shouldForce);
    };

    const enqueueRender = (
      task: () => Promise<void>,
      afterCatchupSync?: { request: boolean; force?: boolean },
    ): Promise<void> => {
      queuedRenderTasks += 1;
      updateSizeSyncGate();
      const runner = async () => {
        try {
          await task();
        } finally {
          queuedRenderTasks = Math.max(0, queuedRenderTasks - 1);
          flushDeferredSizeSync(
            Boolean(afterCatchupSync?.request),
            Boolean(afterCatchupSync?.force),
          );
        }
      };
      const next = renderChainRef.current.then(runner, runner);
      renderChainRef.current = next;
      return next;
    };

    const writeTerm = (chunk: string | Uint8Array) =>
      new Promise<void>((resolve) => {
        const term = termRef.current;
        if (!term || !alive) {
          resolve();
          return;
        }
        term.write(chunk, resolve);
      });

    const sleep = (ms: number) =>
      new Promise<void>((resolve) => setTimeout(resolve, ms));

    const waitUntilVisible = () =>
      new Promise<void>((resolve) => {
        if (!alive || visibleRef.current) {
          resolve();
          return;
        }
        const prev = wakeVisibilityRef.current;
        wakeVisibilityRef.current = () => {
          wakeVisibilityRef.current = null;
          prev?.();
          resolve();
        };
      });

    const renderChunks = async (items: PendingTerminalChunk[]) => {
      if (items.length === 0 || !alive) return;
      applyingOutputRef.current = true;
      updateSizeSyncGate();
      try {
        let chunks: Uint8Array[] = [];
        for (const item of items) {
          if (!alive) return;
          if (item.kind === "resize") {
            if (chunks.length) {
              await writeTerm(mergeByteChunks(chunks));
              chunks = [];
              if (!alive) return;
            }
            // Flush preceding bytes before changing geometry. Screen switches
            // arrive as ANSI in the same stream and preserve xterm scrollback.
            const cols = clamp(item.columns, 2, 400);
            const rows = clamp(item.rows, 2, 200);
            termRef.current?.resize(cols, rows);
            lastSentSizeRef.current = { cols, rows };
          } else {
            chunks.push(item.bytes);
          }
        }
        if (chunks.length) await writeTerm(mergeByteChunks(chunks));
      } finally {
        applyingOutputRef.current = false;
        updateSizeSyncGate();
      }
    };

    const decodeEventsToChunks = (
      events: TerminalEvent[],
    ): PendingTerminalChunk[] => {
      const out: PendingTerminalChunk[] = [];
      for (const event of events) {
        if (event.kind === "resize") {
          if (event.columns && event.rows) {
            out.push({
              kind: "resize",
              columns: event.columns,
              rows: event.rows,
            });
          }
        } else if (event.data) {
          out.push({ kind: "data", bytes: decodeBase64ToBytes(event.data) });
        }
      }
      return out;
    };

    const bufferHiddenEvents = (
      events: TerminalEvent[],
    ): PendingTerminalChunk[] | null => {
      const buf = hiddenBufferRef.current;
      for (const event of events) {
        if (event.kind === "resize") {
          if (event.columns && event.rows) {
            buf.items.push({
              kind: "resize",
              columns: event.columns,
              rows: event.rows,
            });
          }
        } else if (event.data) {
          const bytes = decodeBase64ToBytes(event.data);
          buf.bytes += bytes.length;
          buf.items.push({ kind: "data", bytes });
        }
      }
      updateSizeSyncGate();
      if (
        buf.bytes > MAX_HIDDEN_BUFFER_BYTES ||
        buf.items.length > MAX_HIDDEN_BUFFER_EVENTS
      ) {
        const spilled = buf.items;
        buf.items = [];
        buf.bytes = 0;
        return spilled;
      }
      return null;
    };

    const flushHiddenBuffer = () => {
      const buf = hiddenBufferRef.current;
      if (buf.items.length === 0) {
        flushDeferredSizeSync(false, false);
        return;
      }
      const drained = buf.items;
      buf.items = [];
      buf.bytes = 0;
      // Only sync viewport size after this flush if no further raw catchup pages
      // are pending; otherwise the sync stays deferred until catchup finishes.
      void enqueueRender(
        async () => {
          await renderChunks(drained);
        },
        { request: true, force: stateRef.current === "ready" },
      );
    };

    flushHiddenRef.current = flushHiddenBuffer;

    const syncLogStatus = (log?: TerminalRead["log"]) => {
      if (!log) return;
      if (log.state === "partial") {
        const key = log.reason ?? "";
        if (dismissedLogRef.current !== key) setLogReason(key);
      } else {
        setLogReason(null);
      }
    };

    const loop = async () => {
      while (alive) {
        try {
          if (needScreen) {
            updateSizeSyncGate();
            if (!visibleRef.current) {
              await waitUntilVisible();
              if (!alive) break;
            }
            const snap = await desktopCall("TerminalRead", {
              id: terminalId,
              format: "screen",
            });
            if (!alive) break;
            syncLogStatus(snap.log);
            if (consecutiveErrors > 0) {
              consecutiveErrors = 0;
              setReadError("");
            }
            if (snap.terminal.state !== lastObservedState) {
              lastObservedState = snap.terminal.state;
              void onRefreshRef.current();
            }
            if (snap.screen) {
              const screen = snap.screen;
              hiddenBufferRef.current = { items: [], bytes: 0 };
              hasMoreRaw = false;
              await enqueueRender(
                async () => {
                  if (!alive) return;
                  const term = termRef.current;
                  applyingOutputRef.current = true;
                  updateSizeSyncGate();
                  try {
                    if (term && screen.columns > 0 && screen.rows > 0) {
                      const cols = clamp(screen.columns, 2, 400);
                      const rows = clamp(screen.rows, 2, 200);
                      if (term.cols !== cols || term.rows !== rows) {
                        term.resize(cols, rows);
                      }
                      lastSentSizeRef.current = { cols, rows };
                    }
                    term?.reset();
                    if (screen.ansi) await writeTerm(screen.ansi);
                  } finally {
                    applyingOutputRef.current = false;
                    needScreen = false;
                    updateSizeSyncGate();
                  }
                },
                { request: true, force: false },
              );
              if (!alive) break;
              cursor = screen.applied_through_seq;
            }
            if (snap.terminal.state === "closed") break;
          }

          const page = await desktopCall("TerminalRead", {
            id: terminalId,
            format: "raw",
            after: cursor,
            wait: lastObservedState !== "closed",
            idle_ms: 0,
            timeout_ms: 3000,
          });
          if (!alive) break;
          syncLogStatus(page.log);
          if (consecutiveErrors > 0) {
            consecutiveErrors = 0;
            setReadError("");
          }
          if (page.terminal.state !== lastObservedState) {
            lastObservedState = page.terminal.state;
            void onRefreshRef.current();
          }
          if (page.raw) {
            const pageHasMore = page.raw.has_more;
            hasMoreRaw = pageHasMore;
            const events = page.raw.events ?? [];
            if (events.length > 0) {
              if (!visibleRef.current) {
                const spilled = bufferHiddenEvents(events);
                if (spilled) {
                  // Bounded coalesced spill: writes the >512 KiB batch into xterm's
                  // 5000-line scrollback ring in one pass, preserving local scrollback while hidden.
                  await enqueueRender(async () => {
                    await renderChunks(spilled);
                  });
                  if (!alive) break;
                }
              } else {
                const liveChunks = decodeEventsToChunks(events);
                const buf = hiddenBufferRef.current;
                const combined =
                  buf.items.length > 0
                    ? [...buf.items, ...liveChunks]
                    : liveChunks;
                if (buf.items.length > 0) {
                  buf.items = [];
                  buf.bytes = 0;
                }
                await enqueueRender(
                  async () => {
                    await renderChunks(combined);
                  },
                  { request: !pageHasMore, force: false },
                );
                if (!alive) break;
              }
            } else {
              // Empty raw page with has_more=false confirms caught up: release any deferred syncSize.
              flushDeferredSizeSync(false, false);
            }
            cursor = page.raw.next_after;
            if (
              page.terminal.state === "closed" &&
              !pageHasMore &&
              !needScreen
            ) {
              break;
            }
          } else if (page.terminal.state === "closed" && !needScreen) {
            break;
          }
        } catch (err) {
          if (!alive) break;
          const failure = err as { code?: string };
          if (failure.code === "CURSOR_EXPIRED") {
            consecutiveErrors = 0;
            setReadError("");
            hiddenBufferRef.current = { items: [], bytes: 0 };
            hasMoreRaw = false;
            needScreen = true;
            updateSizeSyncGate();
            setHasSyncNotice(true);
            continue;
          }
          if (
            isNonRetryableReadError(failure.code) ||
            lastObservedState === "closed"
          ) {
            if (failure.code !== "NOT_FOUND" && lastObservedState !== "closed") {
              setReadError(
                message("终端读取已停止：{error}", "Terminal stream stopped: {error}", {
                  error: backendMessage(errorText(err)),
                }),
              );
              setReadStopped(true);
            }
            break;
          }
          consecutiveErrors += 1;
          if (consecutiveErrors > MAX_READ_RETRIES) {
            setReadError(
              message(
                "终端读取连续失败 {max} 次，已停止自动重试：{error}",
                "Terminal stream failed {max} times in a row; auto-retry stopped: {error}",
                {
                  max: MAX_READ_RETRIES,
                  error: backendMessage(errorText(err)),
                },
              ),
            );
            setReadStopped(true);
            break;
          }
          const delayMs = Math.min(8000, 500 * 2 ** (consecutiveErrors - 1));
          setReadError(
            message(
              "终端读取异常（第 {count}/{max} 次重试中）：{error}",
              "Terminal stream error (retrying {count}/{max}): {error}",
              {
                count: consecutiveErrors,
                max: MAX_READ_RETRIES,
                error: backendMessage(errorText(err)),
              },
            ),
          );
          await sleep(delayMs);
        }
      }
    };

    void loop();
    return () => {
      alive = false;
      flushHiddenRef.current = null;
      wakeVisibilityRef.current?.();
      wakeVisibilityRef.current = null;
    };
  }, [
    terminalId,
    syncSize,
    termRef,
    stateRef,
    visibleRef,
    lastSentSizeRef,
    applyingOutputRef,
    sizeSyncGateRef,
  ]);

  // Immediately wake paused initial screen fetch or flush buffered background output on tab return.
  useEffect(() => {
    if (!visible) return;
    wakeVisibilityRef.current?.();
    flushHiddenRef.current?.();
  }, [visible]);

  const syncNotice = hasSyncNotice
    ? t("输出过快，已自动同步最新屏幕。", "Output arrived too fast; resynced to the latest screen.")
    : "";
  const logNotice =
    logReason !== null
      ? t(
          "终端历史记录部分缺失（{reason}），不影响当前会话运行。",
          "Terminal history is partially missing ({reason}); the active session is unaffected.",
          { reason: outputLogReasonText(logReason) },
        )
      : "";

  return {
    syncNotice,
    dismissSyncNotice,
    logNotice,
    dismissLogNotice,
    readError,
    readStopped,
  };
}
