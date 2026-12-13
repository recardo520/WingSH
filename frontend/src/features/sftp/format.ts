import type { SFTPEntry, SFTPTransferState } from "../../api";
import { getLocale, tr } from "../../shared/i18n";

export const MAX_SAFE_EDIT_BYTES = 256 * 1024;

import { formatBytes } from "../../shared/lib/format";

export function splitBreadcrumbs(remotePath: string): { label: string; path: string }[] {
  const clean = normalizeRemotePath(remotePath);
  const crumbs: { label: string; path: string }[] = [{ label: "/", path: "/" }];
  if (clean === "/") return crumbs;
  const parts = clean.split("/").filter(Boolean);
  let acc = "";
  for (const part of parts) {
    acc += `/${part}`;
    crumbs.push({ label: part, path: acc });
  }
  return crumbs;
}

export function normalizeRemotePath(raw: string): string {
  if (!raw || raw === "/") return "/";
  const parts = raw.split("/");
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === ".") continue;
    if (part === "..") {
      stack.pop();
    } else {
      stack.push(part);
    }
  }
  return stack.length ? `/${stack.join("/")}` : "/";
}

export function parentRemotePath(remotePath: string): string {
  const clean = normalizeRemotePath(remotePath);
  if (clean === "/") return "/";
  const idx = clean.lastIndexOf("/");
  return idx <= 0 ? "/" : clean.slice(0, idx);
}

export function joinRemotePath(dir: string, name: string): string {
  const cleanDir = normalizeRemotePath(dir);
  const cleanName = name.replace(/^\/+/, "");
  if (!cleanName) return cleanDir;
  return cleanDir === "/" ? `/${cleanName}` : `${cleanDir}/${cleanName}`;
}

export function isNavigableDir(entry: SFTPEntry): boolean {
  return entry.type === "dir" || (entry.type === "symlink" && entry.target_type === "dir");
}

export function isDownloadableFile(entry: SFTPEntry): boolean {
  return entry.type === "file" || (entry.type === "symlink" && entry.target_type === "file");
}

export function safeEditEligibility(entry: SFTPEntry): { ok: boolean; reason?: string } {
  if (entry.type === "dir" || (entry.type === "symlink" && entry.target_type === "dir")) {
    return {
      ok: false,
      reason: tr("目录不支持安全编辑", "Directories cannot be opened with Safe edit"),
    };
  }
  if (entry.type === "symlink") {
    return {
      ok: false,
      reason: tr(
        "安全编辑不支持符号链接（防越权写入）",
        "Safe edit does not support symlinks (prevents out-of-scope writes)",
      ),
    };
  }
  if (entry.type !== "file") {
    return {
      ok: false,
      reason: tr("仅普通文本文件支持安全编辑", "Only regular text files support Safe edit"),
    };
  }
  if (entry.size > MAX_SAFE_EDIT_BYTES) {
    return {
      ok: false,
      reason: tr(
        "文件大小 {size} 超过安全编辑上限 256 KiB，请下载到本地编辑后上传",
        "File size ({size}) exceeds the 256 KiB Safe edit limit; download, edit locally, and upload instead",
        { size: formatBytes(entry.size) },
      ),
    };
  }
  return { ok: true };
}

export function isTerminalTransferState(state: SFTPTransferState): boolean {
  return (
    state === "completed" ||
    state === "skipped" ||
    state === "failed" ||
    state === "canceled"
  );
}

const transferStateLabelsZh: Record<SFTPTransferState, string> = {
  queued: "排队中",
  awaiting_conflict: "等待冲突确认",
  running: "传输中",
  canceling: "取消中",
  completed: "已完成",
  skipped: "已跳过",
  failed: "失败",
  canceled: "已取消",
};

const transferStateLabelsEn: Record<SFTPTransferState, string> = {
  queued: "Queued",
  awaiting_conflict: "Conflict",
  running: "Transferring",
  canceling: "Cancelling",
  completed: "Completed",
  skipped: "Skipped",
  failed: "Failed",
  canceled: "Cancelled",
};

export const transferStateLabels: Record<SFTPTransferState, string> = new Proxy(
  transferStateLabelsZh,
  {
    get(_target, prop) {
      if (typeof prop !== "string") return undefined;
      const key = prop as SFTPTransferState;
      return getLocale() === "en"
        ? transferStateLabelsEn[key]
        : transferStateLabelsZh[key];
    },
    ownKeys() {
      return Object.keys(transferStateLabelsZh);
    },
    getOwnPropertyDescriptor(_target, prop) {
      if (typeof prop !== "string" || !(prop in transferStateLabelsZh)) {
        return undefined;
      }
      const key = prop as SFTPTransferState;
      return {
        configurable: true,
        enumerable: true,
        value:
          getLocale() === "en"
            ? transferStateLabelsEn[key]
            : transferStateLabelsZh[key],
      };
    },
  },
);
