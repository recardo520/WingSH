import { lazyView } from "../../shared/patterns/lazyView";
import "./settings.css";

export const SettingsSheet = lazyView(() => import("./SettingsSheet").then(m => m.SettingsSheet));
export const DiagnosticsPanel = lazyView(() => import("./DiagnosticsPanel").then(m => m.DiagnosticsPanel));
