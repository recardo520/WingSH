import { useEffect, useRef } from "react";
import { connectionForHost, isMac } from "../api";
import { hasOpenModal } from "../shared/patterns/Modal";
import { useCoreDataStore } from "../app/state/coreStore";
import { useNavigationStore } from "../app/state/stores/navigationStore";
import { useOverlayStore } from "../app/state/stores/overlayStore";
import {
  resolveActiveSession,
  resolveActiveTerminal,
  useSessionsStore,
} from "../app/state/stores/sessionsStore";
import { useSessionActions } from "../app/state/tabsStore";

export interface GlobalShortcutDeps {
  setSidebarOpen: (next: boolean | ((open: boolean) => boolean)) => void;
}

export type ShortcutAction =
  | { type: "toggle-palette" }
  | { type: "toggle-sidebar" }
  | { type: "open-settings" }
  | { type: "toggle-dock"; mode: "approvals" | "inspector" }
  | { type: "new-terminal-or-tab" }
  | { type: "close-active" }
  | { type: "focus-session-index"; index: number }
  | { type: "step-session"; delta: -1 | 1 }
  | { type: "step-terminal"; delta: -1 | 1 }
  | { type: "focus-sidebar-filter" }
  | { type: "dismiss-dock" };

export interface ShortcutMatchContext {
  inXterm: boolean;
  isInput: boolean;
  hasDialog: boolean;
  paletteOpen: boolean;
  mac: boolean;
}

/**
 * Pure platform-safe shortcut matcher.
 * - macOS binds app chords to Meta (⌘).
 * - Non-Mac uses Ctrl+Shift inside xterm so shell Ctrl chords pass through cleanly.
 * - Always respects IME composition (`isComposing` / `keyCode === 229`) and open modals.
 */
export function matchGlobalShortcut(
  event: Pick<
    KeyboardEvent,
    | "defaultPrevented"
    | "isComposing"
    | "keyCode"
    | "key"
    | "metaKey"
    | "ctrlKey"
    | "altKey"
    | "shiftKey"
  >,
  ctx: ShortcutMatchContext,
): ShortcutAction | null {
  if (event.defaultPrevented || event.isComposing || event.keyCode === 229) {
    return null;
  }

  const key = event.key.toLowerCase();
  const appMod = ctx.mac
    ? event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey
    : event.ctrlKey && !event.metaKey && !event.altKey && (event.shiftKey || !ctx.inXterm);

  const appShiftMod = ctx.mac
    ? event.metaKey && event.shiftKey && !event.ctrlKey && !event.altKey
    : event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey;

  const strictXtermSafeMod = ctx.mac
    ? event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey
    : event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey;

  // ⌘K / Ctrl(+Shift)+K: Command Palette (allowed to toggle itself closed)
  if (appMod && key === "k") {
    if (ctx.hasDialog && !ctx.paletteOpen) return null;
    return { type: "toggle-palette" };
  }

  if (ctx.hasDialog) return null;

  // ⌘B / Ctrl(+Shift)+B: Toggle Sidebar
  if (appMod && key === "b") {
    return { type: "toggle-sidebar" };
  }

  // ⌘, / Ctrl+,: Open Settings
  const settingsMod = ctx.mac
    ? event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey
    : event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey;
  if (settingsMod && event.key === ",") {
    return { type: "open-settings" };
  }

  // ⌘⇧A / Ctrl+Shift+A: Toggle AI Approvals Dock
  if (appShiftMod && key === "a") {
    return { type: "toggle-dock", mode: "approvals" };
  }

  // ⌘I / Ctrl+Shift+I: Toggle Session & Host Inspector
  if (strictXtermSafeMod && key === "i") {
    return { type: "toggle-dock", mode: "inspector" };
  }

  // ⌘T / Ctrl+Shift+T: New terminal on current connected host, else open tab picker
  if (strictXtermSafeMod && key === "t") {
    return { type: "new-terminal-or-tab" };
  }

  // ⌘W / Ctrl+Shift+W: Close active terminal sub-tab first, or close current host session tab
  if (strictXtermSafeMod && key === "w") {
    return { type: "close-active" };
  }

  // ⌘1-9 (macOS) or Alt+1-9 (non-Mac): Switch open host session by index
  const tabIndexMod = ctx.mac
    ? event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey
    : event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey;
  if (tabIndexMod && event.key >= "1" && event.key <= "9") {
    return { type: "focus-session-index", index: Number(event.key) - 1 };
  }

  // ⌘⇧[ / ] (macOS) or Ctrl+PageUp / PageDown: Step prev/next open host session
  if (ctx.mac && appShiftMod && (event.key === "[" || event.key === "{")) {
    return { type: "step-session", delta: -1 };
  }
  if (ctx.mac && appShiftMod && (event.key === "]" || event.key === "}")) {
    return { type: "step-session", delta: 1 };
  }
  if (!ctx.mac && event.ctrlKey && !event.metaKey && !event.altKey) {
    if (event.key === "PageUp") return { type: "step-session", delta: -1 };
    if (event.key === "PageDown") return { type: "step-session", delta: 1 };
  }

  // ⌘⌥← / → (macOS) or Alt+Shift+[ / ] (non-Mac): Switch terminal sub-tabs within current host
  if (!ctx.isInput || ctx.inXterm) {
    if (
      ctx.mac &&
      event.metaKey &&
      event.altKey &&
      !event.ctrlKey &&
      !event.shiftKey
    ) {
      if (event.key === "ArrowLeft") return { type: "step-terminal", delta: -1 };
      if (event.key === "ArrowRight") return { type: "step-terminal", delta: 1 };
    }
    if (
      !ctx.mac &&
      event.altKey &&
      event.shiftKey &&
      !event.metaKey &&
      !event.ctrlKey
    ) {
      if (event.key === "[" || event.key === "{") {
        return { type: "step-terminal", delta: -1 };
      }
      if (event.key === "]" || event.key === "}") {
        return { type: "step-terminal", delta: 1 };
      }
    }
  }

  // Non-input, non-xterm shortcuts
  if (!ctx.inXterm && !ctx.isInput) {
    if (
      event.key === "/" &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey
    ) {
      return { type: "focus-sidebar-filter" };
    }
    if (event.key === "Escape") {
      return { type: "dismiss-dock" };
    }
  }

  return null;
}

