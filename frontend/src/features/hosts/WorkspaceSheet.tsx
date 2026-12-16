import { useState } from "react";
import { desktopCall, errorText, type Host, type Workspace } from "../../api";
import { translateBackendText, useI18n, useMessageState, message } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/ui/Modal";

export function WorkspaceSheet({
  workspaces,
  hosts,
  initialMode = "edit",
  initialWorkspaceId = "",
  close,
  refresh,
  onSelectWorkspace,
}: {
  workspaces: Workspace[];
  hosts: Host[];
  initialMode?: "new" | "edit";
  initialWorkspaceId?: string;
  close: () => void;
  refresh: () => Promise<unknown>;
  onSelectWorkspace?: (workspaceId: string) => void;
}) {
  const { t, locale } = useI18n();
  const initialWs =
    initialMode === "new"
      ? undefined
      : (workspaces.find((w) => w.id === initialWorkspaceId) ?? workspaces[0]);

  const [id, setID] = useState(initialWs?.id ?? "");
  const [name, setName] = useState(initialWs?.name ?? "");
  const [path, setPath] = useState(initialWs?.local_path ?? "");
  const [hostIDs, setHostIDs] = useState<string[]>(initialWs?.host_ids ?? []);
  const [busy, setBusy] = useState(false);
  const [picking, setPicking] = useState(false);
  const [error, setError] = useMessageState();
  const [notice, setNotice] = useMessageState();
  const [deleting, setDeleting] = useState(false);
  const [discardAction, setDiscardAction] = useState<
    null | { type: "close" } | { type: "switch"; workspace?: Workspace }
  >(null);

  const baseline = workspaces.find((w) => w.id === id);
  const isDirty = baseline
    ? baseline.name !== name ||
      (baseline.local_path ?? "") !== path ||
      baseline.host_ids.length !== hostIDs.length ||
      baseline.host_ids.some((hid) => !hostIDs.includes(hid))
    : Boolean(name.trim() || path.trim() || hostIDs.length > 0);

  const requestClose = () => {
    if (busy || picking) return;
    if (discardAction || deleting) {
      setDiscardAction(null);
      setDeleting(false);
      return;
    }
    if (isDirty) {
      setDiscardAction({ type: "close" });
      return;
    }
    close();
  };

  const edit = (w?: Workspace) => {
    setID(w?.id ?? "");
    setName(w?.name ?? "");
    setPath(w?.local_path ?? "");
    setHostIDs(w?.host_ids ?? []);
    setError("");
    setNotice("");
    setDeleting(false);
    setDiscardAction(null);
  };

  const requestEdit = (w?: Workspace) => {
    const nextID = w?.id ?? "";
    if (nextID === id) return;
    if (isDirty) {
      setDiscardAction({ type: "switch", workspace: w });
      setDeleting(false);
      return;
    }
    edit(w);
  };

  const pick = async () => {
    setPicking(true);
    setError("");
    try {
      const chosen = await desktopCall("PickDirectory", path);
      if (chosen) {
        setNotice("");
        setPath(chosen);
        setDiscardAction(null);
      }
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPicking(false);
    }
  };

  const modalTitle =
    !id && workspaces.length === 0
      ? t("新建项目", "New Workspace")
      : id
        ? t("项目 · {name}", "Workspace · {name}", { name: baseline?.name ?? name })
        : t("新建项目", "New Workspace");

  return (
    <Modal title={modalTitle} close={requestClose} busy={busy || picking} size="md">
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          if (busy || picking || deleting || discardAction || !name.trim()) return;
          setBusy(true);
          setError("");
          setNotice("");
          setDiscardAction(null);
          const wasNew = !id;
          try {
            const saved = await desktopCall("SaveWorkspace", {
              id,
              name,
              local_path: path,
              host_ids: hostIDs,
            });
            setID(saved.id);
            setName(saved.name);
            setPath(saved.local_path ?? "");
            setHostIDs(saved.host_ids ?? []);
            setDeleting(false);
            setNotice(
              wasNew
                ? message("项目已创建", "Workspace created")
                : message("项目已更新", "Workspace updated"),
            );
            await refresh();
            if (wasNew && onSelectWorkspace) {
              onSelectWorkspace(saved.id);
            }
          } catch (err) {
            setError(errorText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="dialog-body workspace-body" inert={deleting || !!discardAction} onChange={() => setNotice("")}>
          {workspaces.length > 0 && (
            <div className="workspace-picker">
              <Icon name="folder" />
              <select className="native-input" value={id} disabled={busy || picking}
                aria-label={t("选择要编辑的项目", "Select workspace to edit")}
                onChange={event => requestEdit(workspaces.find(w => w.id === event.target.value))}>
                {!id && <option value="">{t("新建项目", "New Workspace")}</option>}
                {workspaces.map(w => <option key={w.id} value={w.id}>
                  {t("{name}（{count} 台主机）", "{name} ({count} hosts)", { name: w.name, count: w.host_ids.length })}
                </option>)}
              </select>
              {id && <button type="button" className="btn" disabled={busy || picking} onClick={() => requestEdit()}>
                <Icon name="plus" className="sm" />{t("新建项目", "New Workspace")}
              </button>}
            </div>
          )}

          <div className="field">
            <label htmlFor="workspace-name">{t("项目名称", "Workspace name")}</label>
            <input
              id="workspace-name"
              required
              autoFocus={!id}
              maxLength={100}
              value={name}
              disabled={busy || picking}
              onChange={(e) => {
                setName(e.target.value);
                setDiscardAction(null);
              }}
              placeholder={t("例如：官网后端 / 数据平台", "e.g. Web Backend / Data Platform")}
            />
          </div>

          <div className="field">
            <label htmlFor="workspace-local-path">
              {t(
                "本地项目目录（AI 自动匹配此项目）",
                "Local project directory (AI matches this workspace automatically)",
              )}
            </label>
            <div className="input-with-btn">
              <input
                id="workspace-local-path"
                value={path}
                disabled={busy || picking}
                onChange={(e) => {
                  setPath(e.target.value);
                  setDiscardAction(null);
                }}
                placeholder={t("不绑定目录时留空", "Leave blank if not bound to a folder")}
              />
              <button
                type="button"
                className="btn"
                disabled={busy || picking}
                onClick={() => void pick()}
              >
                {picking ? t("选择中…", "Choosing…") : t("选择目录…", "Choose folder…")}
              </button>
            </div>
          </div>

          <div className="workspace-links">
            <strong>
              {t("关联主机（已选 {count}）", "Linked hosts ({count} selected)", {
                count: hostIDs.length,
              })}
            </strong>
            <div className="workspace-hosts">
              {hosts.length === 0 && (
                <p className="footnote">
                  {t("暂无主机，可先创建项目后再添加主机。", "No hosts yet. You can create the workspace first and add hosts later.")}
                </p>
              )}
              {hosts.map((h) => (
                <label
                  className="checkbox-row"
                  key={h.id}
                >
                  <input
                    type="checkbox"
                    disabled={busy || picking}
                    checked={hostIDs.includes(h.id)}
                    onChange={(e) => {
                      setDiscardAction(null);
                      setHostIDs((ids) =>
                        e.target.checked
                          ? [...ids, h.id]
                          : ids.filter((item) => item !== h.id),
                      );
                    }}
                  />
                  <span>
                    {h.name}
                    <span className="mono muted">
                      {h.user}@{h.address}
                    </span>
                  </span>
                </label>
              ))}
            </div>
          </div>

          <p className="footnote">
            {t(
              "绑定本地目录后，AI 自动进入匹配项目，按主机策略操作关联主机。主机可关联多个项目。",
              "Link a local folder so AI automatically enters the matching workspace and operates its hosts under their execution policies. Hosts can belong to multiple workspaces.",
            )}
          </p>

          {id && (
            <button type="button" className="link-btn subtle workspace-revoke" disabled={busy || picking || isDirty} onClick={async () => {
              setBusy(true);
              setError("");
              setNotice("");
              try {
                await desktopCall("RevokeWorkspaceAccess", id);
                await refresh();
                setNotice(message("已撤销此项目现有的 AI 会话授权；这些会话后续访问需要重新授权。", "Existing AI sessions revoked for this workspace. Those sessions require authorization to access it again."));
              } catch (err) { setError(errorText(err)); } finally { setBusy(false); }
            }}>
              {t("撤销此项目的 AI 会话授权", "Revoke AI session access")}
            </button>
          )}

          {notice && !deleting && !discardAction && (
            <p className="msg-success" role="status">
              {notice}
            </p>
          )}
          {error && (
            <p className="msg-error" role="alert">
              {translateBackendText(error, locale)}
            </p>
          )}
        </div>

        {discardAction && (
          <div className="dialog-pinned-notice" role="alert">
            <span>
              {discardAction.type === "close"
                ? t("当前项目有未保存修改，确定放弃并关闭？", "You have unsaved workspace changes. Discard and close?")
                : t("当前项目有未保存修改，确定放弃并切换？", "You have unsaved workspace changes. Discard and switch?")}
            </span>
            <div className="inline-actions">
              <button
                type="button"
                className="btn sm"
                onClick={() => setDiscardAction(null)}
              >
                {t("继续编辑", "Keep editing")}
              </button>
              <button
                type="button"
                className="btn sm danger"
                onClick={() => {
                  if (discardAction.type === "close") close();
                  else edit(discardAction.workspace);
                }}
              >
                {discardAction.type === "close"
                  ? t("放弃修改", "Discard changes")
                  : t("放弃并切换", "Discard & switch")}
              </button>
            </div>
          </div>
        )}

        {deleting && (
          <div className="dialog-pinned-notice" role="alert">
            <span>
              {t(
                "仅删除项目及关联关系；保留所有主机、连接、任务和终端。再次点击确认删除。",
                "Only deletes the workspace and its host links; all hosts, connections, tasks, and terminals are preserved. Click again to confirm.",
              )}
            </span>
          </div>
        )}

        {!discardAction && <div className="dialog-foot workspace-foot">
          {id && (
            <div className="dialog-foot-left">
              <button
                type="button"
                className="btn danger"
                disabled={busy || picking}
                onClick={async () => {
                  if (!deleting) {
                    setError("");
                    setDiscardAction(null);
                    setDeleting(true);
                    return;
                  }
                  setBusy(true);
                  setError("");
                  try {
                    await desktopCall("DeleteWorkspace", id);
                    edit();
                    await refresh();
                    setNotice(
                      message(
                        "项目已删除，主机和会话均保留",
                        "Workspace deleted; hosts and sessions were preserved",
                      ),
                    );
                  } catch (err) {
                    setDeleting(false);
                    setError(errorText(err));
                  } finally {
                    setBusy(false);
                  }
                }}
              >
                {deleting ? t("确认删除", "Confirm Delete") : t("删除项目", "Delete Workspace")}
              </button>
              {deleting && (
                <button
                  type="button"
                  className="btn"
                  disabled={busy}
                  onClick={() => setDeleting(false)}
                >
                  {t("取消删除", "Cancel")}
                </button>
              )}
            </div>
          )}
          {!deleting && <button
            type="button"
            className="btn"
            disabled={busy || picking}
            onClick={requestClose}
          >
            {t("关闭", "Close")}
          </button>}
          {!deleting && <button
            type="submit"
            className="btn primary"
            disabled={busy || picking || !name.trim()}
          >
            {busy
              ? t("保存中…", "Saving…")
              : id
                ? t("保存修改", "Save Changes")
                : t("创建项目", "Create Workspace")}
          </button>}
        </div>}
      </form>
    </Modal>
  );
}
