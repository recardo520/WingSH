import { useId, useLayoutEffect, useRef, type KeyboardEvent } from "react";

// Switching from the sidebar or a shortcut does not focus the tab. Keep it visible
// without taking keyboard focus away from the terminal.
export function useActiveTabScroll(activeId: string | undefined) {
  const listRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const list = listRef.current;
    if (!activeId || !list) return;
    const tab = list.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
    if (!tab) return;
    const reveal = () => tab.scrollIntoView({ block: "nearest", inline: "nearest" });
    reveal();
    const observer = new ResizeObserver(reveal);
    observer.observe(list);
    observer.observe(tab);
    return () => observer.disconnect();
  }, [activeId]);
  return listRef;
}

// Only tabs belong to the accessible tablist. Close, rename and add controls
// are siblings in the visual strip and keep their own button/input semantics.
export function useTabStrip(count: number, label: string) {
  const prefix = useId();
  const tabId = (index: number) => `${prefix}-tab-${index}`;
  const tabList = {
    role: "tablist",
    "aria-label": label,
    "aria-owns": Array.from({ length: count }, (_, i) => tabId(i)).join(" "),
  };
  return { tabId, tabList };
}

export function navigateTabs(event: KeyboardEvent<HTMLDivElement>) {
  if (event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || event.metaKey || event.ctrlKey) return;
  const target = event.target as HTMLElement;
  if (!target.matches('[role="tab"]')) return;
  const tabs = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]'));
  const index = tabs.indexOf(target);
  let next: number;
  switch (event.key) {
    case "ArrowLeft": next = (index + tabs.length - 1) % tabs.length; break;
    case "ArrowRight": next = (index + 1) % tabs.length; break;
    case "Home": next = 0; break;
    case "End": next = tabs.length - 1; break;
    default: return;
  }
  event.preventDefault();
  event.stopPropagation();
  tabs[next].focus();
  if (tabs[next].getAttribute("aria-selected") !== "true") tabs[next].click();
}
