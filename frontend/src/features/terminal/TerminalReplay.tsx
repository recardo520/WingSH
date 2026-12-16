import { useEffect, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { SearchAddon, type ISearchOptions } from "@xterm/addon-search";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import "@xterm/xterm/css/xterm.css";
import {
  desktopCall,
  decodeBase64ToBytes,
  errorText,
  type TerminalHistoryPage,
  type TerminalSession,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { useI18n, message, useMessageState, backendMessage } from "../../shared/i18n";
import { useFeedbackStore, usePreferencesStore } from "../../app/state/coreStore";
import {
  DARK_SEARCH_DECORATIONS,
  DARK_XTERM_THEME,
  LIGHT_SEARCH_DECORATIONS,
  LIGHT_XTERM_THEME,
} from "./terminalTheme";
import { OutputLogNotice } from "../output/OutputLogNotice";

export function TerminalReplay({ session }: { session: TerminalSession }) {
  const [position, setPosition] = useState({ tail: true, version: 0 });
  const [query, setQuery] = useState("");

  return (
    <div className="terminal-replay">
      <ReplayCanvas
        key={`${session.terminal.id}:${position.version}`}
        session={session}
        tail={position.tail}
        query={query}
        onQueryChange={setQuery}
        onSelectTail={(tail) =>
          setPosition((p) => ({ tail, version: p.version + 1 }))
        }
      />
    </div>
  );
}

function ReplayCanvas({
  session,
  tail,
  query,
  onQueryChange,
  onSelectTail,
}: {
  session: TerminalSession;
  tail: boolean;
  query: string;
  onQueryChange: (next: string) => void;
  onSelectTail: (tail: boolean) => void;
}) {
  const { t } = useI18n();
  const resolvedTheme = usePreferencesStore((s) => s.resolvedTheme);
  const termFontSize = usePreferencesStore((s) => s.termFontSize);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const hostRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const searchRef = useRef<SearchAddon | null>(null);
  const requestRef = useRef<(() => Promise<void>) | null>(null);
  const themeRef = useRef(resolvedTheme);
  themeRef.current = resolvedTheme;
  const sizeRef = useRef(termFontSize);
  sizeRef.current = termFontSize;
  const [page, setPage] = useState<TerminalHistoryPage | null>(null);
  const [error, setError] = useMessageState();
  const [dimensions, setDimensions] = useState({ columns: session.columns, rows: session.rows });
  const [busy, setBusy] = useState(true);
  const [match, setMatch] = useMessageState();
  const [searchResult, setSearchResult] = useState<{
    index: number;
    count: number;
  } | null>(null);

  useEffect(() => {
    if (!hostRef.current) return;
    // Read-only replay instance: fixed to recorded (columns, rows) with
    // disableStdin: true and SearchAddon only.
    const term = new Terminal({
      allowProposedApi: true,
      cols: session.columns,
      rows: session.rows,
      disableStdin: true,
      cursorBlink: false,
      cursorInactiveStyle: "none",
      scrollback: 5000,
      fontSize: sizeRef.current,
      lineHeight: 1.46,
      fontFamily: '"SF Mono", Menlo, monospace',
      theme: themeRef.current === "light" ? LIGHT_XTERM_THEME : DARK_XTERM_THEME,
    });
    const unicode = new Unicode11Addon();
    term.loadAddon(unicode);
    term.unicode.activeVersion = "11";
    const search = new SearchAddon({ highlightLimit: 1000 });
    term.loadAddon(search);
    term.open(hostRef.current);
    termRef.current = term;
    searchRef.current = search;

    const searchDisposable = search.onDidChangeResults((res) => {
      setSearchResult({ index: res.resultIndex, count: res.resultCount });
    });

    let alive = true;
    let reading = false;
    let cursor = 0;
    let initialized = false;
    const write = (data: string | Uint8Array) =>
      new Promise<void>((resolve) => {
        if (!alive) {
          resolve();
          return;
        }
        term.write(data, resolve);
      });

    const read = async (initial: boolean) => {
      if (reading || !alive) return;
      reading = true;
      setBusy(true);
      setError("");
      try {
        const next = await desktopCall(
          "TerminalHistoryRead",
          session.terminal.id,
          initial ? 0 : cursor,
          initial && tail,
        );
        if (!alive) return;
        if (initial) {
          term.reset();
          term.resize(
            next.screen?.columns ?? session.columns,
            next.screen?.rows ?? session.rows,
          );
          if (next.screen?.ansi) await write(next.screen.ansi);
        }
        if (!alive) return;
        for (const event of next.events ?? []) {
          if (!alive) return;
          if (event.kind === "resize") {
            term.resize(event.columns!, event.rows!);
          } else if (event.data) {
            await write(decodeBase64ToBytes(event.data));
          }
        }
        if (!alive) return;
        cursor = next.next_after;
        initialized = true;
        setDimensions({ columns: term.cols, rows: term.rows });
        setPage({ ...next, events: next.events ?? [] });
        if (tail) {
          term.scrollToBottom();
        } else if (initial) {
          term.scrollToTop();
        }
      } catch (e) {
        if (alive) setError(errorText(e));
      } finally {
        reading = false;
        if (alive) setBusy(false);
      }
    };
    requestRef.current = () => read(!initialized);
    void read(true);
    return () => {
      alive = false;
      requestRef.current = null;
      termRef.current = null;
      searchRef.current = null;
      searchDisposable.dispose();
      term.dispose();
    };
  }, [session.terminal.id, session.columns, session.rows, tail]);

  useEffect(() => {
    if (termRef.current) {
      termRef.current.options.theme =
        resolvedTheme === "light" ? LIGHT_XTERM_THEME : DARK_XTERM_THEME;
    }
  }, [resolvedTheme]);
  useEffect(() => {
    if (termRef.current) termRef.current.options.fontSize = termFontSize;
  }, [termFontSize]);

  function find(previous = false) {
    if (!query) return;
    const opts: ISearchOptions = {
      decorations:
        themeRef.current === "light"
          ? LIGHT_SEARCH_DECORATIONS
          : DARK_SEARCH_DECORATIONS,
    };
    const found = previous
      ? searchRef.current?.findPrevious(query, opts)
      : searchRef.current?.findNext(query, opts);
    setMatch(
      found
        ? message("已定位匹配", "Match found")
        : message("已载入内容无匹配", "No matches in loaded output"),
    );
  }

  function clearSearch() {
    onQueryChange("");
    setMatch("");
    setSearchResult(null);
    searchRef.current?.clearDecorations();
  }

  function copySelection() {
    const selection = termRef.current?.getSelection();
    if (!selection) {
      setMatch(message("请先选中要复制的内容", "Select text to copy first"));
      return;
    }
    void navigator.clipboard
      .writeText(selection)
      .then(() => pushToast(message("已复制终端历史选区", "Copied replay selection")))
      .catch((e) =>
        setMatch(
          message("复制失败：{error}", "Copy failed: {error}", {
            error: backendMessage(errorText(e)),
          }),
        ),
      );
  }

  const unavailable =
    page?.log.state === "pruned" || page?.log.state === "unretained";

  return (
    <>
      {!unavailable && (
        <div className="terminal-replay-bar">
          <div className="seg" role="group" aria-label={t("回放起点", "Replay start")}>
            <button
              type="button"
              className={!tail ? "active" : ""}
              aria-pressed={!tail}
              onClick={() => onSelectTail(false)}
            >
              {t("从头查看", "From start")}
            </button>
            <button
              type="button"
              className={tail ? "active" : ""}
              aria-pressed={tail}
              onClick={() => onSelectTail(true)}
            >
              {t("查看末尾", "Latest screen")}
            </button>
          </div>
          <div className="terminal-replay-tools" aria-label={t("终端历史工具", "Replay tools")}>
            <div className="sb-filter-box terminal-replay-search">
              <Icon name="search" className="sm" />
              <input
                aria-label={t("搜索已载入终端历史", "Search loaded terminal history")}
                placeholder={t("搜索已载入内容…", "Search loaded output…")}
                value={query}
                onChange={(e) => {
                  onQueryChange(e.target.value);
                  setMatch("");
                  setSearchResult(null);
                  searchRef.current?.clearDecorations();
                }}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) { if (e.key === "Escape") e.preventDefault(); e.stopPropagation(); return; }
                  if (e.key === "Enter") {
                    e.preventDefault();
                    find(e.shiftKey);
                  } else if (e.key === "Escape" && query) {
                    e.preventDefault();
                    clearSearch();
                  }
                }}
              />
              {query && (
                <button
                  type="button"
                  className="sb-filter-clear"
                  aria-label={t("清空搜索", "Clear search")}
                  onClick={clearSearch}
                >
                  <Icon name="close" className="sm" />
                </button>
              )}
            </div>
            {query && (
              <>
                {searchResult && searchResult.count > 0 && (
                  <span className="term-search-count num">
                    {Math.max(0, searchResult.index) + 1}/{searchResult.count}
                  </span>
                )}
                <button type="button" className="tb-icon" onClick={() => find(true)}
                  aria-label={t("上一个匹配", "Previous match")}
                  title={t("上一个匹配 (Shift+Enter)", "Previous match (Shift+Enter)")}>
                  <Icon name="arrowUp" />
                </button>
                <button type="button" className="tb-icon" onClick={() => find(false)}
                  aria-label={t("查找", "Find")} title={t("下一个匹配 (Enter)", "Next match (Enter)")}>
                  <Icon name="arrowDown" />
                </button>
              </>
            )}
            <button type="button" className="tb-icon" onClick={copySelection}
              aria-label={t("复制选区", "Copy selection")} title={t("复制选区", "Copy selection")}>
              <Icon name="copy" />
            </button>
          </div>
        </div>
      )}

      {page && page.log.state !== "complete" && <OutputLogNotice log={page.log} />}

      {error && (
        <div className="global-alert error" role="alert">
          <span className="global-alert-text">{error}</span>
          <button
            type="button"
            className="btn sm"
            disabled={busy}
            onClick={() => void requestRef.current?.()}
          >
            {t("重试读取", "Retry")}
          </button>
        </div>
      )}

      {unavailable && (
        <div className="terminal-replay-empty">
          <span className="muted">
            {t(
              "已保存的终端输出不可回放；本条会话的连接目标、起止时间等元数据仍保留。",
              "Saved terminal output cannot be replayed; session metadata (target, timestamps) is still preserved.",
            )}
          </span>
        </div>
      )}

      <div
        className="terminal-replay-viewport"
        role="region"
        aria-label={t("终端历史只读屏幕", "Read-only replay screen")}
        tabIndex={0}
        hidden={unavailable}
      >
        <div className="terminal-replay-host" ref={hostRef} />
      </div>

      {!unavailable && (
        <div className="terminal-replay-foot">
          <span className="muted num terminal-replay-status" role="status">
            {busy
              ? t("正在读取历史…", "Loading history…")
              : match ||
                (page
                  ? page.has_more ? t("可加载后续记录", "More records available")
                    : tail ? t("已载入末尾画面", "Latest screen loaded")
                    : t("已载入至末尾", "Loaded through the end")
                  : "")}
          </span>
          {page && (page.has_more || page.log.pending || page.log.state === "recording") && (
            <button
              type="button"
              className="btn sm"
              disabled={busy}
              onClick={() => void requestRef.current?.()}
            >
              {page.has_more
                ? t("加载后续记录", "Load next segment")
                : t("刷新已保存记录", "Refresh saved output")}
            </button>
          )}
          {page?.log.state === "complete" && <OutputLogNotice log={page.log} inline />}
          <span className="terminal-replay-size num" title={t(
            "按录制尺寸回放，最多显示最近 5000 行。",
            "Replays at the recorded dimensions, showing up to the latest 5,000 lines.",
          )}>
            {dimensions.columns} × {dimensions.rows}
          </span>
        </div>
      )}
    </>
  );
}
