import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

export function SidebarBranch({ open, children }: { open: boolean; children: ReactNode }) {
  const branch = useRef<HTMLDivElement>(null);
  const [mounted, setMounted] = useState(open);

  useLayoutEffect(() => {
    if (open) {
      setMounted(true);
      return;
    }
    if (!mounted) return;
    // Stop keyboard access immediately, then release the rows when the fold ends.
    const transition = branch.current?.getAnimations()[0];
    if (!transition) {
      setMounted(false);
      return;
    }
    let active = true;
    const release = () => { if (active) setMounted(false); };
    transition.finished.then(release, release);
    return () => { active = false; };
  }, [open, mounted]);

  return (
    <div className="sb-branch" ref={branch} inert={!open}>
      <div>{(open || mounted) && children}</div>
    </div>
  );
}
