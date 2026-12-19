import { LinkButton } from "../../shared/ui/Controls";
import { memo, useMemo, type ReactNode } from "react";
import { type Detail } from "../../api";
import { translateRiskMessage, useI18n } from "../../shared/i18n";
import { PRIVACY_ALIAS_PATTERN } from "../../shared/lib/privacyAlias";

const SHELL_TOKEN_RE =
  new RegExp(String.raw`(#.*$|"(?:\\.|[^"\\])*"|'[^']*'|${PRIVACY_ALIAS_PATTERN}|\$\{[^}]+\}|\$[A-Za-z_][A-Za-z0-9_]*|\b(?:if|then|elif|else|fi|for|in|do|done|while|until|case|esac|function|return|exit|set|export|local|readonly|sudo|rm|chmod|chown|mv|cp|kill|systemctl|docker|kubectl|curl|wget)\b|\|\||&&|[|><;])`, "g");

function highlightShellLine(line: string): ReactNode {
  if (!line) return "\n";
  if (line.trimStart().startsWith("#")) {
    return <span className="code-tok-comment">{line}</span>;
  }

  const out: ReactNode[] = [];
  let last = 0;
  let match: RegExpExecArray | null;
  SHELL_TOKEN_RE.lastIndex = 0;
  let idx = 0;

  while ((match = SHELL_TOKEN_RE.exec(line)) !== null) {
    if (match.index > last) {
      out.push(line.slice(last, match.index));
    }
    const tok = match[0];
    let cls = "";
    if (tok.startsWith("#")) cls = "code-tok-comment";
    else if (tok.startsWith('"') || tok.startsWith("'")) cls = "code-tok-string";
    else if (tok.startsWith("sx-")) cls = "code-tok-alias";
    else if (tok.startsWith("$")) cls = "code-tok-var";
    else if (/^[|><;&]+$/.test(tok)) cls = "code-tok-op";
    else cls = "code-tok-kw";

    out.push(
      <span key={idx++} className={cls}>
        {tok}
      </span>,
    );
    last = match.index + tok.length;
  }
  if (last < line.length) {
    out.push(line.slice(last));
  }
  return out;
}

export const ScriptCode = memo(function ScriptCode({
  script,
  boxed = false,
  risks = [],
}: {
  script: string;
  boxed?: boolean;
  risks?: Detail["risks"];
}) {
  const { t, locale } = useI18n();
  const lines = useMemo(() => {
    if (!script) return null;
    const raw = script.split("\n");
    if (raw.length > 1 && raw[raw.length - 1] === "") raw.pop();
    return raw;
  }, [script]);

  const riskByLine = useMemo(() => {
    const map = new Map<number, { high: boolean; messages: string[] }>();
    for (const r of risks ?? []) {
      const entry = map.get(r.line) ?? { high: false, messages: [] };
      if (r.level === "high") entry.high = true;
      entry.messages.push(`${r.column}: ${translateRiskMessage(r.message, locale)}`);
      map.set(r.line, entry);
    }
    return map;
  }, [risks, locale]);

  return (
    <pre
      className={`code-view ${boxed ? "boxed" : ""}`}
      tabIndex={0}
      aria-label={t("完整脚本", "Full script")}
    >
      {lines ? (
        lines.map((line, i) => {
          const risk = riskByLine.get(i + 1);
          const isComment = line.trimStart().startsWith("#");
          return (
            <span
              className={`code-line ${isComment ? "code-comment" : ""} ${
                risk ? (risk.high ? "code-risk-high" : "code-risk-warn") : ""
              }`.trim()}
              title={risk ? risk.messages.join("\n") : undefined}
              key={i}
            >
              <span className="line-number num" aria-hidden="true">
                {i + 1}
              </span>
              <span className="code-text">{highlightShellLine(line)}</span>
            </span>
          );
        })
      ) : (
        <span className="code-line">
          <span className="code-text muted">
            {t("[正文已过保留期或尚不可用]", "[Script body expired or unavailable]")}
          </span>
        </span>
      )}
    </pre>
  );
});

export function RiskList({ risks = [] }: { risks?: Detail["risks"] }) {
  const { t, locale } = useI18n();
  if (!risks?.length) return null;
  return (
    <div className="insp-sec" aria-label={t("脚本风险提示", "Script risk findings")}>
      {risks.map((r, i) => (
        <p key={i} className={r.level === "high" ? "msg-error" : "footnote"}>
          {t(
            "第 {line} 行，第 {column} 列 · {message}",
            "Line {line}, Col {column} · {message}",
            {
              line: r.line,
              column: r.column,
              message: translateRiskMessage(r.message, locale),
            },
          )}
        </p>
      ))}
    </div>
  );
}

export function EnvironmentList({
  env,
  overrides,
  shown,
  toggle,
}: {
  env: string[] | null;
  overrides?: string[] | null;
  shown: Set<string>;
  toggle: (name: string) => void;
}) {
  const { t } = useI18n();
  const sorted = useMemo(() => {
    if (!env?.length) return [];
    return [...env].sort((a, b) => {
      const aO = Number(Boolean(overrides?.includes(a.split("=")[0])));
      const bO = Number(Boolean(overrides?.includes(b.split("=")[0])));
      return bO - aO;
    });
  }, [env, overrides]);

  if (!sorted.length) {
    return (
      <p className="footnote">
        {t("没有可用的环境变量值记录。", "No environment variable values recorded.")}
      </p>
    );
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: "var(--space-8)" }}>
      {sorted.map((entry) => {
        const sep = entry.indexOf("=");
        const name = sep === -1 ? entry : entry.slice(0, sep);
        const value = sep === -1 ? "" : entry.slice(sep + 1);
        const isOverride = Boolean(overrides?.includes(name));
        const visible = shown.has(name);
        return (
          <div className="insp-row" key={name} style={{ fontSize: "var(--text-small)" }}>
            <span
              style={{
                display: "inline-flex",
                alignItems: "center",
                gap: "var(--space-6)",
                minWidth: 0,
              }}
            >
              <code
                className="mono"
                style={{ color: "var(--ink)", overflowWrap: "anywhere" }}
              >
                {name}
              </code>
              {isOverride && (
                <span style={{ fontSize: "var(--text-small)", color: "var(--warn)" }}>
                  {t("覆盖", "Override")}
                </span>
              )}
            </span>
            <span
              style={{
                display: "inline-flex",
                alignItems: "center",
                gap: "var(--space-8)",
                flex: "none",
              }}
            >
              <code
                className="mono"
                style={{
                  color: "var(--ink-3)",
                  maxWidth: "160px",
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                }}
              >
                {visible ? value : "••••••"}
              </code>
              <LinkButton
                style={{ fontSize: "var(--text-small)" }}
                aria-pressed={visible}
                onClick={() => toggle(name)}
              >
                {visible ? t("遮盖", "Hide") : t("显示", "Show")}
              </LinkButton>
            </span>
          </div>
        );
      })}
    </div>
  );
}
