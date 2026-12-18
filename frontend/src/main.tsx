import React from "react";
import { createRoot } from "react-dom/client";
import { applyTheme } from "./shared/theme/applyTheme";
import { usePreferencesStore } from "./app/state/stores/preferencesStore";
import { App } from "./app/App";
import "./shared/styles/tokens.css";
import "./shared/styles/base.css";
import "./shell/shell.css";
import "./features/terminal/terminal.css";
import "./shared/styles/dialog.css";
import "./features/settings/settings.css";
import "./features/hosts/connection-details.css";
import "./features/jobs/approval.css";
import "./shared/styles/tab-pages.css";
import "./features/hosts/library.css";
import "./features/jobs/history.css";
import "./shell/command-palette.css";
import "./shared/styles/popovers.css";
import "./features/hosts/operations.css";
import "./shared/styles/operations.css";
import "./features/hosts/host-form.css";
import "./features/files/backups.css";
import "./features/privacy/privacy.css";
import "./features/sftp/sftp.css";

applyTheme(usePreferencesStore.getState());

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
