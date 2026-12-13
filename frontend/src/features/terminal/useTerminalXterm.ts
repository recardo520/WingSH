import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import { SearchAddon, type ISearchOptions } from "@xterm/addon-search";
import "@xterm/xterm/css/xterm.css";
import {
  desktopCall,
  encodeBytesToBase64,
  errorText,
  isMac,
  type TerminalView,
} from "../../api";
import {
  DEFAULT_TERM_FONT_SIZE,
  type TerminalRuntimeHandle,
} from "../../app/state/coreStore";
import { message, backendMessage, useMessageState, type DisplayMessage } from "../../shared/i18n";
import {
  DARK_SEARCH_DECORATIONS,
  DARK_XTERM_THEME,
  LIGHT_SEARCH_DECORATIONS,
  LIGHT_XTERM_THEME,
} from "./terminalTheme";
import {
  clamp,
  MAX_QUEUED_WRITE_BYTES,
  splitUtf8Chunks,
  utf8Encoder,
  type SizeSyncGate,
} from "./terminalUtils";

export interface UseTerminalXtermOptions {
  terminal: TerminalView;
  visible: boolean;
  fontSize: number;
  resolvedTheme: "light" | "dark";
  onAdjustFont: (next: number) => void;
  onResync: () => void;
  onRefresh: () => Promise<unknown>;
  onCopy: (text: string, label: DisplayMessage) => Promise<void>;
  onNotifyError: (msg: DisplayMessage) => void;
  registerHandle: (id: string, handle: TerminalRuntimeHandle | null) => void;
  updateDims: (id: string, cols: number, rows: number) => void;
}

export interface TerminalSearchState {
  open: boolean;
  query: string;
  setQuery: (next: string) => void;
  caseSensitive: boolean;
  setCaseSensitive: (next: boolean) => void;
  result: { index: number; count: number } | null;
  inputRef: RefObject<HTMLInputElement | null>;
  openSearch: () => void;
  closeSearch: () => void;
  runSearch: (
    query: string,
    direction: "next" | "prev",
    caseSensitive: boolean,
    incremental?: boolean,
  ) => void;
}

