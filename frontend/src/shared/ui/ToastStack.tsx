import type { CSSProperties } from "react";
import * as ToastPrimitive from "@radix-ui/react-toast";
import { renderMessage, useI18n, type DisplayMessage } from "../i18n";

export interface ToastEntry {
  id: number;
  durationMs: number;
  message: DisplayMessage;
  tone: "ok" | "warn" | "error";
}

export function ToastStack({ items }: { items: ToastEntry[] }) {
  const { t, locale } = useI18n();
  return (
    <ToastPrimitive.Provider duration={60_000} swipeDirection="right">
      {items.map((t) => (
        <ToastPrimitive.Root
          key={t.id}
          open
          className={`toast-item ${t.tone}`}
          style={{ "--toast-duration": `${t.durationMs}ms` } as CSSProperties}
          type="background"
        >
          <span className="toast-dot" aria-hidden="true" />
          <ToastPrimitive.Description asChild>
            <span role={t.tone === "error" ? "alert" : undefined}>{renderMessage(t.message, locale)}</span>
          </ToastPrimitive.Description>
        </ToastPrimitive.Root>
      ))}
      <ToastPrimitive.Viewport
        className="toast-stack"
        aria-live="polite"
        label={t("系统提示", "Notifications")}
      />
    </ToastPrimitive.Provider>
  );
}
