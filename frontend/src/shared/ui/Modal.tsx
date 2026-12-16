import { createContext, useContext, useRef, type ReactNode } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Icon } from "./Icon";
import { useI18n } from "../i18n";

export const OPEN_MODAL_SELECTOR = '[role="dialog"][aria-modal="true"]';

export function hasOpenModal(): boolean {
  return Boolean(document.querySelector(OPEN_MODAL_SELECTOR));
}

export const ModalBannerContext = createContext<ReactNode>(null);

export function Modal({
  title,
  titleBadge,
  headerActions,
  children,
  close,
  busy = false,
  size = "md",
  className = "",
  hideBanner = false,
}: {
  title: string;
  titleBadge?: ReactNode;
  headerActions?: ReactNode;
  children: ReactNode;
  close: () => void;
  busy?: boolean;
  size?: "sm" | "md" | "lg";
  className?: string;
  hideBanner?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const banner = useContext(ModalBannerContext);
  const { t } = useI18n();

  return (
    <Dialog.Root
      open
      onOpenChange={(next) => {
        if (!next && !busy) close();
      }}
    >
      <Dialog.Portal container={typeof document !== "undefined" ? document.body : undefined}>
        <Dialog.Overlay className="dialog-backdrop" />
        <Dialog.Content
          ref={ref}
          aria-modal="true"
          aria-label={title}
          aria-describedby={undefined}
          className={`dialog-surface sheet-${size} ${className}`.trim()}
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            const dialog = ref.current;
            // Focus priority: explicit [autofocus] element, then the first enabled
            // text/password/number input, then the dialog container.
            const focusTarget =
              dialog?.querySelector<HTMLElement>("[autofocus]") ??
              dialog?.querySelector<HTMLInputElement>(
                'input:not([type="checkbox"]):not([type="radio"]):not([disabled])',
              ) ??
              dialog;
            focusTarget?.focus();
          }}
          onPointerDownOutside={(e) => {
            e.preventDefault();
          }}
          onInteractOutside={(e) => {
            e.preventDefault();
          }}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) {
              if (e.key === "Escape") e.preventDefault();
              e.stopPropagation();
              return;
            }
            if (e.key === "Escape") {
              e.stopPropagation();
              // Radix handles Escape during document capture, before this bubbling event.
              if (e.defaultPrevented) return;
              e.preventDefault();
              if (!busy) close();
            }
          }}
          onEscapeKeyDown={(e) => {
            e.preventDefault();
            if (e.isComposing || e.keyCode === 229) return;
            if (!busy) close();
          }}
        >
          <div className="dialog-head">
            <div className="dialog-head-title">
              <Dialog.Title asChild>
                <h2>{title}</h2>
              </Dialog.Title>
              {titleBadge}
            </div>
            <div className="dialog-head-actions">
              {headerActions}
              <button
                type="button"
                className="tb-icon"
                aria-label={t("关闭窗口", "Close dialog")}
                disabled={busy}
                onClick={close}
              >
                <Icon name="close" />
              </button>
            </div>
          </div>
          {!hideBanner && banner}
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
