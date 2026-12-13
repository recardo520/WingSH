import { useEffect, useRef, useState } from "react";
import { useI18n } from "../../../shared/i18n";
import { Icon } from "../../../shared/ui/Icon";

const collapsedCount = 8;
const encoder = new TextEncoder();

export function PrivacyCustomTerms({
  visible,
  terms,
  onChange,
  onPendingChange,
}: {
  visible: boolean;
  terms: string[];
  onChange: (terms: string[]) => void;
  onPendingChange: (pending: boolean) => void;
}) {
  const { t } = useI18n();
  const input = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const [editing, setEditing] = useState<number | null>(null);
  const [batch, setBatch] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [query, setQuery] = useState("");
  const [help, setHelp] = useState(false);
  const [error, setError] = useState("");
  const [duplicates, setDuplicates] = useState(0);

  useEffect(() => {
    if (!visible) {
      setRevealed(false);
      setQuery("");
    }
  }, [visible]);

  useEffect(() => {
    if (editing !== null) {
      input.current?.focus();
      input.current?.select();
    }
  }, [editing]);

  const changeText = (value: string) => {
    setText(value);
    setError("");
    setDuplicates(0);
    onPendingChange(value !== (editing === null ? "" : terms[editing]));
  };

  const reset = () => {
    setEditing(null);
    setBatch(false);
    setText("");
    setError("");
    setDuplicates(0);
    onPendingChange(false);
  };

  const submit = (value: string) => {
    // Exact matching includes spaces and case. Only line separators delimit entries.
    const rows = value.split(/\r\n?|\n/);
    const lines = rows.filter(Boolean);
    if (!lines.length) {
      setError(t("请输入敏感词", "Enter a term"));
      return;
    }
    if (editing !== null && terms.some((term, i) => i !== editing && term === value)) {
      setError(t("该敏感词已存在", "This term already exists"));
      return;
    }
    const next =
      editing === null
        ? [...new Set([...terms, ...lines])]
        : terms.map((term, i) => (i === editing ? value : term));
    // Match internal/privacyconfig.Normalize before modifying the draft.
    const invalidLine = rows.findIndex(
      (line) => line.includes("\0") || encoder.encode(line).length > 256,
    );
    if (invalidLine !== -1) {
      setError(
        t(
          "第 {n} 行无效：每条最多 256 字节，不能包含 NUL。",
          "Invalid line {n}: maximum 256 bytes per term, no NUL allowed.",
          { n: invalidLine + 1 },
        ),
      );
      return;
    }
    if (next.length > 1000 || encoder.encode(next.join("")).length > 64 * 1024) {
      setError(t("敏感词表最多 1000 条、64 KiB。", "The list is limited to 1,000 terms and 64 KiB."));
      return;
    }
    if (editing !== null || next.length !== terms.length) onChange(next);
    reset();
    if (editing === null) {
      setDuplicates(terms.length + lines.length - next.length);
      setQuery("");
    }
    input.current?.focus();
  };

  const matches = terms
    .map((term, index) => ({ term, index }))
    .filter(({ term }) => term.includes(query));
  const shown = expanded || query ? matches : matches.slice(0, collapsedCount);
  const label = t("自定义敏感词", "Custom terms");
  const editingLabel =
    editing === null ? label : t("编辑敏感词 {n}", "Edit term {n}", { n: editing + 1 });

  return (
    <div className="privacy-terms" role="group" aria-label={label}>
      <div className="privacy-terms-head">
        <span className="field-label">{label}</span>
        <span className="footnote" aria-live="polite">
          {t("已添加 {n} 个", "{n} added", { n: terms.length })}
        </span>
        <button
          type="button"
          className="link-btn subtle"
          aria-expanded={help}
          aria-label={t("敏感词匹配说明", "How matching works")}
          onClick={() => setHelp(!help)}
        >
          <Icon name="info" />
        </button>
        <span className="privacy-terms-actions">
          {editing === null && !batch && (
            <button
              type="button"
              className="link-btn"
              onClick={() => {
                setBatch(true);
                setDuplicates(0);
              }}
            >
              {t("批量添加", "Add in bulk")}
            </button>
          )}
          <button
            type="button"
            className="link-btn subtle"
            onClick={() => {
              setRevealed(!revealed);
              setQuery("");
            }}
          >
            <Icon name="eye" />
            {revealed ? t("隐藏原文", "Hide terms") : t("显示原文", "Show terms")}
          </button>
        </span>
      </div>
      {help && (
        <p className="footnote">
          {t(
            "精确匹配，区分大小写并保留空格。应用重启后，旧代号失效。",
            "Matches are case-sensitive and include spaces. Aliases expire on restart.",
          )}
        </p>
      )}
      <div
        className="privacy-terms-entry"
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing || event.keyCode === 229) return;
          if (event.key === "Escape") {
            event.stopPropagation();
            reset();
          }
        }}
      >
        {batch ? (
          <textarea
            className={`native-input${revealed ? "" : " is-masked"}`}
            rows={4}
            autoFocus
            autoComplete="off"
            spellCheck={false}
            value={text}
            aria-label={t("批量输入敏感词", "Enter multiple terms")}
            placeholder={t(
              "每行一个敏感词，可直接粘贴多行",
              "One term per line. Paste multiple lines here.",
            )}
            onChange={(e) => changeText(e.target.value)}
          />
        ) : (
          <input
            className="native-input"
            ref={input}
            type={revealed ? "text" : "password"}
            aria-label={editingLabel}
            autoComplete="off"
            spellCheck={false}
            value={text}
            placeholder={t(
              "输入后按 Enter 添加，或粘贴多行",
              "Press Enter to add or paste multiple lines",
            )}
            onChange={(e) => changeText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Enter" || e.nativeEvent.isComposing || e.keyCode === 229) return;
              e.preventDefault();
              submit(text);
            }}
            onPaste={(e) => {
              const pasted = e.clipboardData.getData("text/plain");
              if (!/[\r\n]/.test(pasted)) return;
              e.preventDefault();
              if (editing !== null) {
                setError(t("编辑时只能输入一条敏感词", "Edit one term at a time"));
                return;
              }
              const { selectionStart, selectionEnd } = e.currentTarget;
              const value =
                text.slice(0, selectionStart ?? 0) + pasted + text.slice(selectionEnd ?? text.length);
              setBatch(true);
              changeText(value);
              if (!text) submit(value);
            }}
          />
        )}
        <button type="button" className="btn" disabled={!text} onClick={() => submit(text)}>
          {editing !== null ? t("确认修改", "Update") : t("添加", "Add")}
        </button>
        {(batch || editing !== null || text) && (
          <button type="button" className="btn plain sm" onClick={reset}>
            {t("取消", "Cancel")}
          </button>
        )}
      </div>
      {error && (
        <p role="alert" className="msg-error">
          {error}
        </p>
      )}
      {duplicates > 0 && (
        <p className="footnote" role="status">
          {t("已跳过 {n} 个重复项", "Skipped {n} duplicates", { n: duplicates })}
        </p>
      )}
      {revealed && (terms.length > collapsedCount || query) && (
        <input
          className="native-input"
          type="search"
          autoComplete="off"
          spellCheck={false}
          aria-label={t("搜索敏感词", "Search terms")}
          placeholder={t("搜索敏感词", "Search terms")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      )}
      {terms.length > 0 && (
        <div className="privacy-terms-list">
          {shown.map(({ term, index }) => (
            <span className={`privacy-term${editing === index ? " is-editing" : ""}`} key={index}>
              <button
                type="button"
                disabled={batch || editing !== null || !!text}
                title={revealed ? term : undefined}
                aria-label={t("编辑敏感词 {n}", "Edit term {n}", { n: index + 1 })}
                onClick={() => {
                  setEditing(index);
                  setText(term);
                  setError("");
                  setDuplicates(0);
                }}
              >
                {revealed ? term : `${index + 1} · ••••`}
              </button>
              <button
                type="button"
                disabled={editing !== null}
                aria-label={t("删除敏感词 {n}", "Remove term {n}", { n: index + 1 })}
                onClick={() => {
                  onChange(terms.filter((_, i) => i !== index));
                  setDuplicates(0);
                }}
              >
                <Icon name="close" className="sm" />
              </button>
            </span>
          ))}
          {!matches.length && (
            <span className="footnote">{t("没有匹配的敏感词", "No matching terms")}</span>
          )}
        </div>
      )}
      {!query && terms.length > collapsedCount && (
        <button
          type="button"
          className="link-btn"
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? t("收起", "Show less") : t("展开全部 {n} 个", "Show all {n}", { n: terms.length })}
        </button>
      )}
      <p className="footnote">
        {t(
          "仅在本机加密保存。防护生效时，发送给 AI 前自动脱敏，执行时自动还原。",
          "Stored encrypted locally. When protection applies, matches are masked before sending to AI and restored on execution.",
        )}
      </p>
    </div>
  );
}
