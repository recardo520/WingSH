export const MAX_OUTPUT_CHARS = 1_000_000;
export const WRAP_CHUNK_CHARS = 2048;

export function isHighSurrogate(code: number): boolean {
  return code >= 0xd800 && code <= 0xdbff;
}

export function isLowSurrogate(code: number): boolean {
  return code >= 0xdc00 && code <= 0xdfff;
}

/**
 * Adjusts a slice start index forward so it never splits a UTF-16 surrogate pair.
 */
export function safeCutForward(text: string, index: number): number {
  if (index <= 0) return 0;
  if (index >= text.length) return text.length;
  if (
    isLowSurrogate(text.charCodeAt(index)) &&
    isHighSurrogate(text.charCodeAt(index - 1))
  ) {
    return index + 1;
  }
  return index;
}

/**
 * Adjusts a slice end index backward so it never splits a UTF-16 surrogate pair.
 */
export function safeCutBackward(text: string, index: number): number {
  if (index <= 0) return 0;
  if (index >= text.length) return text.length;
  if (
    isLowSurrogate(text.charCodeAt(index)) &&
    isHighSurrogate(text.charCodeAt(index - 1))
  ) {
    return index - 1;
  }
  return index;
}

/**
 * Estimates monospace visual columns for a text slice (handles tabs, CJK/wide chars, and surrogate pairs).
 */
export function estimateVisualCols(
  text: string,
  start = 0,
  end = text.length,
): number {
  let cols = 0;
  for (let i = start; i < end; i++) {
    const code = text.charCodeAt(i);
    if (code === 9) {
      // Tab expands to next 4-column stop
      cols += 4 - (cols % 4);
    } else if (code === 13) {
      // CR has zero advance width
      continue;
    } else if (isHighSurrogate(code)) {
      cols += 2;
      if (i + 1 < end && isLowSurrogate(text.charCodeAt(i + 1))) i++;
    } else if (
      code >= 0x2e80 ||
      (code >= 0x1100 && code <= 0x11ff) ||
      (code >= 0x2329 && code <= 0x232a)
    ) {
      cols += 2;
    } else {
      cols += 1;
    }
  }
  return cols;
}

/**
 * Computes surrogate-safe chunk start/end boundaries for a long logical line.
 * Returns null for normal lines (<= WRAP_CHUNK_CHARS).
 */
export function buildChunkOffsets(text: string): number[] | null {
  if (text.length <= WRAP_CHUNK_CHARS) return null;
  const offsets: number[] = [0];
  let pos = 0;
  while (pos < text.length) {
    let next = pos + WRAP_CHUNK_CHARS;
    if (next >= text.length) {
      offsets.push(text.length);
      break;
    }
    next = safeCutBackward(text, next);
    if (next <= pos) {
      next = safeCutForward(text, pos + 1);
    }
    offsets.push(next);
    pos = next;
  }
  return offsets;
}

export interface OutputLine {
  readonly id: number;
  text: string;
  newline: boolean;
  visualCols: number;
  chunks: number[] | null;
}

export interface AppendResult {
  appendedChars: number;
  evictedLineIds: number[];
  trimmedFirstLineId: number | null;
  trimmedFirstLineChars: number;
  modifiedOpenLineId: number | null;
  addedLineCount: number;
  truncated: boolean;
}

/**
 * Incremental, bounded output buffer retaining the most recent `maxChars` UTF-16 code units.
 * - O(new chunk length) append without rescanning or concatenating full history.
 * - Amortized O(1) head eviction via head pointer + periodic compaction.
 * - Strictly preserves Unicode surrogate pairs when trimming or chunking.
 */
export class OutputBuffer {
  readonly maxChars: number;
  private lines: OutputLine[] = [];
  private head = 0;
  private nextId = 1;
  private _totalChars = 0;
  private _truncated = false;
  private _version = 0;
  private _maxLineCols = 0;

  constructor(maxChars = MAX_OUTPUT_CHARS) {
    this.maxChars = maxChars;
  }

  get version(): number {
    return this._version;
  }

