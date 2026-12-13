export const utf8Encoder = new TextEncoder();

export const MAX_WRITE_CHUNK_BYTES = 32 * 1024;
export const MAX_QUEUED_WRITE_BYTES = 256 * 1024;
export const MAX_READ_RETRIES = 5;

// Cap in-memory raw output buffered while a terminal tab is hidden.
// Staying below this limit defers xterm writes until the tab becomes visible;
// exceeding it spills one coalesced batch into xterm's bounded scrollback
// buffer, keeping JS memory bounded and local scrollback intact.
export const MAX_HIDDEN_BUFFER_BYTES = 512 * 1024;
export const MAX_HIDDEN_BUFFER_EVENTS = 4096;

export type PendingTerminalChunk =
  | { kind: "data"; bytes: Uint8Array }
  | { kind: "resize"; columns: number; rows: number };

export interface SizeSyncGate {
  blocked: boolean;
  deferred: { pending: boolean; force: boolean };
}

export function clamp(value: number, min: number, max: number) {
  return Math.max(min, Math.min(max, value));
}

export function splitUtf8Chunks(bytes: Uint8Array): Uint8Array[] {
  if (bytes.length <= MAX_WRITE_CHUNK_BYTES) return [bytes];
  const chunks: Uint8Array[] = [];
  let offset = 0;
  while (offset < bytes.length) {
    let end = Math.min(offset + MAX_WRITE_CHUNK_BYTES, bytes.length);
    if (end < bytes.length) {
      let back = end;
      while (back > offset && (bytes[back] & 0xc0) === 0x80) back--;
      if (back > offset) end = back;
    }
    chunks.push(bytes.subarray(offset, end));
    offset = end;
  }
  return chunks;
}

export function mergeByteChunks(chunks: Uint8Array[]): Uint8Array {
  if (chunks.length === 1) return chunks[0];
  let total = 0;
  for (const chunk of chunks) total += chunk.length;
  const out = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    out.set(chunk, offset);
    offset += chunk.length;
  }
  return out;
}

export function isNonRetryableReadError(code?: string) {
  return (
    code === "NOT_FOUND" ||
    code === "PERMISSION_DENIED" ||
    code === "INVALID_ARGUMENT"
  );
}
