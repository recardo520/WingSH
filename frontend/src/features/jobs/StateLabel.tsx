import { labels, type Job } from "../../api";
import { useLocale } from "../../shared/i18n";
import { jobFeedSummary, jobStatusTone } from "./jobFeedSummary";

export function StateLabel({ job }: { job: Job }) {
  useLocale();
  const tone = jobStatusTone(job);
  return (
    <span className={`state-text ${tone}`}>
      <span className={`sdot ${tone}`} />
      <span>{tone === "verified" ? jobFeedSummary(job) : labels[job.state] ?? job.state}</span>
    </span>
  );
}
