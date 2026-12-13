import { Events } from "@wailsio/runtime";
import { adaptSFTPDrop, adaptSFTPTransfer } from "./adapters";
import type { core_DesktopChanges, protocol_SFTPDropBatch, protocol_SFTPTransferEvent } from "./desktopContract";
import type { SFTPDropBatch, SFTPTransferEvent } from "./types/sftp";

// Runtime versions and isolated fixtures wrap single event arguments differently.
function payload<T>(event: unknown): T | undefined {
  const raw = event && typeof event === "object" && "data" in event ? event.data : event;
  return (Array.isArray(raw) ? raw[0] : raw) as T | undefined;
}

export function subscribeCoreChanges(
  listener: (change?: core_DesktopChanges) => void,
  checkpoint: (seq: number) => void,
): () => void {
  const unsubscribe = Events.On("wingsh:changed", (event: unknown) => {
    const change = payload<core_DesktopChanges>(event);
    // Legacy notifications carry no payload. Never treat them as an empty delta.
    if (!change?.domains || !Number.isSafeInteger(change.seq) || change.seq < 1) listener();
    else listener(change);
  });
  const stopCheckpoints = Events.On("wingsh:checkpoint", (event: unknown) => {
    const seq = payload<number>(event);
    if (typeof seq === "number" && Number.isSafeInteger(seq) && seq >= 0) checkpoint(seq);
  });
  return () => { unsubscribe(); stopCheckpoints(); };
}

export function subscribeSFTPDrops(listener: (batch: SFTPDropBatch) => void): () => void {
  return Events.On("wingsh:sftp:dropped", (event: unknown) => {
    const batch = payload<protocol_SFTPDropBatch>(event);
    if (batch?.drop_id) listener(adaptSFTPDrop(batch));
  });
}

export function subscribeSFTPTransfers(listener: (event: SFTPTransferEvent) => void): () => void {
  return Events.On("wingsh:sftp:transfer", (event: unknown) => {
    const change = payload<protocol_SFTPTransferEvent>(event);
    if (change?.transfer) listener({ ...change, transfer: adaptSFTPTransfer(change.transfer) });
  });
}

export function subscribeUpdateProgress(listener: (bytes: number) => void): () => void {
  return Events.On("wingsh:update:progress", (event: unknown) => {
    const bytes = payload<number>(event);
    if (typeof bytes === "number" && Number.isSafeInteger(bytes) && bytes >= 0) listener(bytes);
  });
}
