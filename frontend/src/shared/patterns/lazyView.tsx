import { useEffect, useState, type ComponentType } from "react";
import { useI18n } from "../i18n";
import { Button } from "../ui/Controls";
import { Modal } from "./Modal";

type ViewOptions = { visible?: boolean; close?: () => void };

export function lazyView<Props extends object>(load: () => Promise<ComponentType<Props>>) {
  // Reopening a sheet or mounting another session should render synchronously once loaded.
  let loaded: ComponentType<Props> | undefined;
  return function DeferredView(props: Props & ViewOptions) {
    const { t } = useI18n();
    const [View, setView] = useState(() => loaded);
    const [failed, setFailed] = useState(false);
    useEffect(() => {
      if (View || failed) return;
      let disposed = false;
      load().then(component => {
        loaded = component;
        if (!disposed) setView(() => component);
      }, error => {
        console.error("Failed to load view", error);
        if (!disposed) setFailed(true);
      });
      return () => { disposed = true; };
    }, [View, failed]);

    if (View) return <View {...props} />;
    if (props.visible === false) return null;
    if (failed) {
      const message = t("界面加载失败", "Could not load this view");
      const action = <Button size="sm" onClick={() => setFailed(false)}>{t("重试", "Retry")}</Button>;
      return props.close
        ? <Modal title={message} size="sm" close={props.close}>{action}</Modal>
        : <div className="global-alert error" role="alert">{message}{action}</div>;
    }
    return (
      <div className={props.close ? "sr-only" : "empty-state"} role="status">
        {t("正在加载…", "Loading…")}
      </div>
    );
  };
}
