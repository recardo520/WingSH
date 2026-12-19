import { SearchInput } from "../../shared/patterns";
import { Button, IconButton } from "../../shared/ui/Controls";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import type { TerminalSearchState } from "./useTerminalXterm";

export function TerminalSearchBar({ search }: { search: TerminalSearchState }) {
  const { t } = useI18n();
  if (!search.open) return null;

  return (
    <div className="term-overlay" role="search" aria-label={t("终端输出搜索", "Search terminal output")}>
      <SearchInput compact
        ref={search.inputRef}
        type="text"
        aria-label={t("搜索终端输出", "Search terminal output")}
        placeholder={t("搜索输出…", "Search output…")}
        title={t("Enter 下一个，Shift+Enter 上一个，Esc 关闭", "Enter for next, Shift+Enter for previous, Esc to close")}
        value={search.query}
        onChange={(e) => {
          const q = e.target.value;
          search.setQuery(q);
          search.runSearch(q, "next", search.caseSensitive, true);
        }}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) {
            if (e.key === "Escape") e.preventDefault();
            e.stopPropagation();
            return;
          }
          if (e.key === "Escape") {
            e.preventDefault();
            search.closeSearch();
          } else if (e.key === "Enter") {
            e.preventDefault();
            search.runSearch(
              search.query,
              e.shiftKey ? "prev" : "next",
              search.caseSensitive,
              false,
            );
          }
        }}
      />
      {search.query && search.result && (
        <span className="term-search-count num">
          {search.result.count > 0
            ? `${Math.max(0, search.result.index) + 1}/${search.result.count}`
            : t("无匹配", "No matches")}
        </span>
      )}
      <Button
        size="sm" variant={search.caseSensitive ? "primary" : "plain"}
        aria-pressed={search.caseSensitive}
        title={t("区分大小写", "Match case")}
        onClick={() => {
          const next = !search.caseSensitive;
          search.setCaseSensitive(next);
          search.runSearch(search.query, "next", next, false);
        }}
      >
        Aa
      </Button>
      <IconButton
        aria-label={t("上一个匹配", "Previous match")}
        disabled={!search.query}
        onClick={() =>
          search.runSearch(search.query, "prev", search.caseSensitive, false)
        }
      >
        <Icon name="chevron" className="sm icon-left" />
      </IconButton>
      <IconButton
        aria-label={t("下一个匹配", "Next match")}
        disabled={!search.query}
        onClick={() =>
          search.runSearch(search.query, "next", search.caseSensitive, false)
        }
      >
        <Icon name="chevron" className="sm" />
      </IconButton>
      <IconButton
        aria-label={t("关闭搜索", "Close search")}
        onClick={search.closeSearch}
      >
        <Icon name="close" className="sm" />
      </IconButton>
    </div>
  );
}
