import { ButtonBase, IconButton } from "./Controls";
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
          <IconButton aria-label={label} title={label}>
            <Icon name="more" className="lg" />
          </IconButton>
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
          onKeyDown={(event) => {
            if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
            const buttons = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>("button:enabled"));
            if (!buttons.length) return;
            event.preventDefault();
            event.stopPropagation();
            const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
            const last = buttons.length - 1;
            switch (event.key) {
              case "Home": buttons[0].focus(); break;
              case "End": buttons[last].focus(); break;
              case "ArrowDown": buttons[index === last ? 0 : index + 1].focus(); break;
              case "ArrowUp": buttons[index <= 0 ? last : index - 1].focus(); break;
            }
          }}
        >
          {items.map((item) => (
            <Popover.Close asChild key={item.label}>
              <ButtonBase
                className={item.icon ? "popover-item with-icon" : "popover-item"}
                disabled={item.disabled}
                onClick={item.onSelect}
              >
                {item.icon && <Icon name={item.icon} />}
                {item.label}
              </ButtonBase>
            </Popover.Close>
          ))}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