export function useTerminalXterm({
  terminal,
  visible,
  fontSize,
  resolvedTheme,
  onAdjustFont,
  onResync,
  onRefresh,
  onCopy,
  onNotifyError,
  registerHandle,
  updateDims,
}: UseTerminalXtermOptions) {
  const containerRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const searchRef = useRef<SearchAddon | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);

  const ownerRef = useRef(terminal.input_owner);
  const stateRef = useRef(terminal.state);
  const visibleRef = useRef(visible);
  visibleRef.current = visible;
  const mountedRef = useRef(true);
  const fontSizeRef = useRef(fontSize);
  fontSizeRef.current = fontSize;
  const themeRef = useRef(resolvedTheme);
  themeRef.current = resolvedTheme;

  const onRefreshRef = useRef(onRefresh);
  const onCopyRef = useRef(onCopy);
  const onErrorRef = useRef(onNotifyError);
  const onAdjustFontRef = useRef(onAdjustFont);
  const onResyncRef = useRef(onResync);
  const updateDimsRef = useRef(updateDims);
  onRefreshRef.current = onRefresh;
  onCopyRef.current = onCopy;
  onErrorRef.current = onNotifyError;
  onAdjustFontRef.current = onAdjustFont;
  onResyncRef.current = onResync;
  updateDimsRef.current = updateDims;

  const writeQueueRef = useRef<Uint8Array[]>([]);
  const queuedBytesRef = useRef(0);
  const drainingRef = useRef(false);
  const lastSentSizeRef = useRef<{ cols: number; rows: number }>({
    cols: 0,
    rows: 0,
  });
  const applyingOutputRef = useRef(false);
  const sizeSyncGateRef = useRef<SizeSyncGate>({
    blocked: true,
    deferred: { pending: false, force: false },
  });

  const [resizeError, setResizeError] = useMessageState();
  const [searchOpen, setSearchOpen] = useState(false);
  const searchOpenRef = useRef(searchOpen);
  searchOpenRef.current = searchOpen;
  const [searchQuery, setSearchQuery] = useState("");
  const [searchCase, setSearchCase] = useState(false);
  const [searchResult, setSearchResult] = useState<{
    index: number;
    count: number;
  } | null>(null);

  const openSearch = useCallback(() => {
    setSearchOpen(true);
    requestAnimationFrame(() => {
      searchInputRef.current?.focus();
      searchInputRef.current?.select();
    });
  }, []);

  const closeSearch = useCallback(() => {
    setSearchOpen(false);
    setSearchResult(null);
    searchRef.current?.clearDecorations();
    termRef.current?.focus();
  }, []);

  const runSearch = useCallback(
    (
      query: string,
      direction: "next" | "prev",
      caseSensitive: boolean,
      incremental = false,
    ) => {
      const addon = searchRef.current;
      if (!addon) return;
      if (!query) {
        addon.clearDecorations();
        setSearchResult(null);
        return;
      }
      const opts: ISearchOptions = {
        caseSensitive,
        incremental,
        decorations:
          themeRef.current === "light"
            ? LIGHT_SEARCH_DECORATIONS
            : DARK_SEARCH_DECORATIONS,
      };
      if (direction === "next") addon.findNext(query, opts);
      else addon.findPrevious(query, opts);
    },
    [],
  );

  const clearWriteQueue = useCallback(() => {
    writeQueueRef.current = [];
    queuedBytesRef.current = 0;
  }, []);

  useEffect(() => {
    ownerRef.current = terminal.input_owner;
    stateRef.current = terminal.state;
    if (terminal.input_owner !== "human" || terminal.state !== "ready") {
      clearWriteQueue();
    }
    if (terminal.state !== "ready") {
      setResizeError("");
    }
  }, [terminal.input_owner, terminal.state, clearWriteQueue]);

  const drainWriteQueue = useCallback(async () => {
    if (drainingRef.current) return;
    drainingRef.current = true;
    try {
      while (mountedRef.current && writeQueueRef.current.length > 0) {
        if (ownerRef.current !== "human" || stateRef.current !== "ready") {
          clearWriteQueue();
          return;
        }
        const chunk = writeQueueRef.current.shift()!;
        queuedBytesRef.current = Math.max(
          0,
          queuedBytesRef.current - chunk.length,
        );
        try {
          await desktopCall("TerminalWrite", {
            id: terminal.id,
            data: encodeBytesToBase64(chunk),
          });
        } catch (err) {
          const dropped = writeQueueRef.current.length;
          clearWriteQueue();
          if (mountedRef.current) {
            const detail = backendMessage(errorText(err));
            onErrorRef.current(
              dropped > 0
                ? message(
                    "终端输入失败（已停止发送剩余内容）：{error}",
                    "Terminal input failed (remaining input dropped): {error}",
                    { error: detail },
                  )
                : message("终端输入失败：{error}", "Terminal input failed: {error}", {
                    error: detail,
                  }),
            );
          }
          return;
        }
      }
    } finally {
      drainingRef.current = false;
    }
  }, [terminal.id, clearWriteQueue]);

  const sendInput = useCallback(
    (text: string) => {
      if (!text) return;
      if (ownerRef.current !== "human" || stateRef.current !== "ready") return;
      const bytes = utf8Encoder.encode(text);
      if (bytes.length === 0) return;
      if (queuedBytesRef.current + bytes.length > MAX_QUEUED_WRITE_BYTES) {
        onErrorRef.current(
          message(
            "单次排队输入超过 {kib} KiB 上限，已阻止发送。",
            "Queued input exceeds the {kib} KiB limit and was blocked.",
            { kib: Math.floor(MAX_QUEUED_WRITE_BYTES / 1024) },
          ),
        );
        return;
      }
      for (const chunk of splitUtf8Chunks(bytes)) {
        writeQueueRef.current.push(chunk);
      }
      queuedBytesRef.current += bytes.length;
      void drainWriteQueue();
    },
    [drainWriteQueue],
  );

  const pasteIntoTerminal = useCallback((text: string) => {
    if (!text) return;
    if (ownerRef.current !== "human" || stateRef.current !== "ready") return;
    termRef.current?.paste(text);
  }, []);

  const focusTerminal = useCallback(() => {
    termRef.current?.focus();
  }, []);

  const clearTerminal = useCallback(() => {
    termRef.current?.clear();
    termRef.current?.focus();
  }, []);

  const syncSize = useCallback(
    (force = false) => {
      const container = containerRef.current;
      const term = termRef.current;
      const fit = fitRef.current;
      if (!container || !term || !fit) return;
      if (
        !visibleRef.current ||
        container.clientWidth < 32 ||
        container.clientHeight < 24
      ) {
        return;
      }
      const gate = sizeSyncGateRef.current;
      if (applyingOutputRef.current || gate.blocked) {
        gate.deferred.pending = true;
        if (force) gate.deferred.force = true;
        return;
      }
      gate.deferred.pending = false;
      gate.deferred.force = false;
      try {
        fit.fit();
      } catch {
        return;
      }
      const cols = clamp(term.cols, 2, 400);
      const rows = clamp(term.rows, 2, 200);
      updateDimsRef.current(terminal.id, cols, rows);
      if (stateRef.current !== "ready") return;
      if (
        !force &&
        lastSentSizeRef.current.cols === cols &&
        lastSentSizeRef.current.rows === rows
      ) {
        return;
      }
      lastSentSizeRef.current = { cols, rows };
      void desktopCall("TerminalResize", terminal.id, cols, rows)
        .then(() => {
          if (mountedRef.current) setResizeError("");
        })
        .catch((err) => {
          if (!mountedRef.current || stateRef.current !== "ready") return;
          const failure = err as { code?: string };
          if (failure.code === "NOT_FOUND") return;
          lastSentSizeRef.current = { cols: 0, rows: 0 };
          if (failure.code === "CONNECTION_UNAVAILABLE") {
            setResizeError("");
            void onRefreshRef.current();
            return;
          }
          setResizeError(
            message("终端尺寸同步失败：{error}", "Failed to sync terminal size: {error}", {
              error: backendMessage(errorText(err)),
            }),
          );
        });
    },
    [terminal.id],
  );

  // Register handle so RightDock Inspector can trigger search/resync/copy/paste cleanly.
  useEffect(() => {
    registerHandle(terminal.id, {
      cols: termRef.current?.cols ?? 100,
      rows: termRef.current?.rows ?? 30,
      openSearch,
      resync: () => onResyncRef.current(),
      copySelection: () => {
        const sel = termRef.current?.getSelection() ?? "";
        if (!sel) {
          onErrorRef.current(
            message("请先在终端内选中要复制的文本", "Select text in the terminal to copy first"),
          );
          return;
        }
        void onCopyRef.current(sel, message("已复制终端选区", "Copied terminal selection"));
      },
      paste: () => {
        if (ownerRef.current !== "human" || stateRef.current !== "ready") return;
        void navigator.clipboard
          .readText()
          .then((text) => pasteIntoTerminal(text))
          .catch((err) =>
            onErrorRef.current(
              message("读取剪贴板失败：{error}", "Failed to read clipboard: {error}", {
                error: backendMessage(errorText(err)),
              }),
            ),
          );
      },
    });
    return () => registerHandle(terminal.id, null);
  }, [terminal.id, registerHandle, openSearch, pasteIntoTerminal]);

  useEffect(() => {
    mountedRef.current = true;
    const container = containerRef.current;
    if (!container) return;

    const term = new Terminal({
      allowProposedApi: true,
      cursorBlink: true,
      cursorStyle: "bar",
      cursorWidth: 2,
      scrollback: 5000,
      fontSize: fontSizeRef.current,
      lineHeight: 1.46,
      fontWeight: "400",
      fontWeightBold: "600",
      fontFamily:
        '"SF Mono", Menlo, "JetBrains Mono", Monaco, "Cascadia Mono", Consolas, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", monospace',
      theme:
        themeRef.current === "light" ? LIGHT_XTERM_THEME : DARK_XTERM_THEME,
    });
    const fit = new FitAddon();
    const unicode11 = new Unicode11Addon();
    const search = new SearchAddon({ highlightLimit: 1000 });
    term.loadAddon(fit);
    term.loadAddon(unicode11);
    term.unicode.activeVersion = "11";
    term.loadAddon(search);
    term.open(container);
    termRef.current = term;
    fitRef.current = fit;
    searchRef.current = search;

    if (
      visibleRef.current &&
      container.clientWidth >= 32 &&
      container.clientHeight >= 24
    ) {
      try {
        fit.fit();
      } catch {
        // rAF syncSize below will retry.
      }
    }

    const searchDisposable = search.onDidChangeResults((res) => {
      setSearchResult({ index: res.resultIndex, count: res.resultCount });
    });

    term.attachCustomKeyEventHandler((event) => {
      if (event.isComposing || event.keyCode === 229) return true;
      if (event.type !== "keydown") return true;

      const key = event.key.toLowerCase();
      const mod = isMac
        ? event.metaKey && !event.ctrlKey && !event.altKey
        : event.ctrlKey && !event.metaKey && !event.altKey;

      // Bubble app navigation shortcuts out of xterm without hijacking Linux Ctrl+K/B/W/T.
      const globalNavChord = isMac
        ? (mod &&
            (key === "k" ||
              key === "b" ||
              key === "t" ||
              key === "w" ||
              key === "i" ||
              key === "," ||
              (key >= "1" && key <= "9" && !event.shiftKey) ||
              (event.shiftKey &&
                (key === "a" ||
                  event.key === "[" ||
                  event.key === "]" ||
                  event.key === "{" ||
                  event.key === "}")))) ||
          (event.metaKey &&
            event.altKey &&
            !event.ctrlKey &&
            !event.shiftKey &&
            (event.key === "ArrowLeft" || event.key === "ArrowRight"))
        : (event.ctrlKey &&
            event.shiftKey &&
            !event.metaKey &&
            !event.altKey &&
            (key === "k" ||
              key === "b" ||
              key === "t" ||
              key === "w" ||
              key === "a" ||
              key === "i")) ||
          (event.altKey &&
            event.shiftKey &&
            !event.metaKey &&
            !event.ctrlKey &&
            (event.key === "[" ||
              event.key === "]" ||
              event.key === "{" ||
              event.key === "}"));
      if (globalNavChord) return false;

      const searchChord = isMac
        ? mod && !event.shiftKey && key === "f"
        : mod && event.shiftKey && key === "f";
      if (searchChord) {
        event.preventDefault();
        openSearch();
        return false;
      }

      if (mod && !event.shiftKey && (key === "=" || key === "+")) {
        event.preventDefault();
        onAdjustFontRef.current(fontSizeRef.current + 1);
        return false;
      }
      if (mod && !event.shiftKey && key === "-") {
        event.preventDefault();
        onAdjustFontRef.current(fontSizeRef.current - 1);
        return false;
      }
      if (mod && !event.shiftKey && key === "0") {
        event.preventDefault();
        onAdjustFontRef.current(DEFAULT_TERM_FONT_SIZE);
        return false;
      }

      const copyChord = isMac
        ? event.metaKey && !event.ctrlKey && !event.altKey && key === "c"
        : event.ctrlKey && event.shiftKey && !event.altKey && key === "c";
      if (copyChord && term.hasSelection()) {
        event.preventDefault();
        void onCopyRef.current(
          term.getSelection(),
          message("已复制终端选区", "Copied terminal selection"),
        );
        return false;
      }

      const pasteChord = isMac
        ? event.metaKey && !event.ctrlKey && !event.altKey && key === "v"
        : event.ctrlKey && event.shiftKey && !event.altKey && key === "v";
      if (pasteChord) {
        event.preventDefault();
        if (ownerRef.current === "human" && stateRef.current === "ready") {
          void navigator.clipboard
            .readText()
            .then((text) => pasteIntoTerminal(text))
            .catch((err) =>
              onErrorRef.current(
                message("读取剪贴板失败：{error}", "Failed to read clipboard: {error}", {
                  error: backendMessage(errorText(err)),
                }),
              ),
            );
        }
        return false;
      }
      return true;
    });

    const dataDisposable = term.onData((data) => {
      sendInput(data);
    });

    let resizeTimer: ReturnType<typeof setTimeout> | undefined;
    const observer = new ResizeObserver(() => {
      if (!visibleRef.current) return;
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => syncSize(false), 120);
    });
    observer.observe(container);
    const raf = visibleRef.current
      ? requestAnimationFrame(() => syncSize(true))
      : 0;

    return () => {
      mountedRef.current = false;
      clearWriteQueue();
      if (raf) cancelAnimationFrame(raf);
      clearTimeout(resizeTimer);
      observer.disconnect();
      searchDisposable.dispose();
      dataDisposable.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
      searchRef.current = null;
    };
  }, [
    terminal.id,
    sendInput,
    pasteIntoTerminal,
    syncSize,
    clearWriteQueue,
    openSearch,
  ]);

  useEffect(() => {
    const term = termRef.current;
    if (!term || term.options.fontSize === fontSize) return;
    term.options.fontSize = fontSize;
    if (!visibleRef.current) return;
    const raf = requestAnimationFrame(() => syncSize(false));
    return () => cancelAnimationFrame(raf);
  }, [fontSize, syncSize]);

  useEffect(() => {
    if (!visible) return;
    const raf = requestAnimationFrame(() => {
      syncSize(stateRef.current === "ready");
      // Keyboard tab navigation owns focus until the user enters the terminal.
      const focused = document.activeElement;
      const navigatingTabs = focused?.closest('[role="tab"]') && focused.matches(":focus-visible");
      if (!searchOpenRef.current && !navigatingTabs) termRef.current?.focus();
    });
    return () => cancelAnimationFrame(raf);
  }, [visible, terminal.state, syncSize]);

  useEffect(() => {
    const term = termRef.current;
    if (!term) return;
    term.options.theme =
      resolvedTheme === "light" ? LIGHT_XTERM_THEME : DARK_XTERM_THEME;
  }, [resolvedTheme]);

  const search: TerminalSearchState = {
    open: searchOpen,
    query: searchQuery,
    setQuery: setSearchQuery,
    caseSensitive: searchCase,
    setCaseSensitive: setSearchCase,
    result: searchResult,
    inputRef: searchInputRef,
    openSearch,
    closeSearch,
    runSearch,
  };

  return {
    containerRef,
    termRef,
    stateRef,
    visibleRef,
    lastSentSizeRef,
    applyingOutputRef,
    sizeSyncGateRef,
    syncSize,
    resizeError,
    pasteIntoTerminal,
    focusTerminal,
    clearTerminal,
    search,
  };
}