/**
 * Registers the global `keydown` listener once for the app shell lifetime,
 * reading current store state via `.getState()` and refs.
 */
export function useGlobalShortcuts({ setSidebarOpen }: GlobalShortcutDeps): void {
  const sessionActions = useSessionActions();
  const refs = useRef({ setSidebarOpen, sessionActions });
  refs.current = { setSidebarOpen, sessionActions };

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null;
      const inXterm = Boolean(target?.closest(".xterm"));
      const isInput =
        target?.tagName === "INPUT" ||
        target?.tagName === "TEXTAREA" ||
        target?.tagName === "SELECT" ||
        Boolean(target?.isContentEditable);

      const overlays = useOverlayStore.getState();
      const action = matchGlobalShortcut(event, {
        inXterm,
        isInput,
        hasDialog: hasOpenModal(),
        paletteOpen: overlays.paletteOpen,
        mac: isMac,
      });
      if (!action) return;

      const nav = useNavigationStore.getState();
      const sess = useSessionsStore.getState();
      const core = useCoreDataStore.getState();
      const { setSidebarOpen: updateSidebar, sessionActions: actions } =
        refs.current;

      switch (action.type) {
        case "toggle-palette":
          event.preventDefault();
          overlays.setPaletteOpen((open) => !open);
          return;
        case "toggle-sidebar":
          event.preventDefault();
          updateSidebar((open) => !open);
          return;
        case "open-settings":
          event.preventDefault();
          overlays.openSettings("general");
          return;
        case "toggle-dock":
          event.preventDefault();
          nav.toggleDock(action.mode);
          return;
        case "new-terminal-or-tab": {
          event.preventDefault();
          const activeSession = resolveActiveSession(
            nav.mainView,
            sess.sessions,
            sess.activeSessionId,
          );
          const sessionHost = activeSession
            ? core.hostMap.get(activeSession.hostId)
            : undefined;
          const sessionHostReady = sessionHost
            ? connectionForHost(
                core.snapshot?.connections ?? [],
                sessionHost.id,
              )?.state === "ready"
            : false;
          if (sessionHost && sessionHostReady) {
            void actions.openNewTerminal(sessionHost);
          } else {
            overlays.triggerNewTab();
          }
          return;
        }
        case "close-active": {
          if(nav.mainView==="cluster"){
            event.preventDefault();
            nav.closeCluster(nav.clusterId);
            return;
          }
          const activeSession = resolveActiveSession(
            nav.mainView,
            sess.sessions,
            sess.activeSessionId,
          );
          if (activeSession) {
            event.preventDefault();
            const activeTerminal = resolveActiveTerminal(
              activeSession,
              core.terminals,
            );
            if (activeSession.view === "terminal" && activeTerminal) {
              actions.requestCloseTerminal(activeTerminal.id);
            } else {
              actions.requestCloseSession(activeSession.hostId);
            }
          }
          return;
        }
        case "focus-session-index": {
          const targetSession = sess.sessions[action.index];
          if (targetSession) {
            event.preventDefault();
            sess.focusSession(targetSession.hostId);
          }
          return;
        }
        case "step-session":
          event.preventDefault();
          sess.stepSession(action.delta);
          return;
        case "step-terminal":
          event.preventDefault();
          sess.stepTerminal(action.delta);
          return;
        case "focus-sidebar-filter":
          event.preventDefault();
          updateSidebar(true);
          overlays.triggerFilterOpen();
          return;
        case "dismiss-dock":
          if (
            nav.dockMode &&
            !sess.confirmCloseTerminalId &&
            !sess.confirmCloseSessionHostId &&
            !document.querySelector("[data-radix-popper-content-wrapper]")
          ) {
            event.preventDefault();
            nav.setDockMode(null);
          }
          return;
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
}
