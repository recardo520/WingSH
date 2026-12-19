import { Button, IconButton } from "../ui/Controls";
import { createContext, useContext, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Icon } from "../ui/Icon";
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
  fadeOnClose = false,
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
  fadeOnClose?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const banner = useContext(ModalBannerContext);
  const { t } = useI18n();

  // Only animate explicit dismissal. A parent can still remove an expired or
  // completed request immediately, without waiting for an animation.
  function dismiss() {
    if (busy) return;
    const dialog = ref.current;
    if (!fadeOnClose || !dialog || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      close();
      return;
    }
    if (dialog.inert) return;
    dialog.inert = true;
    const fade = dialog.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 140, fill: "forwards" });
    fade.onfinish = () => {
      if (dialog.isConnected) close();
    };
  }

  return (
    <Dialog.Root
      open
      onOpenChange={(next) => {
        if (!next) dismiss();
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
              dismiss();
            }
          }}
          onEscapeKeyDown={(e) => {
            e.preventDefault();
            if (e.isComposing || e.keyCode === 229) return;
            dismiss();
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
              <IconButton
                aria-label={t("关闭窗口", "Close dialog")}
                disabled={busy}
                onClick={dismiss}
              >
                <Icon name="close" />
              </IconButton>
            </div>
          </div>
          {!hideBanner && banner}
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function useEditorConfirmation<Action extends string>() {
  const [confirm, setConfirm] = useState<Action | null>(null);
  const returnFocus = useRef<HTMLElement | null>(null);

  function ask(action: Action) {
    returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setConfirm(action);
  }

  useLayoutEffect(() => {
    if (!confirm && returnFocus.current) {
      returnFocus.current.focus({ preventScroll: true });
      returnFocus.current = null;
    }
  }, [confirm]);

  return { confirm, ask, cancel: () => setConfirm(null) };
}

export function EditorConfirmation({
  title, detail, action, cancelLabel, busy, disabled, onCancel, onConfirm,
}: {
  title: string;
  detail: string;
  action: string;
  cancelLabel: string;
  busy: boolean;
  disabled?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const { t } = useI18n();
  const titleId = useId();
  const detailId = useId();
  const cancelButton = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => { cancelButton.current?.focus(); }, []);

  return (
    <div className="editor-scrim">
      <section className="editor-confirm" role="alertdialog" aria-modal="true"
        aria-labelledby={titleId} aria-describedby={detailId}>
        <h3 id={titleId}>{title}</h3>
        <p id={detailId}>{detail}</p>
        <div className="editor-confirm-actions">
          <Button ref={cancelButton} disabled={busy} onClick={onCancel}>
            {cancelLabel}
          </Button>
          <Button variant="danger" loading={busy} disabled={disabled} onClick={onConfirm}>
            {busy ? t("处理中…", "Working…") : action}
          </Button>
        </div>
      </section>
    </div>
  );
}
