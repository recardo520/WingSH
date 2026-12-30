import { lazyView } from "../../shared/patterns/lazyView";
import "./kube.css";

export { KubeConnection } from "./KubeConnection";
export const KubeDetail = lazyView(() => import("./KubeDetail").then(m => m.KubeDetail));
export const KubeSheet = lazyView(() => import("./KubeSheet").then(m => m.KubeSheet));
