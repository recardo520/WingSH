import type {
  protocol_SFTPDropBatch, protocol_SFTPDropCommitResult, protocol_SFTPDropItem,
  protocol_SFTPEntry, protocol_SFTPListResult, protocol_SFTPTransferConflict,
  protocol_SFTPTransferEvent, protocol_SFTPTransferSnapshot, protocol_SFTPTransferView,
} from "../desktopContract";
export type { protocol_SFTPTransferFileError as SFTPTransferFileError } from "../desktopContract";

export type SFTPEntry = Omit<protocol_SFTPEntry, "type" | "target_type"> & {
  type: "file" | "dir" | "symlink" | "other";
  target_type?: "file" | "dir" | "broken" | "other";
};
export type SFTPListResult = Omit<protocol_SFTPListResult, "entries"> & { entries: SFTPEntry[] };
export type SFTPTransferConflict = Omit<protocol_SFTPTransferConflict, "kind" | "existing_type"> & {
  kind: "exists" | "non_atomic_overwrite" | "case_collision";
  existing_type?: SFTPEntry["type"];
};

export type SFTPTransferState =
  | "queued"
  | "awaiting_conflict"
  | "running"
  | "canceling"
  | "completed"
  | "skipped"
  | "failed"
  | "canceled";

export type SFTPTransferView = Omit<protocol_SFTPTransferView,
  "direction" | "scope" | "state" | "conflict" | "skipped_entries" | "failed_entries"> & {
  direction: "upload" | "download";
  scope: "file" | "directory";
  state: SFTPTransferState;
  conflict?: SFTPTransferConflict;
  skipped_entries?: NonNullable<protocol_SFTPTransferView["skipped_entries"]>;
  failed_entries?: NonNullable<protocol_SFTPTransferView["failed_entries"]>;
};
export type SFTPDropItem = protocol_SFTPDropItem & { kind: SFTPEntry["type"] };
export type SFTPDropBatch = Omit<protocol_SFTPDropBatch, "items"> & { items: SFTPDropItem[] };
export type SFTPDropCommitResult = Omit<protocol_SFTPDropCommitResult, "transfers" | "errors"> & {
  transfers: SFTPTransferView[];
  errors?: string[];
};
export type SFTPTransferSnapshot = Omit<protocol_SFTPTransferSnapshot, "items"> & { items: SFTPTransferView[] };
export type SFTPTransferEvent = Omit<protocol_SFTPTransferEvent, "transfer"> & { transfer: SFTPTransferView };
