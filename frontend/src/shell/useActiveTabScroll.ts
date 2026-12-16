import { useLayoutEffect, useRef } from "react";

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