  get totalChars(): number {
    return this._totalChars;
  }

  get truncated(): boolean {
    return this._truncated;
  }

  get lineCount(): number {
    return this.lines.length - this.head;
  }

  get firstLineId(): number {
    return this.lineCount > 0 ? this.lines[this.head].id : 0;
  }

  get maxLineCols(): number {
    return this._maxLineCols;
  }

  get isEmpty(): boolean {
    return this.lineCount === 0;
  }

  getLine(index: number): OutputLine | undefined {
    const physical = this.head + index;
    if (physical < this.head || physical >= this.lines.length) return undefined;
    return this.lines[physical];
  }

  /**
   * Binary-searches live lines by monotonically increasing `line.id`.
   * Returns logical index (0..lineCount-1) or -1 if evicted/not found.
   */
  findLineIndexById(id: number): number {
    let lo = 0;
    let hi = this.lineCount - 1;
    while (lo <= hi) {
      const mid = (lo + hi) >>> 1;
      const midId = this.lines[this.head + mid].id;
      if (midId === id) return mid;
      if (midId < id) lo = mid + 1;
      else hi = mid - 1;
    }
    return -1;
  }

  clear(): void {
    this.lines = [];
    this.head = 0;
    this._totalChars = 0;
    this._truncated = false;
    this._maxLineCols = 0;
    this._version++;
  }

  append(rawText: string): AppendResult {
    const result: AppendResult = {
      appendedChars: 0,
      evictedLineIds: [],
      trimmedFirstLineId: null,
      trimmedFirstLineChars: 0,
      modifiedOpenLineId: null,
      addedLineCount: 0,
      truncated: this._truncated,
    };
    if (!rawText) return result;

    let input = rawText;
    // If a single incoming chunk alone exceeds maxChars, pre-trim safely from head.
    if (input.length > this.maxChars) {
      const cut = safeCutForward(input, input.length - this.maxChars);
      input = input.slice(cut);
      this._truncated = true;
      // All existing lines will be evicted anyway; clear them upfront.
      for (let i = this.head; i < this.lines.length; i++) {
        result.evictedLineIds.push(this.lines[i].id);
      }
      this.lines = [];
      this.head = 0;
      this._totalChars = 0;
      this._maxLineCols = 0;
    }

    result.appendedChars = input.length;

    // Scan only the newly arrived chunk for '\n'
    let pos = 0;
    while (pos < input.length) {
      const nl = input.indexOf("\n", pos);
      const hasNewline = nl !== -1;
      const piece = hasNewline ? input.slice(pos, nl) : input.slice(pos);
      pos = hasNewline ? nl + 1 : input.length;

      const last =
        this.lineCount > 0 ? this.lines[this.lines.length - 1] : undefined;
      if (last && !last.newline) {
        if (piece.length > 0) {
          last.text += piece;
          last.visualCols = estimateVisualCols(last.text);
          last.chunks = buildChunkOffsets(last.text);
          if (last.visualCols > this._maxLineCols) {
            this._maxLineCols = last.visualCols;
          }
          this._totalChars += piece.length;
        }
        if (hasNewline) {
          last.newline = true;
          this._totalChars += 1;
        }
        result.modifiedOpenLineId = last.id;
      } else {
        const visualCols = estimateVisualCols(piece);
        const line: OutputLine = {
          id: this.nextId++,
          text: piece,
          newline: hasNewline,
          visualCols,
          chunks: buildChunkOffsets(piece),
        };
        this.lines.push(line);
        if (visualCols > this._maxLineCols) {
          this._maxLineCols = visualCols;
        }
        this._totalChars += piece.length + (hasNewline ? 1 : 0);
        result.addedLineCount++;
      }
    }

    // Evict from head while exceeding maxChars
    let recomputeMaxCols = false;
    while (this._totalChars > this.maxChars && this.lineCount > 0) {
      this._truncated = true;
      const first = this.lines[this.head];
      const firstLen = first.text.length + (first.newline ? 1 : 0);
      const excess = this._totalChars - this.maxChars;

      if (firstLen <= excess) {
        if (first.visualCols >= this._maxLineCols) recomputeMaxCols = true;
        result.evictedLineIds.push(first.id);
        this.head++;
        this._totalChars -= firstLen;
      } else {
        // Trim head of this single very long line, preserving surrogate pairs
        const cut = safeCutForward(first.text, excess);
        if (cut >= first.text.length) {
          // Edge case: advancing past surrogate pair consumed entire text
          if (first.newline) {
            // Only the newline remains — drop the whole line to keep <= maxChars
            if (first.visualCols >= this._maxLineCols) recomputeMaxCols = true;
            result.evictedLineIds.push(first.id);
            this.head++;
            this._totalChars -= firstLen;
          } else {
            if (first.visualCols >= this._maxLineCols) recomputeMaxCols = true;
            result.evictedLineIds.push(first.id);
            this.head++;
            this._totalChars -= firstLen;
          }
        } else {
          if (first.visualCols >= this._maxLineCols) recomputeMaxCols = true;
          first.text = first.text.slice(cut);
          first.visualCols = estimateVisualCols(first.text);
          first.chunks = buildChunkOffsets(first.text);
          this._totalChars -= cut;
          result.trimmedFirstLineId = first.id;
          result.trimmedFirstLineChars = cut;
        }
        break;
      }
    }

    // Periodic compaction to keep backing array bounded
    if (this.head >= 4096 && this.head * 2 >= this.lines.length) {
      this.lines = this.lines.slice(this.head);
      this.head = 0;
    }

    if (recomputeMaxCols) {
      let maxCols = 0;
      for (let i = this.head; i < this.lines.length; i++) {
        if (this.lines[i].visualCols > maxCols) {
          maxCols = this.lines[i].visualCols;
        }
      }
      this._maxLineCols = maxCols;
    }

    result.truncated = this._truncated;
    this._version++;
    return result;
  }

