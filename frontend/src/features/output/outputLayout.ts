import { estimateVisualCols, safeCutBackward, safeCutForward, type OutputBuffer, type OutputLine } from "./outputBuffer";
const BLOCK_SIZE = 256;

export interface VirtualItem {
  key: string;
  lineId: number;
  lineIndex: number;
  start: number;
  end: number;
  height: number;
}

export interface ScrollAnchor {
  lineId: number;
  charOffset: number;
  offsetWithinItem: number;
}

export interface Metrics {
  viewportWidth: number;
  viewportHeight: number;
  contentWidth: number;
  charWidth: number;
  lineHeight: number;
}

export class WrapLayout {
  items: VirtualItem[] = [];
  private head = 0;
  blockSums: number[] = [];
  totalHeight = 0;
  private measured = new Map<string, number>();
  private keyToPhysical = new Map<string, number>();
  private lineToFirstPhysical = new Map<number, number>();
  private syncedLineCount = 0;
  private syncedFirstLineId = 0;
  private syncedLastLineId = 0;
  private syncedLastLineLen = 0;
  private syncedFirstLineLen = 0;

  get length(): number {
    return this.items.length - this.head;
  }

  getItem(index: number): VirtualItem | undefined {
    const physical = this.head + index;
    if (physical < this.head || physical >= this.items.length) return undefined;
    return this.items[physical];
  }

  getIndexByKey(key: string): number {
    const physical = this.keyToPhysical.get(key);
    if (physical === undefined || physical < this.head) return -1;
    return physical - this.head;
  }

  clearMeasurements(): void {
    this.measured.clear();
  }

  reset(): void {
    this.items = [];
    this.head = 0;
    this.blockSums = [];
    this.totalHeight = 0;
    this.measured.clear();
    this.keyToPhysical.clear();
    this.lineToFirstPhysical.clear();
    this.syncedLineCount = 0;
    this.syncedFirstLineId = 0;
    this.syncedLastLineId = 0;
    this.syncedLastLineLen = 0;
    this.syncedFirstLineLen = 0;
  }

  private pushLineItems(
    line: OutputLine,
    charsPerLine: number,
    lineHeight: number,
  ): void {
    const firstPhysical = this.items.length;
    this.lineToFirstPhysical.set(line.id, firstPhysical);
    if (!line.chunks) {
      const key = `${line.id}:0:${line.text.length}`;
      const cached = this.measured.get(key);
      const estLines = Math.max(1, Math.ceil(line.visualCols / charsPerLine));
      const height = cached ?? estLines * lineHeight;
      this.keyToPhysical.set(key, this.items.length);
      this.items.push({
        key,
        lineId: line.id,
        lineIndex: 0,
        start: 0,
        end: line.text.length,
        height,
      });
      this.totalHeight += height;
    } else {
      const offsets = line.chunks;
      for (let c = 0; c < offsets.length - 1; c++) {
        const start = offsets[c];
        const end = offsets[c + 1];
        const key = `${line.id}:${start}:${end}`;
        const cached = this.measured.get(key);
        const cols =
          cached === undefined
            ? estimateVisualCols(line.text, start, end)
            : 0;
        const height =
          cached ?? Math.max(1, Math.ceil(cols / charsPerLine)) * lineHeight;
        this.keyToPhysical.set(key, this.items.length);
        this.items.push({
          key,
          lineId: line.id,
          lineIndex: 0,
          start,
          end,
          height,
        });
        this.totalHeight += height;
      }
    }
  }

  private rebuildBlocks(): void {
    const n = this.length;
    const blockCount = Math.ceil(n / BLOCK_SIZE);
    const sums = new Array<number>(blockCount);
    let total = 0;
    for (let b = 0; b < blockCount; b++) {
      const from = this.head + b * BLOCK_SIZE;
      const to = Math.min(this.items.length, from + BLOCK_SIZE);
      let s = 0;
      for (let j = from; j < to; j++) s += this.items[j].height;
      sums[b] = s;
      total += s;
    }
    this.blockSums = sums;
    this.totalHeight = total;
  }

  private compactIfNeeded(): void {
    if (this.head >= 4096 && this.head * 2 >= this.items.length) {
      this.items = this.items.slice(this.head);
      this.head = 0;
      this.keyToPhysical.clear();
      this.lineToFirstPhysical.clear();
      for (let i = 0; i < this.items.length; i++) {
        const item = this.items[i];
        this.keyToPhysical.set(item.key, i);
        if (!this.lineToFirstPhysical.has(item.lineId)) {
          this.lineToFirstPhysical.set(item.lineId, i);
        }
      }
    }
  }

