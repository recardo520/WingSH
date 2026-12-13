export type { core_PrivacySummary as PrivacySummary } from "../desktopContract";

export type PrivacyWindow = "session" | "7d" | "30d";

import type { core_PrivacyDashboard, core_PrivacyMappingEntry, core_PrivacyMappingPage } from "../desktopContract";
export type {
  core_PrivacyStatsHealth as PrivacyStatsHealth,
  core_PrivacyMapperHealth as PrivacyMapperHealth,
  core_PrivacyCategoryStat as PrivacyCategoryStat,
  core_PrivacyTrendPoint as PrivacyTrendPoint,
  core_PrivacyHostStat as PrivacyHostStat,
  core_PrivacyChannelStat as PrivacyChannelStat,
  core_PrivacyGuardEvent as PrivacyGuardEvent,
  core_PrivacyAirlockEvent as PrivacyAirlockEvent,
  core_PrivacyMappingReveal as PrivacyMappingReveal,
} from "../desktopContract";
export type PrivacyDashboard = { [K in keyof core_PrivacyDashboard]: NonNullable<core_PrivacyDashboard[K]> };
export type PrivacyMappingEntry = core_PrivacyMappingEntry & { hosts: string[]; host_ids?: string[] };
export type PrivacyMappingPage = Omit<core_PrivacyMappingPage, "items"> & { items: PrivacyMappingEntry[] };
