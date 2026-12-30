import { lazyView } from "../../shared/patterns/lazyView";
import "./terminal.css";

export const TerminalHistoryTab = lazyView(() => import("./TerminalHistoryTab").then(m => m.TerminalHistoryTab));
export { MAX_QUEUED_WRITE_BYTES, clamp, utf8Encoder } from "./terminalUtils";
export { useTerminalTheme } from "./useTerminalTheme";
export { TerminalInputHandoff } from "./TerminalInputHandoff";
export { TerminalTab } from "./TerminalTab";
