import { connectionLabel } from "../../api";
import { useLocale } from "../../shared/i18n";

export function ConnectionStateLabel({ state = "closed" }: { state?: string }) {
  useLocale();
  return (
    <span className={`state-text ${state}`}>
      <span className={`sdot ${state}`} />
      <span>{connectionLabel(state)}</span>
    </span>
  );
}
