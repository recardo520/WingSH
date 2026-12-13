import type { protocol_TerminalHistoryPage } from "../desktopContract";

export type {
  protocol_TerminalView as TerminalView,
  protocol_TerminalRead as TerminalRead,
  protocol_TerminalScreen as TerminalScreen,
  protocol_TerminalPage as TerminalPage,
  protocol_TerminalEvent as TerminalEvent,
  protocol_TerminalAttachRequestItem as TerminalAttachRequestItem,
  protocol_TerminalAttachResult as TerminalAttachResult,
  protocol_TerminalSession as TerminalSession,
} from "../desktopContract";

export type TerminalHistoryPage = protocol_TerminalHistoryPage & {
  events: NonNullable<protocol_TerminalHistoryPage["events"]>;
};
