import { FormField, SearchInput } from "../../shared/patterns";
import { Button, ButtonBase, Checkbox, IconButton, Input, LinkButton } from "../../shared/ui/Controls";
import { useRef, useState, type FormEvent } from "react";
import { desktopCall, errorText, type Host, type Workspace } from "../../api";
import type { CoreActionsContextValue } from "../../app/state/coreStore";
import { useFeedbackStore } from "../../app/state/stores/feedbackStore";
import { message, translateBackendText, useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { EditorConfirmation, Modal, useEditorConfirmation } from "../../shared/patterns/Modal";

type Confirmation = "delete" | "revoke" | "discard";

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
  refresh: CoreActionsContextValue["refresh"];
  onSelectWorkspace?: (workspaceId: string) => void;
}) {
  const { t } = useI18n();
  // Only the generic "Manage workspaces" command needs a target picker.
  const [id, setID] = useState(() => {
    if (initialMode === "new") return "";
    if (initialWorkspaceId) return initialWorkspaceId;
    return workspaces.length > 1 ? null : workspaces[0]?.id ?? "";
  });
  if (id === null && workspaces.length) {
    return (
      <Modal title={t("管理项目", "Manage workspaces")} close={close}>
        <div className="dialog-body workspace-choices">
          {workspaces.map((ws) => (
            <ButtonBase key={ws.id} onClick={() => setID(ws.id)}>
              <Icon name="folder" />
              <span>{ws.name}</span>
              <span className="muted">{t("{count} 台主机", "{count} hosts", { count: ws.host_ids.length })}</span>
            </ButtonBase>
          ))}
        </div>
      </Modal>
    );
  }

  const workspace = workspaces.find((ws) => ws.id === id);
  if (id && !workspace) {
    return (
      <Modal title={t("编辑项目", "Edit workspace")} close={close} size="sm">
        <div className="dialog-body" role="alert">{t("此项目已不存在。", "This workspace no longer exists.")}</div>
      </Modal>
    );
  }
  return (
    <WorkspaceEditor key={id} workspace={workspace} hosts={hosts} close={close}
      refresh={refresh} onSelectWorkspace={onSelectWorkspace} />
  );
}

