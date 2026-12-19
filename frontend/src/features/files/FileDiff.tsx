import { useMemo } from "react";
import { diffLines } from "diff";
import { useCoreDataStore } from "../../app/state/coreStore";
import { type Detail } from "../../api";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";

const CONTEXT_LINES = 3;
const MYERS_LINE_LIMIT = 8000;

interface DiffRow {
  kind: "context" | "add" | "remove" | "hunk";
  oldLine?: number;
  newLine?: number;
  text: string;
}

interface DiffSummary {
  rows: DiffRow[];
  added: number;
  removed: number;
  fallbackLinear: boolean;
}

function splitLines(text: string): string[] {
  if (!text) return [];
  const raw = text.split("\n");
  if (raw.length > 0 && raw[raw.length - 1] === "") raw.pop();
  return raw;
}

function buildLinearFallback(beforeText: string, afterText: string): DiffSummary {
  const before = splitLines(beforeText);
  const after = splitLines(afterText);
  let prefix = 0;
  while (
    prefix < before.length &&
    prefix < after.length &&
    before[prefix] === after[prefix]
  ) {
    prefix++;
  }
  let suffix = 0;
  while (
    suffix < before.length - prefix &&
    suffix < after.length - prefix &&
    before[before.length - 1 - suffix] === after[after.length - 1 - suffix]
  ) {
    suffix++;
  }
  const rows: DiffRow[] = [];
  const ctxStart = Math.max(0, prefix - CONTEXT_LINES);
  for (let i = ctxStart; i < prefix; i++) {
    rows.push({ kind: "context", oldLine: i + 1, newLine: i + 1, text: before[i] });
  }
  const removedEnd = before.length - suffix;
  const addedEnd = after.length - suffix;
  for (let i = prefix; i < removedEnd; i++) {
    rows.push({ kind: "remove", oldLine: i + 1, text: before[i] });
  }
  for (let i = prefix; i < addedEnd; i++) {
    rows.push({ kind: "add", newLine: i + 1, text: after[i] });
  }
  const tailCount = Math.min(suffix, CONTEXT_LINES);
  for (let i = 0; i < tailCount; i++) {
    rows.push({
      kind: "context",
      oldLine: removedEnd + i + 1,
      newLine: addedEnd + i + 1,
      text: before[removedEnd + i],
    });
  }
  return {
    rows,
    added: Math.max(0, addedEnd - prefix),
    removed: Math.max(0, removedEnd - prefix),
    fallbackLinear: true,
  };
}

function buildMyersDiff(beforeText: string, afterText: string): DiffSummary {
  if (beforeText === afterText) {
    return { rows: [], added: 0, removed: 0, fallbackLinear: false };
  }
  const beforeCount = beforeText ? beforeText.split("\n").length : 0;
  const afterCount = afterText ? afterText.split("\n").length : 0;
  if (beforeCount + afterCount > MYERS_LINE_LIMIT) {
    return buildLinearFallback(beforeText, afterText);
  }

  const rawRows: DiffRow[] = [];
  let oldLine = 1;
  let newLine = 1;
  let added = 0;
  let removed = 0;

  for (const part of diffLines(beforeText, afterText)) {
    const lines = splitLines(part.value);
    if (part.added) {
      for (const text of lines) {
        rawRows.push({ kind: "add", newLine: newLine++, text });
        added++;
      }
    } else if (part.removed) {
      for (const text of lines) {
        rawRows.push({ kind: "remove", oldLine: oldLine++, text });
        removed++;
      }
    } else {
      for (const text of lines) {
        rawRows.push({
          kind: "context",
          oldLine: oldLine++,
          newLine: newLine++,
          text,
        });
      }
    }
  }

  // Compute unified hunks with CONTEXT_LINES around each changed block.
  const keep = new Uint8Array(rawRows.length);
  for (let i = 0; i < rawRows.length; i++) {
    if (rawRows[i].kind !== "context") {
      const from = Math.max(0, i - CONTEXT_LINES);
      const to = Math.min(rawRows.length - 1, i + CONTEXT_LINES);
      for (let j = from; j <= to; j++) keep[j] = 1;
    }
  }

  const rows: DiffRow[] = [];
  let i = 0;
  while (i < rawRows.length) {
    if (!keep[i]) {
      i++;
      continue;
    }
    const start = i;
    while (i < rawRows.length && keep[i]) i++;
    const slice = rawRows.slice(start, i);
    const oldStart =
      slice.find((r) => r.oldLine !== undefined)?.oldLine ?? 0;
    const newStart =
      slice.find((r) => r.newLine !== undefined)?.newLine ?? 0;
    const oldSpan = slice.filter((r) => r.kind !== "add").length;
    const newSpan = slice.filter((r) => r.kind !== "remove").length;
    rows.push({
      kind: "hunk",
      text: `@@ -${oldStart},${oldSpan} +${newStart},${newSpan} @@`,
    });
    rows.push(...slice);
  }

  return { rows, added, removed, fallbackLinear: false };
}

