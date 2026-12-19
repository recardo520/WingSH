import { SearchInput, Toolbar } from "../../shared/patterns";
import { Button, IconButton, LinkButton } from "../../shared/ui/Controls";
import { useEffect, useRef, useState } from "react";
import {
  desktopCall,
  errorText,
  type OutputSearchMatch,
  type OutputSearchPage,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { useI18n, useMessageState, message } from "../../shared/i18n";
import { useFeedbackStore } from "../../app/state/coreStore";

export function OutputSearchBar({
  jobID,
  open,
  onClose,
  onJumpToSeq,
}: {
  jobID: string;
  open: boolean;
  onClose: () => void;
  onJumpToSeq?: (seq: number) => void;
}) {
  const { t } = useI18n();
  const copyText = useFeedbackStore((s) => s.copyText);
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [submittedQuery, setSubmittedQuery] = useState("");
  const [matches, setMatches] = useState<OutputSearchMatch[]>([]);
  const [page, setPage] = useState<OutputSearchPage | null>(null);
  const [pending, setPending] = useState<"search" | "more" | null>(null);
  const busy = pending !== null;
  const [error, setError] = useMessageState();
  const reqSeqRef = useRef(0);

  useEffect(() => {
    reqSeqRef.current++;
    setMatches([]);
    setPage(null);
    setSubmittedQuery("");
    setError("");
    setPending(null);
  }, [jobID]);

  useEffect(() => {
    if (open) {
      requestAnimationFrame(() => {
        inputRef.current?.focus();
        inputRef.current?.select();
      });
    }
  }, [open]);

  if (!open) return null;

  const runSearch = async (q: string, after: number, append: boolean) => {
    const trimmed = q.trim();
    if (!trimmed) {
      setMatches([]);
      setPage(null);
      setSubmittedQuery("");
      setError("");
      return;
    }
    const seq = ++reqSeqRef.current;
    setPending(append ? "more" : "search");
    setError("");
    try {
      const res = await desktopCall(
        "JobOutputSearch",
        jobID,
        trimmed,
        after,
        50,
      );
      if (seq !== reqSeqRef.current) return;
      setSubmittedQuery(trimmed);
      setPage({ ...res, matches: res.matches ?? [] });
      setMatches((prev) => (append ? [...prev, ...(res.matches ?? [])] : (res.matches ?? [])));
    } catch (err) {
      if (seq === reqSeqRef.current) setError(errorText(err));
    } finally {
      if (seq === reqSeqRef.current) setPending(null);
    }
  };

  const coverageNote = (() => {
    if (!page) return t("搜索已保留的历史输出", "Search retained output history");
    if (page.log?.state === "partial") {
      return t(
        "范围：已保留历史输出（部分内容缺失）",
        "Scope: retained output history (partially missing)",
      );
    }
    if (page.log?.state === "pruned" || page.log?.state === "unretained") {
      return t(
        "历史输出已清理或未留存，无法搜索",
        "Output history was pruned or not retained; search unavailable",
      );
    }
    return page.has_more
      ? t(
          "范围：已保留历史输出（已加载前段，可继续加载）",
          "Scope: retained output history (initial range loaded; load more to continue)",
        )
      : t(
          "范围：已保留历史输出（已覆盖全部）",
          "Scope: retained output history (full coverage)",
        );
  })();

  return (
    <div
      className="inset-group"
      role="search"
      aria-label={t("历史输出全文搜索", "Full-text output search")}
      style={{ margin: "var(--space-8) var(--space-14)", flex: "none" }}
    >
      <div className="inset-block" style={{ padding: "var(--space-8) var(--space-10)" }}>
        <Toolbar layout="inline" style={{ flexWrap: "nowrap" }}>
          <SearchInput compact className="output-history-search"
            ref={inputRef}
            aria-label={t("搜索历史输出", "Search output history")}
            placeholder={t(
              "搜索历史输出…（Enter 搜索，Esc 关闭）",
              "Search output history... (Enter to search, Esc to close)",
            )}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) {
                if (e.key === "Escape") e.preventDefault();
                e.stopPropagation();
                return;
              }
              if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                onClose();
              } else if (e.key === "Enter") {
                e.preventDefault();
                void runSearch(query, 0, false);
              }
            }}
          />
          <Button
            variant="primary" size="sm"
            loading={pending === "search"} disabled={busy || !query.trim()}
            onClick={() => void runSearch(query, 0, false)}
          >
            {pending === "search" ? t("搜索中…", "Searching...") : t("搜索", "Search")}
          </Button>
          <IconButton
            aria-label={t("关闭输出搜索", "Close output search")}
            onClick={onClose}
          >
            <Icon name="close" className="sm" />
          </IconButton>
        </Toolbar>

        <div
          className="footnote"
          style={{
            marginTop: "var(--space-6)",
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            gap: "var(--space-8)",
            flexWrap: "wrap",
          }}
        >
          <span>{coverageNote}</span>
          {submittedQuery && page && (
            <span className="num">
              {t("已找到 {count} 处匹配", "{count} match(es) found", {
                count: matches.length,
              })}
              {page.has_more
                ? t("（后段仍有未检索内容）", " (more output not yet searched)")
                : ""}
            </span>
          )}
        </div>

        {error && (
          <p className="msg-error" role="alert" style={{ margin: "var(--space-6) 0 0" }}>
            {error}
          </p>
        )}

        {submittedQuery && !busy && !error && matches.length === 0 && (
          <p className="footnote" style={{ margin: "var(--space-6) 0 0" }}>
            {t(
              "在当前已检索区间内未找到「{query}」。",
              "No matches for \"{query}\" in the searched range.",
              { query: submittedQuery },
            )}
            {page?.has_more
              ? t("可点击下方继续向后检索。", " Click below to search further.")
              : ""}
          </p>
        )}

        {matches.length > 0 && (
          <div
            style={{
              marginTop: "var(--space-8)",
              maxHeight: "180px",
              overflowY: "auto",
              display: "flex",
              flexDirection: "column",
              gap: "var(--space-4)",
            }}
            role="list"
            aria-label={t("输出搜索结果", "Output search results")}
          >
            {matches.map((m, idx) => (
              <div
                key={`${m.seq}-${idx}`}
                role="listitem"
                style={{
                  padding: "var(--space-6) var(--space-8)",
                  borderRadius: "var(--r-sm)",
                  border: "1px solid var(--line)",
                  background: "var(--bg-canvas)",
                  fontSize: "var(--text-small)",
                }}
              >
                <div
                  style={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: "var(--space-8)",
                    marginBottom: "var(--space-3)",
                  }}
                >
                  <span className="muted num">
                    {t("匹配 #{index} · {stream}", "Match #{index} · {stream}", {
                      index: idx + 1,
                      stream:
                        m.stream === "stderr"
                          ? t("错误输出", "stderr")
                          : m.stream === "stdout"
                            ? t("标准输出", "stdout")
                            : t("输出", "output"),
                    })}
                  </span>
                  <Toolbar layout="inline">
                    {onJumpToSeq && (
                      <LinkButton
                        style={{ fontSize: "var(--text-small)" }}
                        onClick={() => onJumpToSeq(Math.max(0, m.seq - 1))}
                      >
                        {t("从此位置查看", "View from here")}
                      </LinkButton>
                    )}
                    <LinkButton
                      tone="subtle"
                      style={{ fontSize: "var(--text-small)" }}
                      onClick={() =>
                        void copyText(
                          m.text,
                          message("已复制该匹配片段", "Match snippet copied"),
                        )
                      }
                    >
                      {t("复制片段", "Copy snippet")}
                    </LinkButton>
                  </Toolbar>
                </div>
                <pre
                  className="mono"
                  style={{
                    margin: 0,
                    whiteSpace: "pre-wrap",
                    wordBreak: "break-word",
                    fontSize: "var(--text-small)",
                    color: "var(--ink)",
                  }}
                >
                  {m.text}
                </pre>
              </div>
            ))}
          </div>
        )}

        {page?.has_more && submittedQuery && (
          <Toolbar layout="inline" style={{ marginTop: "var(--space-6)" }}>
            <Button
              size="sm"
              loading={pending === "more"} disabled={busy}
              onClick={() => void runSearch(submittedQuery, page.next_after, true)}
            >
              {pending === "more" ? t("检索中…", "Searching...") : t("继续向后检索", "Search more")}
            </Button>
          </Toolbar>
        )}
      </div>
    </div>
  );
}
