import { create } from "zustand";

export interface AirlockCursor {
  processId: string;
  generation: number;
  lastSeq: number;
}

export interface AirlockState {
  airlockCursor: AirlockCursor;
  advanceAirlockCursor: (
    processId: string,
    generation: number,
    seq: number,
  ) => void;
}

export const useAirlockStore = create<AirlockState>((set) => ({
  airlockCursor: { processId: "", generation: 0, lastSeq: 0 },
  advanceAirlockCursor: (processId, generation, seq) =>
    set((s) => {
      const prev = s.airlockCursor;
      if (prev.processId !== processId || prev.generation !== generation) {
        return { airlockCursor: { processId, generation, lastSeq: seq } };
      }
      if (seq <= prev.lastSeq) return s;
      return { airlockCursor: { processId, generation, lastSeq: seq } };
    }),
}));
