import { Button } from "../../shared/ui/Controls";
import { Component, type ErrorInfo, type ReactNode } from "react";
import { tr, useI18n } from "../../shared/i18n";
import { EmptyState } from "../../shared/patterns/EmptyState";

function HistoryErrorFallback({
  visible,
  onReload,
}: {
  visible: boolean;
  onReload: () => void;
}) {
  const { t } = useI18n();
  return (
    <section
      className="history-page"
      hidden={!visible}
      aria-label={t("任务与回放", "Jobs & replay")}
    >
      <EmptyState
        icon="clock"
        title={t("历史记录显示异常", "History view failed to load")}
        action={
          <Button size="sm" onClick={onReload}>
            {t("重新加载历史", "Reload history")}
          </Button>
        }
      >
        {t(
          "历史页未能显示。可以重新加载，或切换到主机与会话继续操作。",
          "The history page could not be displayed. Reload it, or switch to hosts and sessions to continue.",
        )}
      </EmptyState>
    </section>
  );
}

// Keep a failed history render from unmounting live sessions and the app shell.
export class HistoryErrorBoundary extends Component<
  { children: ReactNode; visible: boolean },
  { failed: boolean }
> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    // Component names aid diagnosis without logging task scripts or output.
    console.error(tr("历史页渲染失败", "Failed to render history page"), error.name, info.componentStack);
  }

  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <HistoryErrorFallback
        visible={this.props.visible}
        onReload={() => this.setState({ failed: false })}
      />
    );
  }
}
