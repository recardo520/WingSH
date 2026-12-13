import { labels } from "../../api";
import { useLocale } from "../../shared/i18n";

export function StateLabel({ state }: { state: string }) {
  useLocale();
  return (
    <span className={`state-text ${state}`}>
      <span className={`sdot ${state}`} />
      <span>{labels[state] ?? state}</span>
    </span>
  );
}
