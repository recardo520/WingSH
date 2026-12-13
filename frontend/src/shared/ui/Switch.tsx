import * as SwitchPrimitive from "@radix-ui/react-switch";

export function Switch({
  checked,
  disabled = false,
  label,
  onChange,
}: {
  checked: boolean;
  disabled?: boolean;
  label: string;
  onChange: (next: boolean) => void;
}) {
  return (
    <SwitchPrimitive.Root
      checked={checked}
      disabled={disabled}
      aria-label={label}
      className={`mac-switch ${checked ? "on" : ""}`}
      onCheckedChange={onChange}
    />
  );
}
