import * as Popover from "@radix-ui/react-popover";
import { Icon, type IconName } from "./Icon";

export function ActionMenu({
  label,
  items,
  trigger,
}: {
  label: string;
  trigger?: import("react").ReactElement;
  items: { label: string; icon?: IconName; onSelect: () => void; disabled?: boolean }[];
}) {
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        {trigger ?? (
          <button type="button" className="tb-icon" aria-label={label} title={label}>
            <Icon name="more" className="lg" />
          </button>
        )}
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
              <button
                type="button"
                className={item.icon ? "popover-item with-icon" : "popover-item"}
                disabled={item.disabled}
                onClick={item.onSelect}
              >
                {item.icon && <Icon name={item.icon} />}
                {item.label}
              </button>
            </Popover.Close>
          ))}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