function WorkspaceEditor({ workspace, hosts, close, refresh, onSelectWorkspace }: {
  workspace?: Workspace;
  hosts: Host[];
  close: () => void;
  refresh: CoreActionsContextValue["refresh"];
  onSelectWorkspace?: (workspaceId: string) => void;
}) {
  const { t, locale } = useI18n();
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const [name, setName] = useState(workspace?.name ?? "");
  const [path, setPath] = useState(workspace?.local_path ?? "");
  const [hostIDs, setHostIDs] = useState(workspace?.host_ids ?? []);
  const [pending, setPending] = useState<"save" | "pick" | "delete" | "revoke" | null>(null);
  const { confirm, ask, cancel } = useEditorConfirmation<Confirmation>();
  const [error, setError] = useState("");
  const [revoked, setRevoked] = useState(false);
  const [search, setSearch] = useState<string | null>(null);
  const searchButton = useRef<HTMLButtonElement>(null);
  const searchField = useRef<HTMLInputElement>(null);
  const selected = new Set(hostIDs);
  const query = search?.trim().toLowerCase();
  const matches = query
    ? hosts.filter((h) => (h.name + " " + h.user + "@" + h.address).toLowerCase().includes(query))
    : hosts;
  const busy = pending !== null;
  const dirty = name !== (workspace?.name ?? "") || path !== (workspace?.local_path ?? "") ||
    hostIDs.length !== (workspace?.host_ids.length ?? 0) || !!workspace?.host_ids.some((id) => !selected.has(id));
  const canSave = !busy && !confirm && dirty && !!name.trim();

  function hideSearch() {
    setSearch(null);
    searchButton.current?.focus();
  }

  function requestClose() {
    if (busy || confirm) return;
    if (dirty) ask("discard");
    else close();
  }

  async function pickDirectory() {
    if (busy) return;
    setPending("pick");
    setError("");
    try {
      const chosen = await desktopCall("PickDirectory", path);
      if (chosen) setPath(chosen);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPending(null);
    }
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!canSave) return;
    setPending("save");
    setError("");
    try {
      const saved = await desktopCall("SaveWorkspace", {
        id: workspace?.id ?? "", name, local_path: path, host_ids: hostIDs,
      });
      // Keep navigation blocked until the saved workspace is visible in the snapshot.
      const snapshot = await refresh();
      if (snapshot?.workspaces?.some((item) => item.id === saved.id)) {
        if (!workspace) onSelectWorkspace?.(saved.id);
        pushToast(workspace ? message("项目已更新", "Workspace updated") : message("项目已创建", "Workspace created"));
      } else {
        pushToast(message("项目已保存，但列表尚未更新，请刷新后查看。", "Workspace saved. Refresh the list to see your changes."), "warn");
      }
      close();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPending(null);
    }
  }

  async function confirmAction() {
    if (!confirm || busy) return;
    if (confirm === "discard") return close();
    if (!workspace || (confirm === "revoke" && dirty)) return;
    setPending(confirm);
    setError("");
    try {
      if (confirm === "delete") {
        await desktopCall("DeleteWorkspace", workspace.id);
        close();
        pushToast(message("项目已删除，SSH 主机已保留", "Workspace deleted. SSH hosts were kept."));
      } else {
        await desktopCall("RevokeWorkspaceAccess", workspace.id);
        setRevoked(true);
      }
      await refresh();
    } catch (err) {
      setError(errorText(err));
    } finally {
      cancel();
      setPending(null);
    }
  }

  const prompts = {
    delete: {
      title: t("删除项目？", "Delete workspace?"),
      detail: t("将删除项目「{name}」及其主机关联和 Kubernetes 绑定。SSH 主机和远端集群会保留。此操作无法撤销。",
        "Deleting “{name}” removes its host links and Kubernetes bindings. SSH hosts and remote clusters are kept. This cannot be undone.",
        { name: workspace?.name ?? "" }),
      action: t("确认删除", "Confirm Delete"),
    },
    revoke: {
      title: t("撤销 AI 会话授权？", "Revoke AI session access?"),
      detail: t("现有 AI 会话将失去对「{name}」的访问权限。再次访问时需要重新申请。", "Existing AI sessions will lose access to “{name}” and must request access again.", { name: workspace?.name ?? "" }),
      action: t("确认撤销", "Confirm revocation"),
    },
    discard: {
      title: t("放弃未保存的修改？", "Discard unsaved changes?"),
      detail: t("关闭后，未保存的项目名称、目录和主机关联都会丢失。", "Closing will discard unsaved changes to the name, directory and host links."),
      action: t("放弃修改", "Discard changes"),
    },
  };

  return (
    <Modal title={workspace ? t("编辑项目", "Edit workspace") : t("新建项目", "New Workspace")}
        close={() => {
          if (confirm) cancel();
          else if (searchField.current && document.activeElement === searchField.current) hideSearch();
          else requestClose();
        }}
        busy={busy} className="workspace-sheet">
        <form onSubmit={save} inert={!!confirm}>
          <div className="dialog-body workspace-body">
            <FormField htmlFor="workspace-name" label={t("项目名称", "Workspace name")}>
              <Input id="workspace-name" required maxLength={100} value={name} disabled={busy}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("例如：官网后端 / 数据平台", "e.g. Web Backend / Data Platform")} />
            </FormField>
            <FormField htmlFor="workspace-local-path" label={<>{t("本地项目目录", "Local project directory")} <span className="muted">{t("可选", "Optional")}</span></>}>
              <div className="input-with-btn">
                <div className="workspace-path">
                  <Icon name="folder" />
                  <Input id="workspace-local-path" value={path} disabled={busy}
                    aria-describedby="workspace-path-help" onChange={(e) => setPath(e.target.value)}
                    placeholder={t("未绑定目录", "No directory linked")} />
                </div>
                <Button disabled={busy} loading={pending === "pick"} onClick={pickDirectory}>
                  {pending === "pick" ? t("选择中…", "Choosing…") : t("选择目录…", "Choose folder…")}
                </Button>
              </div>
              <p className="footnote" id="workspace-path-help">
                {t("绑定后，AI 会根据当前工作目录自动匹配项目。", "AI uses the working directory to match this workspace automatically.")}
              </p>
            </FormField>
            <div className="workspace-links">
              <div className="workspace-links-head">
                <h3 id="workspace-host-title">{t("关联主机", "Linked hosts")}</h3>
                <span className="footnote num" aria-live="polite">
                  {t("已选 {count} / {total}", "{count} / {total} selected", { count: selected.size, total: hosts.length })}
                </span>
                {hosts.length > 0 && (
                  <IconButton ref={searchButton} aria-expanded={search !== null}
                    aria-label={search === null ? t("搜索主机", "Search hosts") : t("收起搜索", "Close search")}
                    onClick={() => search === null ? setSearch("") : hideSearch()}>
                    <Icon name={search === null ? "search" : "close"} />
                  </IconButton>
                )}
              </div>
              {search !== null && (
                <SearchInput ref={searchField} autoFocus type="search" value={search}
                  aria-label={t("搜索主机", "Search hosts")}
                  placeholder={t("搜索主机名、用户名或地址", "Search by host, user or address")}
                  onChange={(e) => setSearch(e.target.value)}
                  onKeyDown={(e) => { if (e.key === "Enter") e.preventDefault(); }} />
              )}
              <div className="workspace-hosts" role="group" aria-labelledby="workspace-host-title">
                {!hosts.length ? (
                  <p className="footnote">{t("暂无主机，可先创建项目后再添加主机。", "No hosts yet. You can add hosts later.")}</p>
                ) : !matches.length ? (
                  <div className="workspace-empty">
                    <span role="status">{t("没有匹配的主机", "No matching hosts")}</span>
                    <LinkButton onClick={() => { setSearch(""); searchField.current?.focus(); }}>
                      {t("清除搜索", "Clear search")}
                    </LinkButton>
                  </div>
                ) : matches.map((h) => (
                  <label className="checkbox-row" key={h.id}>
                    <Checkbox checked={selected.has(h.id)} disabled={busy}
                      onChange={(e) => setHostIDs(e.target.checked ? [...hostIDs, h.id] : hostIDs.filter((id) => id !== h.id))} />
                    <Icon name="server" />
                    <span className="workspace-host-name">{h.name}
                      {h.production && <span className="lib-production">{t("生产", "Prod")}</span>}
                    </span>
                    <span className="mono">{h.user}@{h.address}</span>
                  </label>
                ))}
              </div>
              {hosts.length > 0 && <p className="footnote">{t("同一台主机可以关联多个项目。", "A host can belong to multiple workspaces.")}</p>}
            </div>
            {workspace && (
              <div className="workspace-access">
                <Icon name="shield" />
                <div>
                  <h3>{t("AI 会话授权", "AI session access")}</h3>
                  <p className="footnote" id="workspace-access-help" role="status">
                    {dirty ? t("有未保存的修改，保存后可撤销授权。", "Save your changes before revoking access.")
                      : revoked ? t("已撤销此项目现有的 AI 会话授权，再次访问时需要重新申请。", "Existing AI sessions revoked. They must request access again.")
                      : t("撤销后，现有会话需要重新申请访问权限。", "After revocation, existing sessions must request access again.")}
                  </p>
                </div>
                <Button disabled={busy || dirty}
                  aria-describedby="workspace-access-help" onClick={() => ask("revoke")}>
                  {t("撤销授权", "Revoke access")}
                </Button>
              </div>
            )}
          </div>
          {error && <p className="msg-error workspace-error" role="alert">{translateBackendText(error, locale)}</p>}
          <div className="dialog-foot workspace-foot">
            {workspace && (
              <Button variant="plain-danger" className="workspace-delete" disabled={busy} onClick={() => ask("delete")}>
                <Icon name="trash" />{t("删除项目", "Delete Workspace")}
              </Button>
            )}
            <Button disabled={busy} onClick={requestClose}>{t("取消", "Cancel")}</Button>
            <Button type="submit" variant="primary" loading={pending === "save"} disabled={!canSave}>
              {pending === "save" ? t("保存中…", "Saving…") : workspace ? t("保存修改", "Save Changes") : t("创建项目", "Create Workspace")}
            </Button>
          </div>
        </form>
        {confirm && (
          <EditorConfirmation {...prompts[confirm]} busy={busy}
            cancelLabel={confirm === "discard" ? t("继续编辑", "Keep editing") : t("取消", "Cancel")}
            disabled={confirm === "revoke" && dirty} onCancel={cancel} onConfirm={confirmAction} />
        )}
    </Modal>
  );
}
