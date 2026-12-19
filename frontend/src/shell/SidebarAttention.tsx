import { ButtonBase } from "../shared/ui/Controls";
import { useI18n } from "../shared/i18n";
import type { SidebarTreeModel } from "./useSidebarTree";

export function SidebarAttention({ model }: { model: Pick<SidebarTreeModel, "filteredPriorityItems" | "q"> }) {
  const { t } = useI18n();
  const { filteredPriorityItems, q } = model;
  return (
    <div className="sb-attention-list">
      {filteredPriorityItems.map((item) => (
        <ButtonBase key={item.id} className="feed-item" title={`${item.title} — ${item.summary}`} onClick={item.run}>
          <div className="feed-top">
            <span className="feed-title">{item.title}</span>
            <span className="feed-right">
              {item.tag && <span className="feed-tag">{item.tag}</span>}
              <span className={`sdot ${item.dot}`} />
            </span>
          </div>
          <div className="feed-sub">{item.summary}</div>
        </ButtonBase>
      ))}
      {filteredPriorityItems.length === 0 && (
        <div className="sb-empty">
          {q ? t("没有匹配的待办事项", "No matching items") : t("当前没有待处理事项", "All clear")}
        </div>
      )}
    </div>
  );
}
