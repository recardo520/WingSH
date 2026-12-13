import type { core_OutputSearchPage } from "../desktopContract";
export type {
  protocol_FileApply as FileApply,
  protocol_Job as Job,
  core_Details as Detail,
  protocol_OutputLogPolicy as OutputLogPolicy,
  protocol_OutputLogStatus as OutputLogStatus,
  protocol_OutputPage as Output,
  core_OutputSearchMatch as OutputSearchMatch,
} from "../desktopContract";
export type OutputSearchPage = core_OutputSearchPage & { matches: NonNullable<core_OutputSearchPage["matches"]> };
