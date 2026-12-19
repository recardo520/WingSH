import type { ComponentPropsWithRef, ComponentPropsWithoutRef, ReactNode } from "react";
import { ButtonBase, Input } from "../ui/Controls";
import { Icon } from "../ui/Icon";

type SearchProps = Omit<ComponentPropsWithRef<"input">, "children" | "type"> & {
  type?: "search" | "text";
  compact?: boolean;
  clearAction?: { label: string; onClick: () => void };
};

export function SearchInput({ className, compact, clearAction, ...props }: SearchProps) {
  return (
    <div className={["search-input", compact && "compact", className].filter(Boolean).join(" ")}>
      <Icon name="search" className="sm" />
      <Input {...props} appearance="embedded" />
      {clearAction && (
        <ButtonBase className="search-input-clear" aria-label={clearAction.label}
          disabled={props.disabled} onClick={clearAction.onClick}>
          <Icon name="close" className="sm" />
        </ButtonBase>
      )}
    </div>
  );
}

type FieldProps = Pick<ComponentPropsWithoutRef<"div">, "children" | "style" | "hidden"> & {
  label?: ReactNode;
} & (
  | { htmlFor: string; error?: string; wrapLabel?: false }
  | { htmlFor?: never; error?: never; wrapLabel?: boolean }
);

export function FormField({ label, htmlFor, error, wrapLabel, children, ...props }: FieldProps) {
  const Container = wrapLabel ? "label" : "div";
  return (
    <Container className="field" {...props}>
      {label != null && (htmlFor
        ? <label htmlFor={htmlFor}>{label}</label>
        : <span className="field-label">{label}</span>)}
      {children}
      {error && <span className="field-error" id={htmlFor && htmlFor + "-error"} role="alert">{error}</span>}
    </Container>
  );
}

type ValidatedInputProps = ComponentPropsWithoutRef<typeof Input> & {
  id: string;
  label: ReactNode;
  error?: string;
  showError?: boolean;
};

export function ValidatedInputField({ id, label, error, showError = true, ...props }: ValidatedInputProps) {
  const visibleError = showError ? error : undefined;
  return (
    <FormField htmlFor={id} label={label} error={visibleError}>
      <Input
        {...props}
        id={id}
        data-inline-validation
        ref={input => input?.setCustomValidity(error ?? "")}
        aria-invalid={Boolean(visibleError)}
        aria-describedby={visibleError ? id + "-error" : undefined}
      />
    </FormField>
  );
}

type ToolbarProps = ComponentPropsWithoutRef<"div"> & {
  layout?: "group" | "inline" | "split" | "header";
};

export function Toolbar({ layout = "group", className, ...props }: ToolbarProps) {
  return <div {...props} className={["toolbar", "toolbar-" + layout, className].filter(Boolean).join(" ")} />;
}

type TableProps = ComponentPropsWithoutRef<"table"> & {
  "aria-label": string;
  headers: ReactNode;
  compact?: boolean;
};

export function DataTable({ headers, compact, className, children, ...props }: TableProps) {
  return (
    <table {...props} className={["data-table", compact && "compact", className].filter(Boolean).join(" ")}>
      <thead><tr>{headers}</tr></thead>
      <tbody>{children}</tbody>
    </table>
  );
}