  /**
   * Materializes the full retained window string (for toolbar "Copy Output" only).
   */
  getFullText(): string {
    if (this.lineCount === 0) return "";
    const parts = new Array<string>(this.lineCount);
    for (let i = 0; i < this.lineCount; i++) {
      const line = this.lines[this.head + i];
      parts[i] = line.newline ? `${line.text}\n` : line.text;
    }
    return parts.join("");
  }

  /**
   * Extracts exact original text between two (lineId, charOffset) coordinates without
   * inserting any synthetic chunk newlines.
   */
  sliceRange(
    startLineId: number,
    startOffset: number,
    endLineId: number,
    endOffset: number,
  ): string | null {
    let sIdx = this.findLineIndexById(startLineId);
    let eIdx = this.findLineIndexById(endLineId);
    if (sIdx === -1 || eIdx === -1) return null;

    let sOff = startOffset;
    let eOff = endOffset;
    if (sIdx > eIdx || (sIdx === eIdx && sOff > eOff)) {
      [sIdx, eIdx] = [eIdx, sIdx];
      [sOff, eOff] = [eOff, sOff];
    }

    if (sIdx === eIdx) {
      const line = this.lines[this.head + sIdx];
      const clampedStart = Math.max(0, Math.min(sOff, line.text.length));
      const clampedEnd = Math.max(clampedStart, Math.min(eOff, line.text.length));
      return line.text.slice(clampedStart, clampedEnd);
    }

    const parts: string[] = [];
    const first = this.lines[this.head + sIdx];
    const clampedStart = Math.max(0, Math.min(sOff, first.text.length));
    parts.push(
      first.text.slice(clampedStart) + (first.newline ? "\n" : ""),
    );

    for (let i = sIdx + 1; i < eIdx; i++) {
      const mid = this.lines[this.head + i];
      parts.push(mid.newline ? `${mid.text}\n` : mid.text);
    }

    const last = this.lines[this.head + eIdx];
    const clampedEnd = Math.max(0, Math.min(eOff, last.text.length));
    parts.push(last.text.slice(0, clampedEnd));

    return parts.join("");
  }
}