  /**
   * Incrementally synchronizes newly appended / head-evicted lines in O(delta).
   * Falls back to full rebuild only when geometry changed or first line was trimmed.
   */
  syncIncremental(
    buffer: OutputBuffer,
    contentWidth: number,
    charWidth: number,
    lineHeight: number,
    forceRebuild: boolean,
  ): void {
    const count = buffer.lineCount;
    if (count === 0) {
      this.reset();
      return;
    }
    const firstLine = buffer.getLine(0)!;
    const lastLine = buffer.getLine(count - 1)!;

    // Fallback to full rebuild when geometry changed, empty layout, or head single-line was trimmed in-place.
    if (
      forceRebuild ||
      this.syncedLineCount === 0 ||
      firstLine.id < this.syncedFirstLineId ||
      (firstLine.id === this.syncedFirstLineId &&
        firstLine.text.length !== this.syncedFirstLineLen &&
        count > 1) ||
      (firstLine.id === this.syncedFirstLineId &&
        count === 1 &&
        firstLine.id === this.syncedLastLineId &&
        firstLine.text.length < this.syncedFirstLineLen)
    ) {
      this.rebuild(buffer, contentWidth, charWidth, lineHeight);
      return;
    }

    const safeCharWidth = Math.max(4, charWidth);
    const charsPerLine = Math.max(1, Math.floor(contentWidth / safeCharWidth));
    const minLineId = firstLine.id;

    // 1. Evict head items whose lineId < minLineId in O(evicted)
    let evictedAny = false;
    while (
      this.head < this.items.length &&
      this.items[this.head].lineId < minLineId
    ) {
      const old = this.items[this.head];
      this.head++;
      this.totalHeight -= old.height;
      this.keyToPhysical.delete(old.key);
      this.measured.delete(old.key);
      if (this.lineToFirstPhysical.get(old.lineId) !== undefined) {
        this.lineToFirstPhysical.delete(old.lineId);
      }
      evictedAny = true;
    }

    // 2. If the previous last line is still in buffer and grew, re-emit only that line's items
    let appendFromIdx = 0;
    if (this.length > 0) {
      const prevLastIdx = buffer.findLineIndexById(this.syncedLastLineId);
      if (prevLastIdx === -1) {
        // Entire previous window was evicted -> rebuild cleanly
        this.rebuild(buffer, contentWidth, charWidth, lineHeight);
        return;
      }
      const prevLastLine = buffer.getLine(prevLastIdx)!;
      if (prevLastLine.text.length !== this.syncedLastLineLen) {
        // Pop items belonging to syncedLastLineId from tail
        while (
          this.items.length > this.head &&
          this.items[this.items.length - 1].lineId === this.syncedLastLineId
        ) {
          const popped = this.items.pop()!;
          this.totalHeight -= popped.height;
          this.keyToPhysical.delete(popped.key);
          this.measured.delete(popped.key);
        }
        this.lineToFirstPhysical.delete(this.syncedLastLineId);
        this.pushLineItems(prevLastLine, charsPerLine, lineHeight);
      }
      appendFromIdx = prevLastIdx + 1;
    }

    // 3. Push newly added lines in O(added)
    const prevBlockCount = this.blockSums.length;
    const prevLogicalLen = this.length;
    for (let i = appendFromIdx; i < count; i++) {
      this.pushLineItems(buffer.getLine(i)!, charsPerLine, lineHeight);
    }

    if (evictedAny) {
      this.compactIfNeeded();
      this.rebuildBlocks();
    } else {
      // Update only the last touched block + newly created blocks in O(added)
      const startBlock = Math.max(0, Math.floor(Math.max(0, prevLogicalLen - 1) / BLOCK_SIZE));
      const newBlockCount = Math.ceil(this.length / BLOCK_SIZE);
      this.blockSums.length = newBlockCount;
      for (let b = startBlock; b < newBlockCount; b++) {
        const from = this.head + b * BLOCK_SIZE;
        const to = Math.min(this.items.length, from + BLOCK_SIZE);
        let s = 0;
        for (let j = from; j < to; j++) s += this.items[j].height;
        this.blockSums[b] = s;
      }
      if (newBlockCount < prevBlockCount) {
        this.rebuildBlocks();
      }
    }

    this.syncedLineCount = count;
    this.syncedFirstLineId = firstLine.id;
    this.syncedFirstLineLen = firstLine.text.length;
    this.syncedLastLineId = lastLine.id;
    this.syncedLastLineLen = lastLine.text.length;
  }

