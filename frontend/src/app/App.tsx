import { AppShell } from "../shell/AppShell";
import { CoreProvider } from "./state/coreStore";
import { ApprovalQueueProvider } from "./state/approvalQueue";
import { TabsProvider } from "./state/tabsStore";

export function App() {
  return (
    <CoreProvider>
      <ApprovalQueueProvider>
        <TabsProvider>
          <AppShell />
        </TabsProvider>
      </ApprovalQueueProvider>
    </CoreProvider>
  );
}
