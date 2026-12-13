import { useCallback, type ReactNode } from "react";
import { adaptHost, desktopCall, errorText, type Host } from "../api";
import { ConnectFlowSheet } from "../features/hosts/ConnectFlowSheet";
import { CommandPalette } from "./CommandPalette";
import { Icon } from "../shared/ui/Icon";
import { ModalBannerContext } from "../shared/ui/Modal";
import { useI18n, message } from "../shared/i18n";
import { HostFormSheet } from "../features/hosts/HostFormSheet";
import { WorkspaceSheet } from "../features/hosts/WorkspaceSheet";
import { SettingsSheet } from "../features/settings/SettingsSheet";
import {
  useCoreActions,
  useCoreDataStore,
  useCoreSnapshot,
  useFeedbackStore,
  usePreferencesStore,
} from "../app/state/coreStore";
import {
  selectCanQuickDismissBlocking,
  selectHasBlockingModal,
  useOverlayStore,
} from "../app/state/stores/overlayStore";
import { useNavigationStore } from "../app/state/tabsStore";

/**
 * Single source of truth for the deferred authentication relay banner shown
 * inside blocking modals (`HostFormSheet`, `SettingsSheet`, `WorkspaceSheet`,
 * `CommandPalette`) while trust/MFA/credential auth is queued.
 */
export function DeferredAuthBannerProvider({
  children,
}: {
  children: ReactNode;
}) {
  const hasBlockingModal = useOverlayStore(selectHasBlockingModal);
  const { t } = useI18n();
  const canQuickDismissBlocking = useOverlayStore(
    selectCanQuickDismissBlocking,
  );
  const dismissQuickBlockingOverlays = useOverlayStore(
    (s) => s.dismissQuickBlockingOverlays,
  );
  const { snapshot, hostMap, connectSession, activeTrust, activeChallenge } =
    useCoreSnapshot();

  const activeChallengeConn = activeChallenge
    ? snapshot?.connections.find((c) => c.id === activeChallenge.connection_id)
    : undefined;
  const activeChallengeTargetHost =
    activeChallenge &&
    activeChallengeConn &&
    activeChallengeConn.host_id !== activeChallenge.host_id
      ? hostMap.get(activeChallengeConn.host_id)
      : undefined;

  const activeTrustConn = activeTrust
    ? snapshot?.connections.find((c) => c.id === activeTrust.connection_id)
    : undefined;
  const activeTrustHost = activeTrust
    ? hostMap.get(activeTrust.host_id)
    : undefined;
  const activeTrustTargetHost =
    activeTrust &&
    activeTrustConn &&
    activeTrustConn.host_id !== activeTrust.host_id
      ? hostMap.get(activeTrustConn.host_id)
      : undefined;

  const deferredAuthBanner =
    hasBlockingModal && (activeTrust || activeChallenge || connectSession) ? (
      <div className="modal-deferred-auth" role="alert">
        <Icon name="shield" />
        <span>
          {activeTrust
            ? activeTrustTargetHost
              ? t(
                  "跳板主机「{jump}」（用于连接「{target}」）正在等待指纹核对，关闭当前窗口后将自动弹出。",
                  "Jump host \"{jump}\" (for connecting to \"{target}\") is awaiting fingerprint verification. It will appear once you close this dialog.",
                  {
                    jump: activeTrustHost?.name ?? activeTrust.host_id,
                    target: activeTrustTargetHost.name,
                  },
                )
              : t(
                  "主机「{host}」正在等待指纹核对，关闭当前窗口后将自动弹出。",
                  "Host \"{host}\" is awaiting fingerprint verification. It will appear once you close this dialog.",
                  { host: activeTrustHost?.name ?? activeTrust.host_id },
                )
            : activeChallenge
              ? activeChallengeTargetHost
                ? t(
                    "跳板主机「{jump}」（用于连接「{target}」）正在等待交互式 MFA 验证，关闭当前窗口后将自动弹出。",
                    "Jump host \"{jump}\" (for connecting to \"{target}\") is awaiting interactive MFA verification. It will appear once you close this dialog.",
                    {
                      jump: hostMap.get(activeChallenge.host_id)?.name ?? activeChallenge.host_id,
                      target: activeChallengeTargetHost.name,
                    },
                  )
                : t(
                    "主机「{host}」正在等待交互式 MFA 验证，关闭当前窗口后将自动弹出。",
                    "Host \"{host}\" is awaiting interactive MFA verification. It will appear once you close this dialog.",
                    { host: hostMap.get(activeChallenge.host_id)?.name ?? activeChallenge.host_id },
                  )
              : t(
                  "主机「{host}」需要提供认证凭据以继续{action}，关闭当前窗口后将自动弹出。",
                  "Host \"{host}\" requires credentials to continue {action}. It will appear once you close this dialog.",
                  {
                    host: connectSession!.host.name,
                    action: connectSession!.mode === "expand" ? t("新增连接", "opening a dedicated connection") : t("连接", "connecting"),
                  },
                )}
        </span>
        {canQuickDismissBlocking && (
          <button
            type="button"
            className="btn sm warn"
            onClick={dismissQuickBlockingOverlays}
          >
            {activeTrust
              ? t("立即核对指纹", "Verify fingerprint now")
              : activeChallenge
                ? t("立即验证", "Verify now")
                : t("立即提供凭据", "Enter credentials now")}
          </button>
        )}
      </div>
    ) : null;

  return (
    <ModalBannerContext.Provider value={deferredAuthBanner}>
      {children}
    </ModalBannerContext.Provider>
  );
}

