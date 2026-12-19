import type { ComponentPropsWithRef } from "react";

function classes(...names: (string | undefined | false)[]) {
  return names.filter(Boolean).join(" ");
}

type NativeButton = ComponentPropsWithRef<"button"> & { loading?: boolean };

// Tabs, list rows and other custom surfaces need native button semantics without action-button chrome.
export function ButtonBase({
  type = "button", loading, disabled, "aria-busy": busy, ...props
}: NativeButton) {
  return <button {...props} type={type} disabled={disabled || loading} aria-busy={loading || busy} />;
}

type ButtonProps = NativeButton & {
  variant?: "primary" | "secondary" | "danger" | "warn" | "plain" | "plain-danger";
  size?: "xs" | "sm" | "md";
};

export function Button({ variant = "secondary", size = "md", className, ...props }: ButtonProps) {
  const appearance = variant === "plain-danger" ? "plain danger" : variant !== "secondary" && variant;
  return <ButtonBase {...props} className={classes("btn", size !== "md" && size, appearance, className)} />;
}

export function IconButton({ className, tone, ...props }: NativeButton & { tone?: "danger" }) {
  return <ButtonBase className={classes("tb-icon", tone, className)} {...props} />;
}

export function LinkButton({
  tone, className, ...props
}: NativeButton & { tone?: "subtle" | "warn" | "danger" }) {
  return <ButtonBase className={classes("link-btn", tone, className)} {...props} />;
}

export function Segment({ role, tabIndex, ...props }: NativeButton) {
  if (role === "radio" || role === "tab") {
    const active = role === "radio" ? props["aria-checked"] : props["aria-selected"];
    tabIndex = active === true || active === "true" ? 0 : -1;
  }
  return <ButtonBase role={role} tabIndex={tabIndex} {...props} />;
}

export function SegmentedControl({
  role = "group", className, compact, onKeyDown, ...props
}: ComponentPropsWithRef<"div"> & { compact?: boolean }) {
  return (
    <div {...props} role={role} className={classes("seg", compact && "compact", className)} onKeyDown={event => {
      onKeyDown?.(event);
      if (event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey) return;
      if (role !== "radiogroup" && role !== "tablist") return;
      const options = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>(
        role === "radiogroup" ? 'button[role="radio"]:enabled' : 'button[role="tab"]:enabled',
      ));
      const index = options.findIndex(button => button === event.target);
      if (index < 0) return;
      let next: number;
      switch (event.key) {
        case "ArrowLeft": case "ArrowUp": next = (index + options.length - 1) % options.length; break;
        case "ArrowRight": case "ArrowDown": next = (index + 1) % options.length; break;
        case "Home": next = 0; break;
        case "End": next = options.length - 1; break;
        default: return;
      }
      event.preventDefault();
      event.stopPropagation();
      options[next].focus();
      if (index !== next) options[next].click();
    }} />
  );
}

type NativeInput = ComponentPropsWithRef<"input">;

export function Checkbox({ className, asSwitch, ...props }: Omit<NativeInput, "type"> & { asSwitch?: boolean }) {
  return <input {...props} type="checkbox" className={classes(asSwitch && "mac-switch-input", className)} />;
}

export function Radio(props: Omit<NativeInput, "type">) {
  return <input {...props} type="radio" />;
}

export function Input({
  className, appearance = "default", ...props
}: NativeInput & { appearance?: "default" | "embedded" | "compact" }) {
  return <input {...props} className={classes(
    appearance === "embedded" ? "embedded-input" : "native-input",
    appearance === "compact" && "compact", className,
  )} />;
}

export function Select({
  className, compact, ...props
}: ComponentPropsWithRef<"select"> & { compact?: boolean }) {
  return <select {...props} className={classes("native-input", compact && "compact", className)} />;
}

export function Textarea({ className, ...props }: ComponentPropsWithRef<"textarea">) {
  return <textarea className={classes("native-input", className)} {...props} />;
}
