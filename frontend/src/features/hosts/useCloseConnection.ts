import { useCallback } from "react";
import { desktopCall } from "../../api";
import { useCoreActions } from "../../app/state/coreStore";

export function useCloseConnection() {
  const { action } = useCoreActions();
  return useCallback((id: string) =>
    action("conn:" + id, () => desktopCall("CloseConnection", id)), [action]);
}
