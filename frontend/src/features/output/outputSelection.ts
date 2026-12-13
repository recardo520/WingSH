import type { OutputBuffer } from "./outputBuffer";
function getRowElement(node: Node | null): HTMLElement | null {
  let cur: Node | null = node;
  while (cur) {
    if (cur instanceof HTMLElement && cur.dataset.lineId !== undefined) {
      return cur;
    }
    cur = cur.parentNode;
  }
  return null;
}

function getOffsetInRow(row: HTMLElement, targetNode: Node, targetOffset: number): number {
  if (targetNode === row) {
    if (targetOffset === 0) return 0;
    return (row.textContent ?? "").length;
  }
  let offset = 0;
  const walker = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
  let node = walker.nextNode();
  while (node) {
    if (node === targetNode) {
      return offset + targetOffset;
    }
    offset += node.textContent?.length ?? 0;
    node = walker.nextNode();
  }
  return offset;
}

export function extractSelectionText(
  buffer: OutputBuffer,
  range: Range,
): string | null {
  const startRow = getRowElement(range.startContainer);
  const endRow = getRowElement(range.endContainer);
  if (!startRow || !endRow) return null;

  const startLineId = Number(startRow.dataset.lineId);
  const endLineId = Number(endRow.dataset.lineId);
  const startBase = Number(startRow.dataset.start ?? 0);
  const endBase = Number(endRow.dataset.start ?? 0);
  if (!Number.isFinite(startLineId) || !Number.isFinite(endLineId)) return null;

  const startLocal = getOffsetInRow(
    startRow,
    range.startContainer,
    range.startOffset,
  );
  const endLocal = getOffsetInRow(endRow, range.endContainer, range.endOffset);
  return buffer.sliceRange(
    startLineId,
    startBase + startLocal,
    endLineId,
    endBase + endLocal,
  );
}
