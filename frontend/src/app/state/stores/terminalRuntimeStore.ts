import { create } from "zustand";

export interface TerminalRuntimeHandle {
  cols: number;
  rows: number;
  openSearch: () => void;
  resync: () => void;
  copySelection: () => void;
  paste: () => void;
}

const terminalHandles = new Map<string, TerminalRuntimeHandle>();

export function registerTerminalHandle(
  id: string,
  handle: TerminalRuntimeHandle | null,
) {
  if (handle) terminalHandles.set(id, handle);
  else terminalHandles.delete(id);
}

export function getTerminalHandle(
  id: string,
): TerminalRuntimeHandle | undefined {
  return terminalHandles.get(id);
}

export interface TerminalRuntimeState {
  terminalMeta: Record<string, { cols: number; rows: number }>;
  updateTerminalDims: (id: string, cols: number, rows: number) => void;
}

export const useTerminalRuntimeStore = create<TerminalRuntimeState>((set) => ({
  terminalMeta: {},
  updateTerminalDims: (id, cols, rows) =>
    set((s) => {
      const cur = s.terminalMeta[id];
      if (cur && cur.cols === cols && cur.rows === rows) return s;
      return { terminalMeta: { ...s.terminalMeta, [id]: { cols, rows } } };
    }),
}));