export function AppOverlayHost({
  onToggleSidebar,
  onOpenApprovalJob,
}: {
  onToggleSidebar: () => void;
  onOpenApprovalJob: (jobId?: string) => void;
}) {
  const paletteOpen = useOverlayStore((s) => s.paletteOpen);
  const { t } = useI18n();
  const hostForm = useOverlayStore((s) => s.hostForm);
  const workspaceSheet = useOverlayStore((s) => s.workspaceSheet);
  const settingsTab = useOverlayStore((s) => s.settingsTab);
  const hasBlockingModal = useOverlayStore(selectHasBlockingModal);

  const setPaletteOpen = useOverlayStore((s) => s.setPaletteOpen);
  const setHostForm = useOverlayStore((s) => s.setHostForm);
  const openNewHost = useOverlayStore((s) => s.openNewHost);
  const openWorkspaces = useOverlayStore((s) => s.openWorkspaces);
  const closeWorkspaces = useOverlayStore((s) => s.closeWorkspaces);
  const closeSettings = useOverlayStore((s) => s.closeSettings);

  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const { refresh } = useCoreActions();
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const setActiveWorkspaceId = usePreferencesStore(
    (s) => s.setActiveWorkspaceId,
  );
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const setSelectedHostForLibrary = useNavigationStore(
    (s) => s.setSelectedHostForLibrary,
  );

  const handleClosePalette = useCallback(
    () => setPaletteOpen(false),
    [setPaletteOpen],
  );
  const handleAddHostFromPalette = useCallback(
    () => openNewHost(),
    [openNewHost],
  );
  const handleAddViaJump = useCallback(
    (jump: Host) => openNewHost({ defaultJumpHostID: jump.id }),
    [openNewHost],
  );

  return (
    <>
      {paletteOpen && (
        <CommandPalette
          close={handleClosePalette}
          onAddHost={handleAddHostFromPalette}
          onAddViaJump={handleAddViaJump}
          onOpenWorkspaces={openWorkspaces}
          onOpenApprovalJob={onOpenApprovalJob}
          onToggleSidebar={onToggleSidebar}
        />
      )}

      {workspaceSheet && (
        <WorkspaceSheet
          key={`${workspaceSheet.mode}:${workspaceSheet.workspaceId ?? ""}`}
          workspaces={workspaces ?? []}
          hosts={hosts ?? []}
          initialMode={workspaceSheet.mode}
          initialWorkspaceId={workspaceSheet.workspaceId}
          close={closeWorkspaces}
          refresh={refresh}
          onSelectWorkspace={(wsId) => setActiveWorkspaceId(wsId)}
        />
      )}

      {hostForm && (
        <HostFormSheet
          initial={
            hostForm.mode === "edit"
              ? hostMap.get(hostForm.host.id) ?? hostForm.host
              : undefined
          }
          defaultJumpHostID={
            hostForm.mode === "new" ? hostForm.defaultJumpHostID : undefined
          }
          initialWorkspaceID={
            hostForm.mode === "new"
              ? (hostForm.workspaceId ?? activeWorkspaceId)
              : ""
          }
          hosts={hosts ?? []}
          workspaces={workspaces ?? []}
          close={() => setHostForm(null)}
          onDeleted={async () => {
            setHostForm(null);
            await refresh();
            pushToast(message("已删除主机", "Host deleted"));
          }}
          onImported={async () => {
            await refresh();
          }}
          onCredentialsChanged={async () => {
            await refresh();
          }}
          save={async (input, rememberSecret) => {
            const saved = adaptHost(await desktopCall("SaveHost", input));
            // Switch the modal to edit mode immediately after SaveHost so retries
            // update the saved host idempotently.
            setHostForm({ mode: "edit", host: saved });
            setSelectedHostForLibrary(saved.id);
            await refresh();
            const secret = input.password;
            if (rememberSecret && secret) {
              try {
                await desktopCall("StoreAuthenticationSecret", saved.id, secret, true);
              } catch (err) {
                throw new Error(
                  t(
                    "主机配置已保存，但未能记住凭据。{error}",
                    "Host settings saved, but credentials could not be stored. {error}",
                    { error: errorText(err) },
                  ),
                );
              }
              await refresh();
            }
            setHostForm(null);
            pushToast(message("已保存主机「{name}」", "Saved host \"{name}\"", { name: saved.name }));
          }}
        />
      )}

      {settingsTab && (
        <SettingsSheet
          key={settingsTab}
          initialTab={settingsTab}
          close={closeSettings}
        />
      )}

      <ConnectFlowSheet hasBlockingModal={hasBlockingModal} />
    </>
  );
}