  rebuild(
    buffer: OutputBuffer,
    contentWidth: number,
    charWidth: number,
    lineHeight: number,
  ): void {
    const safeCharWidth = Math.max(4, charWidth);
    const charsPerLine = Math.max(1, Math.floor(contentWidth / safeCharWidth));
    const count = buffer.lineCount;
    const minLineId = buffer.firstLineId;

    // Prune stale measurements for evicted lines so cache stays strictly bounded.
    if (this.measured.size > 0 && minLineId > 0) {
      for (const key of this.measured.keys()) {
        const sep = key.indexOf(":");
        const id = Number(sep === -1 ? key : key.slice(0, sep));
        if (id < minLineId) {
          this.measured.delete(key);
        }
      }
    }

    this.items = [];
    this.head = 0;
    this.totalHeight = 0;
    this.keyToPhysical.clear();
    this.lineToFirstPhysical.clear();

    for (let i = 0; i < count; i++) {
      this.pushLineItems(buffer.getLine(i)!, charsPerLine, lineHeight);
    }

    this.rebuildBlocks();
    this.syncedLineCount = count;
    if (count > 0) {
      const firstLine = buffer.getLine(0)!;
      const lastLine = buffer.getLine(count - 1)!;
      this.syncedFirstLineId = firstLine.id;
      this.syncedFirstLineLen = firstLine.text.length;
      this.syncedLastLineId = lastLine.id;
      this.syncedLastLineLen = lastLine.text.length;
    } else {
      this.syncedFirstLineId = 0;
      this.syncedFirstLineLen = 0;
      this.syncedLastLineId = 0;
      this.syncedLastLineLen = 0;
    }
  }

  getTop(index: number): number {
    if (index <= 0) return 0;
    const clamped = Math.min(index, this.length);
    const fullBlocks = Math.floor(clamped / BLOCK_SIZE);
    let top = 0;
    for (let b = 0; b < fullBlocks; b++) top += this.blockSums[b];
    const startPhys = this.head + fullBlocks * BLOCK_SIZE;
    const endPhys = this.head + clamped;
    for (let i = startPhys; i < endPhys; i++) {
      top += this.items[i].height;
    }
    return top;
  }

  findIndexAtOffset(offset: number): number {
    const n = this.length;
    if (n === 0 || offset <= 0) return 0;
    let acc = 0;
    let block = 0;
    while (block < this.blockSums.length && acc + this.blockSums[block] <= offset) {
      acc += this.blockSums[block];
      block++;
    }
    if (block >= this.blockSums.length) return n - 1;
    let idx = block * BLOCK_SIZE;
    const end = Math.min(n, idx + BLOCK_SIZE);
    while (idx < end - 1 && acc + this.items[this.head + idx].height <= offset) {
      acc += this.items[this.head + idx].height;
      idx++;
    }
    return idx;
  }

  findAnchorItemIndex(lineId: number, charOffset: number): number {
    const firstPhys = this.lineToFirstPhysical.get(lineId);
    if (firstPhys === undefined || firstPhys < this.head) return -1;
    let phys = firstPhys;
    while (phys < this.items.length && this.items[phys].lineId === lineId) {
      const item = this.items[phys];
      if (charOffset < item.end || item.start === item.end) {
        return phys - this.head;
      }
      phys++;
    }
    return Math.max(firstPhys - this.head, phys - 1 - this.head);
  }

  updateMeasuredHeight(key: string, height: number): { delta: number; index: number } {
    const phys = this.keyToPhysical.get(key);
    if (phys === undefined || phys < this.head) return { delta: 0, index: -1 };
    const idx = phys - this.head;
    const item = this.items[phys];
    const rounded = Math.max(1, Math.round(height * 2) / 2);
    const delta = rounded - item.height;
    if (Math.abs(delta) < 0.5) return { delta: 0, index: idx };
    this.measured.set(key, rounded);
    item.height = rounded;
    this.blockSums[Math.floor(idx / BLOCK_SIZE)] += delta;
    this.totalHeight += delta;
    return { delta, index: idx };
  }
}


const NOWRAP_WINDOW_THRESHOLD = 8192;
const NOWRAP_HORIZ_OVERSCAN_CHARS = 1024;
export function sliceNowrapLine(
  line: OutputLine,
  scrollLeft: number,
  viewportWidth: number,
  charWidth: number,
): { text: string; start: number; paddingLeft: number } {
  if (line.text.length <= NOWRAP_WINDOW_THRESHOLD) {
    return { text: line.text, start: 0, paddingLeft: 0 };
  }
  const safeCharWidth = Math.max(4, charWidth);
  const approxStartCol = Math.max(0, Math.floor(scrollLeft / safeCharWidth));
  const approxVisibleCols = Math.ceil(viewportWidth / safeCharWidth);
  // Conservative char window (handles CJK wide chars safely)
  const rawStart = Math.max(
    0,
    Math.floor(approxStartCol * 0.5) - NOWRAP_HORIZ_OVERSCAN_CHARS,
  );
  const start = safeCutForward(line.text, Math.min(rawStart, line.text.length));
  const rawEnd = Math.min(
    line.text.length,
    approxStartCol + approxVisibleCols + NOWRAP_HORIZ_OVERSCAN_CHARS * 2,
  );
  const end = Math.max(start, safeCutBackward(line.text, rawEnd));
  const prefixCols = start > 0 ? estimateVisualCols(line.text, 0, start) : 0;
  return {
    text: line.text.slice(start, end),
    start,
    paddingLeft: Math.round(prefixCols * safeCharWidth),
  };
}
