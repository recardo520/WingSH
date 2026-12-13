import { AppShell } from "../shell/AppShell";
import { CoreProvider } from "./state/coreStore";
import { TabsProvider } from "./state/tabsStore";

export function App() {
  return (
    <CoreProvider>
      <TabsProvider>
        <AppShell />
      </TabsProvider>
    </CoreProvider>
  );
}
