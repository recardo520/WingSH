import { AliasContextMenu } from "../../shared/ui/AliasContextMenu";
import {
  WrapLayout,
  sliceNowrapLine,
  type ScrollAnchor,
  type Metrics,
} from "./outputLayout";
import { extractSelectionText } from "./outputSelection";
import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type CSSProperties,
} from "react";
import { type OutputBuffer } from "./outputBuffer";
import { useI18n } from "../../shared/i18n";

const OVERSCAN_ROWS = 12;
const MAX_SCROLL_HEIGHT = 12_000_000;
const FOLLOW_BOTTOM_SLOP = 28;
const RESUME_BOTTOM_SLOP = 8;

export interface OutputViewerProps {
  onInspectAlias?: (alias: string) => void;
  onCopySelection?: (text: string) => void;
  buffer: OutputBuffer;
  version: number;
  jobKey: string;
  wrap: boolean;
  following: boolean;
  followTrigger: number;
  onFollowingChange: (next: boolean) => void;
  emptyMessage: string;
  visible: boolean;
  sourceVisible: boolean;
  loading?: boolean;
}

export const OutputViewer = memo(function OutputViewer({
  onInspectAlias,
  onCopySelection,
  buffer,
  version,
  jobKey,
  wrap,
  following,
  followTrigger,
  onFollowingChange,
  emptyMessage,
  visible,
  sourceVisible,
  loading = false,
}: OutputViewerProps) {
  const { t } = useI18n();
  const scrollerRef = useRef<HTMLDivElement>(null);
  const probeRef = useRef<HTMLDivElement>(null);
  const rowsHostRef = useRef<HTMLDivElement>(null);
  const layoutRef = useRef<WrapLayout | null>(null);
  if (!layoutRef.current) layoutRef.current = new WrapLayout();
  const layout = layoutRef.current;

  const sessionTokenRef = useRef(0);
  const followingRef = useRef(following);
  followingRef.current = following;
  const wrapRef = useRef(wrap);
  const programmaticUntilRef = useRef(0);
  const anchorRef = useRef<ScrollAnchor | null>(null);
  const scrollRafRef = useRef<number | undefined>(undefined);
  const lastLayoutVersionRef = useRef(-1);
  const lastLayoutSignatureRef = useRef("");
  const resumeScrollRef = useRef<{ top: number; left: number; version: number; waitForReload: boolean } | null>(null);
  const wasVisibleRef = useRef(visible);
  const wasSourceVisibleRef = useRef(sourceVisible);

  const [metrics, setMetrics] = useState<Metrics>({
    viewportWidth: 800,
    viewportHeight: 400,
    contentWidth: 760,
    charWidth: 7.5,
    lineHeight: 21,
  });
  const [scrollState, setScrollState] = useState({
    scrollTop: 0,
    scrollLeft: 0,
  });
  const [, setMeasureTick] = useState(0);

  const setProgrammaticScrollTop = useCallback((el: HTMLDivElement, top: number) => {
    const clamped = Math.max(0, top);
    programmaticUntilRef.current = performance.now() + 80;
    el.scrollTop = clamped;
    setScrollState((prev) =>
      Math.abs(prev.scrollTop - clamped) < 0.5
        ? prev
        : { ...prev, scrollTop: clamped },
    );
  }, []);

  // Reset per-job layout/cache cleanly on task switch so old data never leaks.
  useEffect(() => {
    sessionTokenRef.current++;
    layout.reset();
    lastLayoutVersionRef.current = -1;
    lastLayoutSignatureRef.current = "";
    anchorRef.current = null;
    resumeScrollRef.current = null;
    setScrollState({ scrollTop: 0, scrollLeft: 0 });
    if (scrollerRef.current) {
      setProgrammaticScrollTop(scrollerRef.current, 0);
    }
    return () => {
      if (scrollRafRef.current !== undefined) {
        cancelAnimationFrame(scrollRafRef.current);
        scrollRafRef.current = undefined;
      }
    };
  }, [jobKey, layout, setProgrammaticScrollTop]);

  // Measure viewport & font metrics cleanly via ResizeObserver.
  const measureMetrics = useCallback(() => {
    const scroller = scrollerRef.current;
    const probe = probeRef.current;
    if (!scroller || !probe) return;
    const rect = scroller.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;

    const style = getComputedStyle(scroller);
    const padX =
      (parseFloat(style.paddingLeft) || 0) +
      (parseFloat(style.paddingRight) || 0);
    const probeRect = probe.getBoundingClientRect();
    const charWidth =
      probeRect.width > 0 ? probeRect.width / 10 : 7.5;
    const lineHeight =
      probeRect.height > 0 ? probeRect.height : 21;
    const contentWidth = Math.max(80, scroller.clientWidth - padX);

    setMetrics((prev) => {
      if (
        Math.abs(prev.viewportWidth - scroller.clientWidth) < 1 &&
        Math.abs(prev.viewportHeight - scroller.clientHeight) < 1 &&
        Math.abs(prev.contentWidth - contentWidth) < 1 &&
        Math.abs(prev.charWidth - charWidth) < 0.05 &&
        Math.abs(prev.lineHeight - lineHeight) < 0.25
      ) {
        return prev;
      }
      return {
        viewportWidth: scroller.clientWidth,
        viewportHeight: scroller.clientHeight,
        contentWidth,
        charWidth,
        lineHeight,
      };
    });
  }, []);

  useEffect(() => {
    if (!visible) return;
    const token = sessionTokenRef.current;
    measureMetrics();
    const scroller = scrollerRef.current;
    const probe = probeRef.current;
    if (!scroller || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      if (token !== sessionTokenRef.current) return;
      measureMetrics();
    });
    ro.observe(scroller);
    if (probe) ro.observe(probe);
    return () => ro.disconnect();
  }, [visible, measureMetrics]);

  // Capture current anchor helper (used before layout shifts / wrap changes / eviction)
  const captureAnchor = useCallback(
    (scrollTop: number, currentWrap: boolean): ScrollAnchor | null => {
      if (buffer.isEmpty) return null;
      if (currentWrap) {
        if (layout.length === 0) return null;
        const scale =
          layout.totalHeight > MAX_SCROLL_HEIGHT
            ? MAX_SCROLL_HEIGHT / layout.totalHeight
            : 1;
        const virtualTop = scrollTop / scale;
        const idx = layout.findIndexAtOffset(virtualTop);
        const item = layout.getItem(idx);
        if (!item) return null;
        const itemTop = layout.getTop(idx);
        return {
          lineId: item.lineId,
          charOffset: item.start,
          offsetWithinItem: Math.max(0, virtualTop - itemTop),
        };
      } else {
        const totalVirtual = buffer.lineCount * metrics.lineHeight;
        const scale =
          totalVirtual > MAX_SCROLL_HEIGHT
            ? MAX_SCROLL_HEIGHT / totalVirtual
            : 1;
        const virtualTop = scrollTop / scale;
        const idx = Math.max(
          0,
          Math.min(
            buffer.lineCount - 1,
            Math.floor(virtualTop / metrics.lineHeight),
          ),
        );
        const line = buffer.getLine(idx);
        if (!line) return null;
        return {
          lineId: line.id,
          charOffset: 0,
          offsetWithinItem: Math.max(0, virtualTop - idx * metrics.lineHeight),
        };
      }
    },
    [buffer, layout, metrics.lineHeight],
  );

  // Sync wrap layout when buffer version, wrap mode, or width/font metrics change.
  const layoutSignature = `${wrap ? "W" : "N"}:${Math.round(metrics.contentWidth)}:${metrics.charWidth.toFixed(2)}:${metrics.lineHeight.toFixed(2)}`;
  const needsLayoutSync =
    lastLayoutVersionRef.current !== version ||
    lastLayoutSignatureRef.current !== layoutSignature;

  if (needsLayoutSync) {
    const geometryChanged =
      lastLayoutSignatureRef.current !== "" &&
      lastLayoutSignatureRef.current !== layoutSignature;
    if (
      geometryChanged &&
      scrollerRef.current &&
      !followingRef.current &&
      !anchorRef.current
    ) {
      anchorRef.current = captureAnchor(
        scrollerRef.current.scrollTop,
        wrapRef.current,
      );
    }
    if (geometryChanged) {
      layout.clearMeasurements();
    }
    if (wrap) {
      layout.syncIncremental(
        buffer,
        metrics.contentWidth,
        metrics.charWidth,
        metrics.lineHeight,
        geometryChanged,
      );
    }
    lastLayoutVersionRef.current = version;
    lastLayoutSignatureRef.current = layoutSignature;
    wrapRef.current = wrap;
  }

  // Compute virtual height & visible slice
  const totalVirtualHeight = wrap
    ? layout.totalHeight
    : buffer.lineCount * metrics.lineHeight;
  const scrollScale =
    totalVirtualHeight > MAX_SCROLL_HEIGHT
      ? MAX_SCROLL_HEIGHT / totalVirtualHeight
      : 1;
  const spacerHeight = Math.ceil(totalVirtualHeight * scrollScale);

  const virtualScrollTop = scrollState.scrollTop / scrollScale;
  const virtualViewportHeight = metrics.viewportHeight / scrollScale;

  let startIdx = 0;
  let endIdx = -1;
  let offsetTop = 0;

  if (!buffer.isEmpty) {
    if (wrap) {
      const n = layout.length;
      if (n > 0) {
        const firstVis = layout.findIndexAtOffset(virtualScrollTop);
        const lastVis = layout.findIndexAtOffset(
          virtualScrollTop + virtualViewportHeight,
        );
        startIdx = Math.max(0, firstVis - OVERSCAN_ROWS);
        endIdx = Math.min(n - 1, lastVis + OVERSCAN_ROWS);
        offsetTop = layout.getTop(startIdx) * scrollScale;
      }
    } else {
      const n = buffer.lineCount;
      const lh = Math.max(1, metrics.lineHeight);
      const firstVis = Math.floor(virtualScrollTop / lh);
      const lastVis = Math.ceil((virtualScrollTop + virtualViewportHeight) / lh);
      startIdx = Math.max(0, firstVis - OVERSCAN_ROWS);
      endIdx = Math.min(n - 1, lastVis + OVERSCAN_ROWS);
      offsetTop = startIdx * lh * scrollScale;
    }
  }

  useLayoutEffect(() => {
    if ((wasVisibleRef.current && !visible) || (wasSourceVisibleRef.current && !sourceVisible)) {
      resumeScrollRef.current = {
        top: scrollState.scrollTop,
        left: scrollState.scrollLeft,
        version,
        // Leaving the page resumes its reader; switching detail tabs keeps the same buffer.
        waitForReload: !sourceVisible,
      };
    }
    wasVisibleRef.current = visible;
    wasSourceVisibleRef.current = sourceVisible;
  }, [visible, sourceVisible, version, scrollState.scrollTop, scrollState.scrollLeft]);

  // Restore scroll position on follow / head eviction / wrap / resize / tab switch.
  useLayoutEffect(() => {
    const scroller = scrollerRef.current;
    if (!scroller || !visible) return;
    if (following) {
      resumeScrollRef.current = null;
      const target = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
      if (Math.abs(scroller.scrollTop - target) > 1) {
        setProgrammaticScrollTop(scroller, scroller.scrollHeight);
      }
      return;
    }
    const resume = resumeScrollRef.current;
    if (resume) {
      if (resume.waitForReload && (loading || version <= resume.version || buffer.isEmpty)) return;
      resumeScrollRef.current = null;
      setProgrammaticScrollTop(scroller, resume.top);
      scroller.scrollLeft = resume.left;
      anchorRef.current = captureAnchor(scroller.scrollTop, wrap);
      return;
    }

    const anchor = anchorRef.current;
    if (!anchor || buffer.isEmpty) return;

    let nextVirtualTop: number | null = null;
    if (wrap) {
      const idx = layout.findAnchorItemIndex(anchor.lineId, anchor.charOffset);
      if (idx >= 0) {
        nextVirtualTop = layout.getTop(idx) + anchor.offsetWithinItem;
      } else {
        // Anchor line was evicted from head -> clamp to top of retained buffer
        nextVirtualTop = 0;
        anchorRef.current = captureAnchor(0, true);
      }
    } else {
      const idx = buffer.findLineIndexById(anchor.lineId);
      if (idx >= 0) {
        nextVirtualTop = idx * metrics.lineHeight + anchor.offsetWithinItem;
      } else {
        nextVirtualTop = 0;
        anchorRef.current = captureAnchor(0, false);
      }
    }

    if (nextVirtualTop !== null) {
      const targetScrollTop = nextVirtualTop * scrollScale;
      if (Math.abs(scroller.scrollTop - targetScrollTop) > 1) {
        setProgrammaticScrollTop(scroller, targetScrollTop);
      }
    }
  }, [
    version,
    wrap,
    following,
    followTrigger,
    visible,
    loading,
    metrics.contentWidth,
    metrics.viewportHeight,
    metrics.charWidth,
    metrics.lineHeight,
    buffer,
    layout,
    scrollScale,
    captureAnchor,
    setProgrammaticScrollTop,
  ]);

  // Measure actually rendered wrapped rows and reconcile heights / scroll anchor.
  useLayoutEffect(() => {
    const scroller = scrollerRef.current;
    if (!scroller || !visible) return;
    const token = sessionTokenRef.current;

    if (wrap && rowsHostRef.current && !buffer.isEmpty) {
      let totalDeltaAboveViewport = 0;
      let anyChanged = false;
      const children = rowsHostRef.current.children;
      const curVirtualTop = scroller.scrollTop / scrollScale;

      for (let i = 0; i < children.length; i++) {
        const el = children[i] as HTMLElement;
        const key = el.dataset.itemKey;
        if (!key) continue;
        const measuredHeight = el.getBoundingClientRect().height;
        if (measuredHeight <= 0) continue;
        const idxBefore = layout.getIndexByKey(key);
        const itemTopBefore =
          idxBefore >= 0 ? layout.getTop(idxBefore) : Number.POSITIVE_INFINITY;
        const { delta } = layout.updateMeasuredHeight(key, measuredHeight);
        if (delta !== 0) {
          anyChanged = true;
          if (!followingRef.current && itemTopBefore + 1 < curVirtualTop) {
            totalDeltaAboveViewport += delta;
          }
        }
      }

      if (anyChanged && token === sessionTokenRef.current) {
        if (followingRef.current) {
          setProgrammaticScrollTop(scroller, scroller.scrollHeight);
        } else if (totalDeltaAboveViewport !== 0) {
          setProgrammaticScrollTop(
            scroller,
            scroller.scrollTop + totalDeltaAboveViewport * scrollScale,
          );
        }
        setMeasureTick((t) => t + 1);
      }
    }
  });

  const handleScroll = useCallback(() => {
    const el = scrollerRef.current;
    if (!el || !visible) return;
    const isProgrammatic = performance.now() < programmaticUntilRef.current;
    const distanceToBottom = el.scrollHeight - el.scrollTop - el.clientHeight;

    if (!isProgrammatic) {
      if (followingRef.current && distanceToBottom > FOLLOW_BOTTOM_SLOP) {
        followingRef.current = false;
        anchorRef.current = captureAnchor(el.scrollTop, wrap);
        onFollowingChange(false);
      } else if (!followingRef.current) {
        if (distanceToBottom <= RESUME_BOTTOM_SLOP && el.scrollHeight > el.clientHeight) {
          followingRef.current = true;
          anchorRef.current = null;
          onFollowingChange(true);
        } else {
          anchorRef.current = captureAnchor(el.scrollTop, wrap);
        }
      }
    }

    if (scrollRafRef.current === undefined) {
      const token = sessionTokenRef.current;
      scrollRafRef.current = requestAnimationFrame(() => {
        scrollRafRef.current = undefined;
        if (token !== sessionTokenRef.current || !scrollerRef.current) return;
        const cur = scrollerRef.current;
        setScrollState((prev) =>
          Math.abs(prev.scrollTop - cur.scrollTop) < 0.5 &&
          Math.abs(prev.scrollLeft - cur.scrollLeft) < 0.5
            ? prev
            : { scrollTop: cur.scrollTop, scrollLeft: cur.scrollLeft },
        );
      });
    }
  }, [visible, wrap, captureAnchor, onFollowingChange]);

  const handleWheel = useCallback(
    (e: React.WheelEvent<HTMLDivElement>) => {
      if (e.deltaY < 0 && followingRef.current && scrollerRef.current) {
        followingRef.current = false;
        anchorRef.current = captureAnchor(scrollerRef.current.scrollTop, wrap);
        onFollowingChange(false);
      }
    },
    [captureAnchor, onFollowingChange, wrap],
  );

  const handleCopy = useCallback(
    (e: ClipboardEvent<HTMLDivElement>) => {
      const sel = window.getSelection();
      if (!sel || sel.isCollapsed || sel.rangeCount === 0) return;
      const exact = extractSelectionText(buffer, sel.getRangeAt(0));
      if (exact !== null) {
        e.preventDefault();
        e.clipboardData.setData("text/plain", exact);
      }
    },
    [buffer],
  );

  const nowrapWidth = wrap
    ? undefined
    : Math.max(
        metrics.contentWidth,
        Math.ceil(buffer.maxLineCols * metrics.charWidth) + 24,
      );

  const rows: React.ReactNode[] = [];
  if (!buffer.isEmpty && endIdx >= startIdx) {
    if (wrap) {
      for (let i = startIdx; i <= endIdx; i++) {
        const item = layout.getItem(i);
        if (!item) continue;
        const lineIdx = buffer.findLineIndexById(item.lineId);
        const line = lineIdx >= 0 ? buffer.getLine(lineIdx) : undefined;
        if (!line) continue;
        const slice =
          item.start === 0 && item.end === line.text.length
            ? line.text
            : line.text.slice(item.start, item.end);
        rows.push(
          <div
            key={item.key}
            className="output-row"
            data-item-key={item.key}
            data-line-id={item.lineId}
            data-start={item.start}
          >
            {slice}
          </div>,
        );
      }
    } else {
      for (let i = startIdx; i <= endIdx; i++) {
        const line = buffer.getLine(i);
        if (!line) continue;
        const sliced = sliceNowrapLine(
          line,
          scrollState.scrollLeft,
          metrics.viewportWidth,
          metrics.charWidth,
        );
        rows.push(
          <div
            key={line.id}
            className="output-row"
            data-line-id={line.id}
            data-start={sliced.start}
            style={
              sliced.paddingLeft > 0
                ? { paddingLeft: `${sliced.paddingLeft}px` }
                : undefined
            }
          >
            {sliced.text}
          </div>,
        );
      }
    }
  }

  return (
    <AliasContextMenu onInspectAlias={onInspectAlias} onCopySelection={onCopySelection} getSelection={() => {
      const selection = window.getSelection();
      if (!selection || selection.isCollapsed || !selection.rangeCount) return "";
      const range = selection.getRangeAt(0);
      if (!scrollerRef.current?.contains(range.startContainer) || !scrollerRef.current.contains(range.endContainer)) return "";
      return extractSelectionText(buffer, range) ?? "";
    }}>
    <div
      ref={scrollerRef}
      className={`output output-viewport ${wrap ? "wrapped" : ""}`}
      tabIndex={0}
      aria-label={t("任务输出", "Job output")}
      onScroll={handleScroll}
      onWheel={handleWheel}
      onCopy={handleCopy}
      style={
        {
          "--output-line-height": `${metrics.lineHeight}px`,
        } as CSSProperties
      }
    >
      <div className="output-probe" ref={probeRef} aria-hidden="true">
        MMMMMMMMMM
      </div>
      {buffer.isEmpty ? (
        <div className="output-empty">{emptyMessage}</div>
      ) : (
        <div
          className="output-spacer"
          style={{
            height: `${spacerHeight}px`,
            width: nowrapWidth ? `${nowrapWidth}px` : "100%",
          }}
        >
          <div
            ref={rowsHostRef}
            className="output-rows"
            style={{ transform: `translateY(${offsetTop}px)` }}
          >
            {rows}
          </div>
        </div>
      )}
    </div>
    </AliasContextMenu>
  );
});
