import { useState, type ReactElement } from "react";
import * as ContextMenu from "@radix-ui/react-context-menu";
import { useI18n } from "../i18n";
import { isPrivacyAlias } from "../lib/privacyAlias";

export function selectedPrivacyAlias(text: string): string {
  const value = text.trim().replace(/[\r\n]/g, "");
  return isPrivacyAlias(value) ? value : "";
}

/** Acts only on an explicitly selected, complete alias; never resolves its original value. */
export function AliasContextMenu({ children, onInspectAlias, onCopySelection, getSelection }: {
  children: ReactElement;
  getSelection?: () => string;
  onCopySelection?: (text: string) => void;
  onInspectAlias?: (alias: string) => void;
}) {
  const { t } = useI18n();
  const [selection, setSelection] = useState("");
  if (!onInspectAlias) return children;
  const alias = selectedPrivacyAlias(selection);
  return (
    <ContextMenu.Root onOpenChange={(open) => {
      setSelection(open ? (getSelection?.() ?? window.getSelection()?.toString() ?? "") : "");
    }}>
      <ContextMenu.Trigger asChild>{children}</ContextMenu.Trigger>
      <ContextMenu.Portal>
        <ContextMenu.Content className="popover-menu radix-popover-surface" collisionPadding={8}>
          {onCopySelection && <ContextMenu.Item className="popover-item" disabled={!selection} onSelect={() => onCopySelection(selection)}>{t("复制选中内容", "Copy selection")}</ContextMenu.Item>}
          <ContextMenu.Item className="popover-item" disabled={!alias} onSelect={() => {
            if (alias) onInspectAlias(alias);
          }}>{t("查看脱敏详情", "View redaction details")}</ContextMenu.Item>
        </ContextMenu.Content>
      </ContextMenu.Portal>
    </ContextMenu.Root>
  );
}
