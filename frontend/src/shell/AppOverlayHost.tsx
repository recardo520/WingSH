import { useCallback } from "react";
import type { Host } from "../api";
import { useOverlayStore } from "../app/state/stores/overlayStore";
import { HostOverlays } from "../features/hosts";
import { SettingsSheet } from "../features/settings";
import { CommandPalette } from "./CommandPalette";

export function AppOverlayHost({
  onToggleSidebar,
}: {
  onToggleSidebar: () => void;
}) {
  const paletteOpen = useOverlayStore((s) => s.paletteOpen);
  const settingsTab = useOverlayStore((s) => s.settingsTab);

  const setPaletteOpen = useOverlayStore((s) => s.setPaletteOpen);
  const openNewHost = useOverlayStore((s) => s.openNewHost);
  const openWorkspaces = useOverlayStore((s) => s.openWorkspaces);
  const closeSettings = useOverlayStore((s) => s.closeSettings);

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
          onToggleSidebar={onToggleSidebar}
        />
      )}

      <HostOverlays />

      {settingsTab && (
        <SettingsSheet
          key={settingsTab}
          initialTab={settingsTab}
          close={closeSettings}
        />
      )}
    </>
  );
}