export function UnifiedDiffView({
  before,
  after,
  compact = false,
}: {
  before: string;
  after: string;
  compact?: boolean;
}) {
  const { t } = useI18n();
  const diff = useMemo(() => buildMyersDiff(before, after), [before, after]);

  if (diff.rows.length === 0) {
    return (
      <div className="file-diff mono">
        <p className="footnote" style={{ padding: "var(--space-8) var(--space-10)", margin: 0 }}>
          {t("内容一致", "No differences")}
        </p>
      </div>
    );
  }

  return (
    <div className={`file-diff mono ${compact ? "compact" : ""}`}>
      <div className="file-diff-summary">
        <span className="file-diff-stat add">+{diff.added}</span>
        <span className="file-diff-stat remove">-{diff.removed}</span>
        {diff.fallbackLinear && (
          <span className="footnote">
            {t("（超大文件自动切换线性对比）", "(Switched to linear diff for large file)")}
          </span>
        )}
      </div>
      <div className="file-diff-body" role="region" aria-label={t("变更行对比", "Changed lines diff")}>
        {diff.rows.map((row, idx) =>
          row.kind === "hunk" ? (
            <div key={idx} className="file-diff-hunk">
              {row.text}
            </div>
          ) : (
            <div
              key={idx}
              className={`file-diff-row ${
                row.kind === "add"
                  ? "file-diff-add"
                  : row.kind === "remove"
                    ? "file-diff-remove"
                    : ""
              }`}
            >
              <span className="file-diff-ln num" aria-hidden="true">
                {row.oldLine ?? ""}
              </span>
              <span className="file-diff-ln num" aria-hidden="true">
                {row.newLine ?? ""}
              </span>
              <span className="file-diff-sigil" aria-hidden="true">
                {row.kind === "add" ? "+" : row.kind === "remove" ? "-" : " "}
              </span>
              <span className="file-diff-code">{row.text || " "}</span>
            </div>
          ),
        )}
      </div>
    </div>
  );
}

export function FileDiff({ detail }: { detail: Detail }) {
  const { t } = useI18n();
  const workspace = useCoreDataStore(s => s.snapshot?.workspaces.find(w => w.id === detail.secret_review?.workspace)?.name);
  const file = detail.job.file_apply;
  if (!file) return null;
  if (file.project_secret) {
    const review = detail.secret_review;
    return <section className="insp-sec">
      <strong>{t("项目保险库 · 写入", "Project Vault · Write")}</strong>
      {review ? <>
        <p>{workspace ?? review.workspace} / {review.environment} · {review.overwrite ? t("更新已有文件", "Update existing file") : t("新建文件", "Create file")} · {review.mode.toString(8).padStart(4, "0")}</p>
        <code style={{ overflowWrap: "anywhere" }}>{review.path}</code>
        {review.overwrite && review.whole_file && <strong>{t("将替换整个文件", "Replaces the entire file")}</strong>}
        {review.fields?.map(field => <p key={field}><code>{field}</code></p>)}
        <p className="footnote">{t("仅显示键名，不展示文件内容。", "Keys only. File contents are hidden.")}</p>
      </> : <p role="alert">{t("无法加载机密变更，请勿批准。", "Secret review unavailable. Do not approve.")}</p>}
    </section>;
  }
  const beforeHashLabel = t("原 SHA-256：{hash}", "Before SHA-256: {hash}", {
    hash: file.before_sha256 || t("文件不存在", "File does not exist"),
  });
  const afterHashLabel = t("新 SHA-256：{hash}", "After SHA-256: {hash}", {
    hash: file.after_sha256 || t("删除文件", "File deleted"),
  });
  return (
    <section className="insp-sec" aria-label={t("文件 Diff 审阅", "File diff review")}>
      <p>
        <strong>
          {file.upload_id
            ? t("文件上传", "File upload")
            : file.delete
            ? t("回滚新建文件（删除）", "Rollback new file (delete)")
            : file.binary
              ? t("二进制文件变更", "Binary file change")
              : t("文本文件变更", "Text file change")}
        </strong>
      </p>
      <code className="mono" style={{ overflowWrap: "anywhere" }}>
        {file.path}
      </code>
      <p className="footnote">
        {t(
          "权限 {mode} · {size} 字节 · 以当前登录用户权限仅更新目标文件",
          "Mode {mode} · {size} bytes · Updates only the target file as the logged-in user",
          {
            mode: file.mode.toString(8).padStart(4, "0"),
            size: file.size,
          },
        )}
      </p>
      {file.binary && (
        <p className="mono footnote" style={{ overflowWrap: "anywhere" }}>
          {beforeHashLabel}
          <br />
          {afterHashLabel}
        </p>
      )}
      {detail.file_backup_missing ? (
        <p className="msg-warn">
          {t(
            "本地加密备份已清理，无法查看改动对比（操作记录与校验哈希仍保留）。",
            "Local encrypted backup was purged; diff preview is unavailable (audit log and checksums remain).",
          )}
        </p>
      ) : file.binary ? (
        <p className="footnote">
          {t(
            "二进制文件不提供文本预览，以文件大小和 SHA-256 校验内容。",
            "Binary files have no text preview; file size and SHA-256 verify the content.",
          )}
        </p>
      ) : (
        <UnifiedDiffView
          before={detail.file_before ?? ""}
          after={detail.file_after ?? ""}
        />
      )}
      {!file.binary && (
        <details className="disclosure" style={{ margin: "var(--space-6) 0 0" }}>
          <summary>
            <span>{t("文件校验哈希（SHA-256）", "File checksums (SHA-256)")}</span>
            <Icon name="chevron" className="sm" />
          </summary>
          <div className="disclosure-body">
            <p className="mono footnote" style={{ overflowWrap: "anywhere", margin: 0 }}>
              {beforeHashLabel}
              <br />
              {afterHashLabel}
            </p>
          </div>
        </details>
      )}
      <p className="footnote">
        {file.upload_id
          ? t("校验 SHA-256 和目标文件状态后原子提交。", "Commits atomically after verifying SHA-256 and target file state.")
          : t("写入前会校验原文件是否被修改，并自动留存本地加密备份（需远端已安装 Python 3）。", "Verifies the original file has not changed before writing and keeps an encrypted local backup (requires Python 3 on the remote host).")}
      </p>
    </section>
  );
}
