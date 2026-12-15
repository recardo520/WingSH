import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  adaptSFTPList,
  adaptSFTPTransfer,
  desktopCall,
  errorCode,
  errorText,
  type Host,
  type SFTPEntry,
  type SFTPListResult,
} from "../../api";
import { useCoreActions, useFeedbackStore } from "../../app/state/coreStore";
import { message, backendMessage, useMessageState, useI18n } from "../../shared/i18n";
import {
  isDownloadableFile,
  isNavigableDir,
  joinRemotePath,
  parentRemotePath,
  safeEditEligibility,
  splitBreadcrumbs,
} from "./format";
import {
  selectHostTransfers,
  useSFTPTransferStore,
} from "./sftpStore";

import type { SortKey, SortDir, SubModal } from "./browserTypes";
export function useSFTPBrowser({
  host,
  connectionID,
  connState,
  visible,
  disabled = false,
}: {
  host: Host;
  connectionID: string;
  connState: string;
  visible: boolean;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const { connectHost } = useCoreActions();
  const pushToast = useFeedbackStore((s) => s.pushToast);

  const itemsById = useSFTPTransferStore((s) => s.itemsById);
  const order = useSFTPTransferStore((s) => s.order);
  const hasPendingDrop = useSFTPTransferStore((s) => s.pendingDrops.length > 0);
  const upsertItem = useSFTPTransferStore((s) => s.upsertItem);
  const reconcile = useSFTPTransferStore((s) => s.reconcile);

  const transfers = useMemo(
    () => selectHostTransfers(itemsById, order, host.id),
    [itemsById, order, host.id],
  );

  const [currentPath, setCurrentPath] = useState("");
  const [homePath, setHomePath] = useState("");
  const [entries, setEntries] = useState<SFTPEntry[]>([]);
  const [truncated, setTruncated] = useState(false);
  const [totalSeen, setTotalSeen] = useState(0);
  const [loading, setLoading] = useState(false);
  const [uploadPicker, setUploadPicker] = useState<"files" | "folder" | null>(null);
  const uploadPickerRef = useRef(false);
  const [error, setError] = useMessageState();
  const [selectedPath, setSelectedPath] = useState("");

  const [history, setHistory] = useState<string[]>([]);
  const [historyIdx, setHistoryIdx] = useState(-1);

  const [editingPath, setEditingPath] = useState(false);
  const [pathDraft, setPathDraft] = useState("");
  const [filter, setFilter] = useState("");
  const [showHidden, setShowHidden] = useState(false);
  const [sortKey, setSortKey] = useState<SortKey>("name");
  const [sortDir, setSortDir] = useState<SortDir>("asc");

  const [modal, setModal] = useState<SubModal>(null);
  const [modalBusy, setModalBusy] = useState(false);
  const [modalError, setModalError] = useMessageState();
  const [nameInput, setNameInput] = useState("");
  const [modeInput, setModeInput] = useState("0644");
  const [recursiveDelete, setRecursiveDelete] = useState(false);

  const [activeConflictId, setActiveConflictId] = useState("");
  const dismissedConflictRef = useRef<Set<string>>(new Set());
  const seenCompletedUploadRef = useRef<Set<string>>(new Set());
  const reqIdRef = useRef(0);
  const initializedConnRef = useRef("");
  const lastUserRef = useRef(host.user);
  const resetHomeRef = useRef(false);


  // Invalidate reads from the previous connection/account, including while hidden.
  useEffect(() => {
    ++reqIdRef.current;
    setLoading(false);
    return () => {
      ++reqIdRef.current;
      initializedConnRef.current = "";
    };
  }, [connectionID, host.user]);

  // Reset cached directory state when the host's SSH login user changes.
  useEffect(() => {
    if (lastUserRef.current === host.user) return;
    lastUserRef.current = host.user;
    resetHomeRef.current = true;
    initializedConnRef.current = "";
    setCurrentPath("");
    setHomePath("");
    setEntries([]);
    setSelectedPath("");
    setHistory([]);
    setHistoryIdx(-1);
    setPathDraft("");
    setEditingPath(false);
    setTruncated(false);
    setTotalSeen(0);
    setError("");
  }, [host.user]);

  const loadDirectory = useCallback(
    async (
      targetPath: string,
      opts?: {
        pushHistory?: boolean;
        silent?: boolean;
        fallbackToHome?: boolean;
        resetHistory?: boolean;
      },
    ) => {
      if (!connectionID) return;
      const reqId = ++reqIdRef.current;
      if (!opts?.silent) setLoading(true);
      setError("");
      const applyResult = (res: SFTPListResult, resetHistory = false) => {
        resetHomeRef.current = false;
        const resolved = res.path || "/";
        setCurrentPath(resolved);
        if (res.home) setHomePath(res.home);
        setEntries(res.entries ?? []);
        setTruncated(Boolean(res.truncated));
        setTotalSeen(res.total_seen ?? (res.entries?.length ?? 0));
        setSelectedPath("");
        setPathDraft(resolved);
        if (resetHistory) {
          setHistory([resolved]);
          setHistoryIdx(0);
        } else if (opts?.pushHistory !== false) {
          setHistory((prev) => {
            const cur = historyIdx >= 0 ? prev[historyIdx] : "";
            if (cur === resolved) return prev;
            const trimmed = prev.slice(0, historyIdx + 1);
            const next = [...trimmed, resolved].slice(-50);
            setHistoryIdx(next.length - 1);
            return next;
          });
        }
      };
      try {
        const res = adaptSFTPList(await desktopCall("SFTPList", {
          connection_id: connectionID,
          path: targetPath,
        }));
        if (reqId !== reqIdRef.current) return;
        applyResult(res, opts?.resetHistory);
      } catch (err) {
        if (reqId !== reqIdRef.current) return;
        const code = errorCode(err);
        const rawMsg = errorText(err);
        const isPerm =
          code === "PERMISSION_DENIED" || /permission denied|权限不足/i.test(rawMsg);
        if (
          opts?.fallbackToHome &&
          targetPath &&
          (isPerm || code === "NOT_FOUND")
        ) {
          try {
            const fallback = adaptSFTPList(await desktopCall("SFTPList", {
              connection_id: connectionID,
              path: "",
            }));
            if (reqId !== reqIdRef.current) return;
            applyResult(fallback, true);
            return;
          } catch {
            // Fall through and report the original error if home also fails.
          }
        }
        if (reqId !== reqIdRef.current) return;
        const targetLabel =
          targetPath && targetPath !== "~"
            ? targetPath
            : homePath || message("主目录", "home directory");
        const translatedMsg = backendMessage(rawMsg);
        const detail =
          isPerm && host.user
            ? message("{msg}（当前登录账号：{user}）", "{msg} (signed in as {user})", {
                msg: translatedMsg,
                user: host.user,
              })
            : translatedMsg;
        setError(
          message("无法打开 {target}：{detail}", "Unable to open {target}: {detail}", {
            target: targetLabel,
            detail,
          }),
        );
      } finally {
        if (reqId === reqIdRef.current) setLoading(false);
      }
    },
    [connectionID, historyIdx, homePath, host.user],
  );

  // Reconcile transfers & load initial home directory when visible and connected.
  useEffect(() => {
    if (!visible) return;
    void reconcile(host.id);
    if (connectionID && initializedConnRef.current !== connectionID) {
      initializedConnRef.current = connectionID;
      // State resets above take effect on the next render; choose the path explicitly.
      const resetHome = resetHomeRef.current;
      const targetPath = resetHome ? "" : currentPath;
      void loadDirectory(targetPath, {
        pushHistory: true,
        resetHistory: resetHome,
        fallbackToHome: Boolean(targetPath),
      });
    }
  }, [visible, connectionID, host.id, reconcile, loadDirectory, currentPath]);

  // Auto-open conflict modal for newly detected conflicts on this host while visible.
  useEffect(() => {
    const waiting = transfers.find(
      (t) =>
        t.state === "awaiting_conflict" &&
        !dismissedConflictRef.current.has(`${t.id}:${t.version}`),
    );
    if (visible && waiting && !activeConflictId) {
      setActiveConflictId(waiting.id);
    }
  }, [transfers, visible, activeConflictId]);

  // Auto-refresh current directory when an upload into currentPath finishes.
  useEffect(() => {
    if (!connectionID || !currentPath || resetHomeRef.current) return;
    const visibleVersions = new Set(transfers.map(t => `${t.id}:${t.version}`));
    for (const keys of [seenCompletedUploadRef.current, dismissedConflictRef.current]) {
      for (const key of keys) if (!visibleVersions.has(key)) keys.delete(key);
    }
    let shouldRefresh = false;
    for (const t of transfers) {
      const key = `${t.id}:${t.version}`;
      if (
        t.direction === "upload" &&
        (t.state === "completed" ||
          ((t.state === "failed" || t.state === "canceled") &&
            (t.completed_files ?? 0) > 0)) &&
        !seenCompletedUploadRef.current.has(key)
      ) {
        seenCompletedUploadRef.current.add(key);
        if (parentRemotePath(t.remote_path) === currentPath) {
          shouldRefresh = true;
        }
      }
    }
    if (shouldRefresh) {
      void loadDirectory(currentPath, { pushHistory: false, silent: true });
    }
  }, [transfers, connectionID, currentPath, loadDirectory]);

  const activeConflict = useMemo(
    () =>
      activeConflictId
        ? transfers.find(
            (t) => t.id === activeConflictId && t.state === "awaiting_conflict",
          ) ?? null
        : null,
    [activeConflictId, transfers],
  );

  const visibleEntries = useMemo(() => {
    const q = filter.trim().toLowerCase();
    const list = entries.filter((e) => {
      if (!showHidden && e.name.startsWith(".")) return false;
      if (q && !e.name.toLowerCase().includes(q)) return false;
      return true;
    });
    const dirRank = (e: SFTPEntry) => (isNavigableDir(e) ? 0 : 1);
    const mult = sortDir === "asc" ? 1 : -1;
    list.sort((a, b) => {
      const dr = dirRank(a) - dirRank(b);
      if (dr !== 0) return dr;
      switch (sortKey) {
        case "size":
          return (a.size - b.size) * mult || a.name.localeCompare(b.name);
        case "mod_time":
          return (
            (Date.parse(a.mod_time) - Date.parse(b.mod_time)) * mult ||
            a.name.localeCompare(b.name)
          );
        case "mode":
          return a.mode_text.localeCompare(b.mode_text) * mult || a.name.localeCompare(b.name);
        default:
          return a.name.localeCompare(b.name) * mult;
      }
    });
    return list;
  }, [entries, filter, showHidden, sortKey, sortDir]);

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) {
      setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortKey(key);
      setSortDir("asc");
    }
  };

  const goBack = () => {
    if (historyIdx <= 0) return;
    const nextIdx = historyIdx - 1;
    setHistoryIdx(nextIdx);
    void loadDirectory(history[nextIdx], { pushHistory: false });
  };

  const goForward = () => {
    if (historyIdx < 0 || historyIdx >= history.length - 1) return;
    const nextIdx = historyIdx + 1;
    setHistoryIdx(nextIdx);
    void loadDirectory(history[nextIdx], { pushHistory: false });
  };

  const goUp = () => {
    if (!currentPath || currentPath === "/") return;
    void loadDirectory(parentRemotePath(currentPath), { pushHistory: true });
  };

  const handleUploadPick = async () => {
    if (!connectionID || !currentPath || disabled || uploadPickerRef.current) return;
    uploadPickerRef.current = true;
    setUploadPicker("files");
    try {
      const paths = await desktopCall("SFTPPickUploadFiles");
      if (!paths || paths.length === 0) return;
      for (const localPath of paths) {
        try {
          const item = adaptSFTPTransfer(await desktopCall("SFTPUpload", {
            connection_id: connectionID,
            local_path: localPath,
            remote_dir: currentPath,
            conflict_policy: "ask",
          }));
          if (item) upsertItem(item);
        } catch (err) {
          pushToast(
            message("上传「{path}」失败：{error}", 'Failed to upload "{path}": {error}', {
              path: localPath,
              error: backendMessage(errorText(err)),
            }),
            "error",
          );
        }
      }
    } catch (err) {
      pushToast(
        message("选择上传文件失败：{error}", "Failed to pick files for upload: {error}", {
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    } finally {
      uploadPickerRef.current = false;
      setUploadPicker(null);
    }
  };

  const handleUploadDirPick = async () => {
    if (!connectionID || !currentPath || disabled || uploadPickerRef.current) return;
    uploadPickerRef.current = true;
    setUploadPicker("folder");
    try {
      const localDir = await desktopCall("SFTPPickUploadDir");
      if (!localDir) return;
      const item = adaptSFTPTransfer(await desktopCall("SFTPUploadDir", {
        connection_id: connectionID,
        local_path: localDir,
        remote_dir: currentPath,
        conflict_policy: "ask",
      }));
      if (item) upsertItem(item);
    } catch (err) {
      pushToast(
        message("上传文件夹失败：{error}", "Failed to upload folder: {error}", {
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    } finally {
      uploadPickerRef.current = false;
      setUploadPicker(null);
    }
  };

  const handleDownload = async (entry: SFTPEntry) => {
    if (!connectionID || disabled) return;
    if (entry.type === "dir") {
      try {
        const localDir = await desktopCall("SFTPPickDownloadDir");
        if (!localDir) return;
        const item = adaptSFTPTransfer(await desktopCall("SFTPDownloadDir", {
          connection_id: connectionID,
          remote_path: entry.path,
          local_dir: localDir,
          conflict_policy: "ask",
        }));
        if (item) upsertItem(item);
      } catch (err) {
        pushToast(
          message("下载文件夹「{name}」失败：{error}", 'Failed to download folder "{name}": {error}', {
            name: entry.name,
            error: backendMessage(errorText(err)),
          }),
          "error",
        );
      }
      return;
    }
    if (!isDownloadableFile(entry)) {
      pushToast(
        message(
          "当前仅支持下载普通远端文件或真实目录",
          "Only regular remote files and real directories can be downloaded",
        ),
        "warn",
      );
      return;
    }
    try {
      const localPath = await desktopCall("SFTPPickDownloadPath", entry.name);
      if (!localPath) return;
      const item = adaptSFTPTransfer(await desktopCall("SFTPDownload", {
        connection_id: connectionID,
        remote_path: entry.path,
        local_path: localPath,
        conflict_policy: "ask",
      }));
      if (item) upsertItem(item);
    } catch (err) {
      pushToast(
        message("下载「{name}」失败：{error}", 'Failed to download "{name}": {error}', {
          name: entry.name,
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    }
  };

  const openSafeEdit = (entry: SFTPEntry) => {
    const check = safeEditEligibility(entry);
    if (!check.ok) {
      pushToast(check.reason ?? message("无法使用安全编辑", "Safe edit is unavailable"), "warn");
      return;
    }
    setModal({ kind: "safe_edit", path: entry.path });
  };

  const openEntry = (entry: SFTPEntry) => {
    if (isNavigableDir(entry)) {
      void loadDirectory(entry.path, { pushHistory: true });
      return;
    }
    const check = safeEditEligibility(entry);
    if (check.ok) {
      setModal({ kind: "safe_edit", path: entry.path });
    } else if (isDownloadableFile(entry)) {
      pushToast(
        message("{reason}，正在准备下载到本地…", "{reason}; preparing local download…", {
          reason: check.reason ?? message("文件过大", "File too large"),
        }),
        "warn",
      );
      void handleDownload(entry);
    } else {
      pushToast(
        check.reason ?? message("不支持打开此文件类型", "This file type cannot be opened"),
        "warn",
      );
    }
  };

  const copyPath = async (p: string) => {
    try {
      await navigator.clipboard.writeText(p);
      pushToast(message("已复制路径：{path}", "Copied path: {path}", { path: p }), "ok");
    } catch {
      pushToast(message("复制路径失败", "Failed to copy path"), "error");
    }
  };

  const openMkdirModal = () => {
    setNameInput("");
    setModalError("");
    setModal({ kind: "mkdir" });
  };

  const openRenameModal = (entry: SFTPEntry) => {
    setNameInput(entry.name);
    setModalError("");
    setModal({ kind: "rename", entry });
  };

  const openChmodModal = (entry: SFTPEntry) => {
    setModeInput(entry.mode_text || "0644");
    setModalError("");
    setModal({ kind: "chmod", entry });
  };

  const openDeleteModal = (entry: SFTPEntry) => {
    setModalError("");
    setRecursiveDelete(false);
    setModal({ kind: "delete", entry });
  };

  const submitMkdir = async () => {
    const name = nameInput;
    if (!name || name.includes("/") || name === "." || name === "..") {
      setModalError(message("请输入单级文件夹名称", "Enter a single folder name"));
      return;
    }
    setModalBusy(true);
    setModalError("");
    try {
      await desktopCall("SFTPMkdir", {
        connection_id: connectionID,
        path: joinRemotePath(currentPath, name),
      });
      setModal(null);
      void loadDirectory(currentPath, { pushHistory: false });
    } catch (err) {
      setModalError(backendMessage(errorText(err)));
    } finally {
      setModalBusy(false);
    }
  };

  const submitRename = async (entry: SFTPEntry) => {
    const name = nameInput;
    if (!name || name.includes("/") || name === "." || name === "..") {
      setModalError(message("请输入单级名称", "Enter a single name"));
      return;
    }
    if (name === entry.name) {
      setModal(null);
      return;
    }
    setModalBusy(true);
    setModalError("");
    try {
      await desktopCall("SFTPRename", {
        connection_id: connectionID,
        old_path: entry.path,
        new_path: joinRemotePath(parentRemotePath(entry.path), name),
      });
      setModal(null);
      void loadDirectory(currentPath, { pushHistory: false });
    } catch (err) {
      setModalError(backendMessage(errorText(err)));
    } finally {
      setModalBusy(false);
    }
  };

  const submitChmod = async (entry: SFTPEntry) => {
    const clean = modeInput.trim().replace(/^0o/i, "");
    if (!/^[0-7]{3,4}$/.test(clean)) {
      setModalError(
        message(
          "请输入 3–4 位八进制权限，例如 0644 或 0755",
          "Enter a 3–4 digit octal mode, e.g. 0644 or 0755",
        ),
      );
      return;
    }
    const parsed = parseInt(clean, 8);
    if (parsed > 0o777) {
      setModalError(
        message("权限位须在 0000–0777 范围内", "Permissions must be between 0000 and 0777"),
      );
      return;
    }
    setModalBusy(true);
    setModalError("");
    try {
      await desktopCall("SFTPChmod", {
        connection_id: connectionID,
        path: entry.path,
        mode: parsed,
      });
      setModal(null);
      void loadDirectory(currentPath, { pushHistory: false });
    } catch (err) {
      setModalError(backendMessage(errorText(err)));
    } finally {
      setModalBusy(false);
    }
  };

  const submitDelete = async (entry: SFTPEntry) => {
    setModalBusy(true);
    setModalError("");
    try {
      await desktopCall("SFTPRemove", {
        connection_id: connectionID,
        path: entry.path,
        recursive: entry.type === "dir" && recursiveDelete,
      });
      setModal(null);
      void loadDirectory(currentPath, { pushHistory: false });
    } catch (err) {
      setModalError(backendMessage(errorText(err)));
    } finally {
      setModalBusy(false);
    }
  };

  const breadcrumbs = useMemo(
    () => splitBreadcrumbs(currentPath || "/"),
    [currentPath],
  );

  const selectedEntry = useMemo(
    () => visibleEntries.find((e) => e.path === selectedPath) ?? null,
    [visibleEntries, selectedPath],
  );

  useEffect(() => {
    if (selectedPath && !selectedEntry) setSelectedPath("");
  }, [selectedPath, selectedEntry]);

  const renderMenuItems = (entry: SFTPEntry) => {
    const safeCheck = safeEditEligibility(entry);
    const items: { label: string; onSelect: () => void; disabled?: boolean }[] = [];
    if (isNavigableDir(entry)) {
      items.push({
        label: t("进入目录", "Open folder"),
        onSelect: () => void loadDirectory(entry.path, { pushHistory: true }),
      });
    } else {
      items.push({
        label: safeCheck.ok
          ? t("安全编辑（带备份）", "Safe edit (with backup)")
          : t("安全编辑（不可用）", "Safe edit (unavailable)"),
        disabled: !safeCheck.ok,
        onSelect: () => openSafeEdit(entry),
      });
    }
    if (entry.type === "dir") {
      items.push({
        label: t("下载文件夹到本地…", "Download folder…"),
        onSelect: () => void handleDownload(entry),
      });
    } else if (isDownloadableFile(entry)) {
      items.push({
        label: t("下载到本地…", "Download…"),
        onSelect: () => void handleDownload(entry),
      });
    }
    items.push(
      { label: t("重命名…", "Rename…"), onSelect: () => openRenameModal(entry) },
      {
        label: t("修改权限…", "Permissions…"),
        disabled: entry.type === "symlink",
        onSelect: () => openChmodModal(entry),
      },
      {
        label: t("复制远端路径", "Copy remote path"),
        onSelect: () => void copyPath(entry.path),
      },
      { label: t("删除…", "Delete…"), onSelect: () => openDeleteModal(entry) },
    );
    return items;
  };

  return {
connectHost,
hasPendingDrop,
transfers,
currentPath,
homePath,
entries,
truncated,
totalSeen,
loading,
uploadPicker,
error,
setError,
selectedPath,
setSelectedPath,
history,
historyIdx,
editingPath,
setEditingPath,
pathDraft,
setPathDraft,
filter,
setFilter,
showHidden,
setShowHidden,
sortKey,
sortDir,
modal,
setModal,
modalBusy,
modalError,
setModalError,
nameInput,
setNameInput,
modeInput,
setModeInput,
recursiveDelete,
setRecursiveDelete,
setActiveConflictId,
dismissedConflictRef,
loadDirectory,
activeConflict,
visibleEntries,
toggleSort,
goBack,
goForward,
goUp,
handleUploadPick,
handleUploadDirPick,
handleDownload,
openSafeEdit,
openEntry,
openMkdirModal,
openDeleteModal,
submitMkdir,
submitRename,
submitChmod,
submitDelete,
breadcrumbs,
selectedEntry,
renderMenuItems,
host,
connectionID,
connState,
visible,
disabled
};
}
export type SFTPBrowserModel = ReturnType<typeof useSFTPBrowser>;
export type SFTPBrowserProps = Parameters<typeof useSFTPBrowser>[0];
