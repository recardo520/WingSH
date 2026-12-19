import "./shared/styles/index.css";
import React from "react";
import { createRoot } from "react-dom/client";
import { applyTheme } from "./shared/theme/applyTheme";
import { usePreferencesStore } from "./app/state/stores/preferencesStore";
import { App } from "./app/App";

applyTheme(usePreferencesStore.getState());

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
