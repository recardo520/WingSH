import { useEffect, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import "@xterm/xterm/css/xterm.css";
import { desktopCall, errorText } from "../../api";
import type { protocol_KubeStream as Stream } from "../../api/desktopContract";
import { usePreferencesStore } from "../../app/state/coreStore";
import { useI18n } from "../../shared/i18n";
import { useTerminalTheme } from "../terminal/useTerminalTheme";
import { clamp, MAX_QUEUED_WRITE_BYTES, utf8Encoder } from "../terminal/terminalUtils";

export function PodTerminal({ initial, close }: { initial: Stream; close: () => void }) {
  const { t } = useI18n();
  const [view, setView] = useState(initial);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [paused, setPaused] = useState(false);
  const fontSize = usePreferencesStore((s) => s.termFontSize);
  const host = useRef<HTMLDivElement>(null);
  const term = useRef<Terminal | null>(null);
  const search = useRef<SearchAddon | null>(null);
  const theme = useTerminalTheme(term, search, query);
  const action = useRef<(name: "close" | "takeover") => void>(() => {});
  const pausedRef = useRef(false);
  const closeRef = useRef(close);
  closeRef.current = close;
  const running = view.state === "running";
  const owned = view.owner === "desktop";
  const q = initial.query;
  const oversized = t("粘贴内容过大，未发送。", "Paste too large. Nothing sent.");
  useEffect(() => {
    const el = host.current;
    if (!el) return;
    const terminal = new Terminal({
      cols: initial.columns || 100,
      rows: initial.rows || 30,
      fontSize,
      fontFamily: '"SFMono-Regular",Consolas,"Liberation Mono",monospace',
      cursorBlink: true,
      scrollback: 300,
      disableStdin: true,
      allowProposedApi: true,
      theme: theme.current.theme,
      minimumContrastRatio: theme.current.minimumContrastRatio,
    });
    term.current = terminal;
    const fit = new FitAddon();
    const find = new SearchAddon();
    search.current = find;
    terminal.loadAddon(fit);
    terminal.loadAddon(find);
    terminal.loadAddon(new Unicode11Addon());
    terminal.unicode.activeVersion = "11";
    terminal.open(el);
    let disposed = false;
    let stopped = false;
    let synchronized = false;
    let mutating = false;
    let after = 0;
    let current = initial;
    let timer: number;
    let batching: number;
    let sizeTimer: number;
    let writing = false;
    let queue = "";
    let size: { columns: number; rows: number } | undefined;
    let next: "close" | "takeover" | undefined;
    const base = { id: initial.id, workspace_id: initial.query.workspace_id };
    const writable = () =>
      synchronized &&
      !disposed &&
      !stopped &&
      !pausedRef.current &&
      !next &&
      current.state === "running" &&
      current.owner === "desktop";
    function fail(e: unknown) {
      if (disposed) return;
      stopped = true;
      queue = "";
      size = undefined;
      terminal.options.disableStdin = true;
      terminal.reset();
      setBusy(false);
      setError(errorText(e));
      setView((old) => ({ ...old, state: "unavailable" }));
    }
    function update(v: Stream) {
      if (disposed || (synchronized && v.sequence < current.sequence)) return;
      const focus = (!synchronized || current.owner !== v.owner) && v.owner === "desktop";
      synchronized = true;
      current = v;
      terminal.options.disableStdin = !writable();
      setView(v);
      if (focus) {
        fitSize();
        terminal.focus();
      }
    }
    // Input, resize and takeover share one queue. A lost acknowledgement is
    // never retried or allowed to send subsequent queued keystrokes.
    async function drain() {
      if (mutating || disposed || stopped) return;
      mutating = true;
      try {
        while (!disposed && !stopped) {
          if (next) {
            const name = next;
            next = undefined;
            const result = await desktopCall("KubeStreamAction", { ...base, action: name });
            if (disposed) return;
            if (name === "close") {
              stopped = true;
              closeRef.current();
              return;
            }
            update(result);
            setBusy(false);
          } else if (writable() && size) {
            const dims = size;
            size = undefined;
            if (current.columns === dims.columns && current.rows === dims.rows) continue;
            const result = await desktopCall("KubeStreamAction", {
              ...base,
              ...dims,
              action: "resize",
              sequence: current.sequence,
            });
            update(result);
          } else if (writable() && queue) {
            let end = Math.min(queue.length, 4096);
            while (utf8Encoder.encode(queue.slice(0, end)).length > 4096) end = Math.floor(end / 2);
            if (/[\uD800-\uDBFF]/.test(queue[end - 1])) end--;
            if (!end) throw Error("Invalid terminal input");
            const input = queue.slice(0, end);
            queue = queue.slice(end);
            const result = await desktopCall("KubeStreamAction", {
              ...base,
              action: "input",
              sequence: current.sequence,
              input,
            });
            update(result);
          } else break;
        }
      } catch (e) {
        fail(e);
      } finally {
        mutating = false;
      }
    }
    action.current = (name) => {
      if (stopped) {
        closeRef.current();
        return;
      }
      setBusy(true);
      next = name;
      queue = "";
      terminal.options.disableStdin = true;
      void drain();
    };
    const input = terminal.onData((data) => {
      if (!writable()) return;
      if (utf8Encoder.encode(queue + data).length > MAX_QUEUED_WRITE_BYTES) {
        setError(oversized);
        return;
      }
      queue += data;
      clearTimeout(batching);
      batching = window.setTimeout(() => void drain(), 12);
    });
    function fitSize() {
      if (!writable() || !el?.clientWidth || !el.clientHeight) return;
      const d = fit.proposeDimensions();
      if (!d) return;
      size = { columns: clamp(d.cols, 2, 400), rows: clamp(d.rows, 2, 200) };
      void drain();
    }
    const resize = new ResizeObserver(() => {
      clearTimeout(sizeTimer);
      sizeTimer = window.setTimeout(fitSize, 80);
    });
    resize.observe(el);
    async function poll() {
      if (disposed || stopped) return;
      try {
        terminal.options.disableStdin = !writable();
        if (!pausedRef.current && !writing) {
          const result = await desktopCall("KubeStreamAction", { ...base, action: "read", after });
          if (disposed || stopped) return;
          if (!pausedRef.current && (!synchronized || result.sequence >= current.sequence)) {
            update(result);
            if (result.frame && !disposed) {
              if (
                result.columns &&
                result.rows &&
                (terminal.cols !== result.columns || terminal.rows !== result.rows)
              ) {
                terminal.resize(result.columns, result.rows);
              }
              const offset = terminal.buffer.active.baseY - terminal.buffer.active.viewportY;
              writing = true;
              terminal.write(result.frame, () => {
                writing = false;
                if (!disposed && offset > 0)
                  terminal.scrollToLine(Math.max(0, terminal.buffer.active.baseY - offset));
              });
              after = result.next_after;
            }
            if (result.state !== "running") return;
          }
        } else if (pausedRef.current) queue = "";
        timer = window.setTimeout(poll, pausedRef.current ? 250 : 90);
      } catch (e) {
        fail(e);
      }
    }
    void poll();
    return () => {
      disposed = true;
      queue = "";
      clearTimeout(timer);
      clearTimeout(sizeTimer);
      clearTimeout(batching);
      input.dispose();
      resize.disconnect();
      terminal.dispose();
      term.current = null;
      search.current = null;
    };
  }, [initial.id, fontSize, oversized, theme]);
  return (
    <section className="kube-session pod-session">
      <div className="kube-row">
        <strong>
          {q.namespace}/{q.pod}/{q.container}
        </strong>
        <span className={owned && running ? "kube-owner" : "kube-owner kube-warning"}>
          {!running
            ? view.state
            : owned
              ? t("人工控制", "Desktop control")
              : view.owner === "ai"
                ? t("AI 控制中", "AI control")
                : t("仅观察", "Observe only")}
        </span>
        {running && !owned && (
          <button className="btn primary" disabled={busy} onClick={() => action.current("takeover")}>
            {t("人工接管并停止 AI 读写", "Take over and stop AI access")}
          </button>
        )}
        {running && (
          <button
            className="btn sm"
            disabled={busy}
            onClick={() => {
              pausedRef.current = !paused;
              setPaused(!paused);
              if (term.current) term.current.options.disableStdin = !paused || !owned;
              if (paused) term.current?.focus();
            }}
          >
            {paused ? t("继续显示", "Resume display") : t("暂停显示", "Pause display")}
          </button>
        )}
        <button className="btn danger sm" disabled={busy} onClick={() => action.current("close")}>
          {view.state === "unavailable" ? t("关闭视图", "Dismiss") : t("结束会话", "End session")}
        </button>
      </div>
      <div ref={host} className="pod-xterm" aria-label={t("Pod 终端", "Pod terminal")} />
      <div className="kube-row">
        <input
          type="search"
          className="native-input"
          aria-label={t("查找终端内容", "Search terminal")}
          value={query}
          placeholder={t("查找终端内容", "Search terminal")}
          onChange={(e) => {
            setQuery(e.target.value);
            if (e.target.value) search.current?.findNext(e.target.value, { incremental: true });
            else search.current?.clearDecorations();
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && query) search.current?.findNext(query);
          }}
        />
        <span className="footnote">
          {view.columns} × {view.rows} ·{" "}
          {t(
            "最长 10 分钟 / 4 MiB，关闭标签不会终止会话。",
            "10 min / 4 MiB max. Closing the tab leaves the session open.",
          )}
        </span>
      </div>
      {view.gap && (
        <p className="msg-error">
          {t("终端已中断，输出可能不完整。", "Terminal interrupted; output may be incomplete.")}
        </p>
      )}
      {error && (
        <p className="msg-error" role="alert">
          {error}
        </p>
      )}
    </section>
  );
}
