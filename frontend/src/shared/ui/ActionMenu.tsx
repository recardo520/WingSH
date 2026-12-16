import * as Popover from "@radix-ui/react-popover";
import { Icon } from "./Icon";

export function ActionMenu({
  label,
  items,
}: {
  label: string;
  items: { label: string; onSelect: () => void; disabled?: boolean }[];
}) {
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button type="button" className="tb-icon" aria-label={label} title={label}>
          <Icon name="more" className="lg" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className="popover-menu radix-popover-surface"
          align="end"
          sideOffset={4}
          collisionPadding={8}
          aria-label={label}
          onEscapeKeyDown={(e) => e.stopPropagation()}
        >
          {items.map((item) => (
            <Popover.Close asChild key={item.label}>
              <button type="button" className="popover-item" disabled={item.disabled} onClick={item.onSelect}>
                {item.label}
              </button>
            </Popover.Close>
          ))}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
