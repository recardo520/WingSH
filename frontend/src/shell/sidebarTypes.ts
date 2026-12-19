import type { Host } from "../api";
export function shortenPath(p?: string) {
  if (!p) return "";
  return p.replace(/^\/Users\/[^/]+/, "~").replace(/^\/home\/[^/]+/, "~");
}

export interface PriorityItem {
  id: string;
  title: string;
  tag: string;
  dot: string;
  summary: string;
  run: () => void;
}

export interface SidebarTreeProps {
  open: boolean;
  onToggleOpen: () => void;
  searchRef: React.RefObject<HTMLInputElement | null>;
  filterOpenSignal?: number;
  onAddConnection: (workspaceId: string, kind: "ssh" | "kube") => void;
  onAddViaJump: (jumpHost: Host) => void;
  onEditHost: (host: Host) => void;
  onOpenHostInspector: (host: Host) => void;
  onOpenWorkspaces: (mode: "new" | "edit", workspaceId?: string) => void;
  onStartResize: (e: React.MouseEvent) => void;
  resizing: boolean;
}
