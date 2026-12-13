import * as TabsPrimitive from "@radix-ui/react-tabs";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";

export const viewTabs = [
  { id: "output", label: "输出", labelEn: "Output", icon: "terminal" },
  { id: "script", label: "脚本", labelEn: "Script", icon: "file" },
  { id: "info", label: "执行信息", labelEn: "Job info", icon: "info" },
] as const;

export type ViewTab = (typeof viewTabs)[number]["id"];

export function ViewTabs({
  value,
  onChange,
}: {
  value: ViewTab;
  onChange: (value: ViewTab) => void;
}) {
  const { t } = useI18n();
  return (
    <TabsPrimitive.Root
      value={value}
      onValueChange={(next) => onChange(next as ViewTab)}
      activationMode="automatic"
    >
      <TabsPrimitive.List className="sub-tabs" aria-label={t("执行详情", "Job details")}>
        {viewTabs.map((tab) => (
          <TabsPrimitive.Trigger
            key={tab.id}
            value={tab.id}
            id={`tab-${tab.id}`}
            className="sub-tab"
            aria-controls={`panel-${tab.id}`}
          >
            <Icon name={tab.icon} className="sm" />
            <span>{t(tab.label, tab.labelEn)}</span>
          </TabsPrimitive.Trigger>
        ))}
      </TabsPrimitive.List>
    </TabsPrimitive.Root>
  );
}
