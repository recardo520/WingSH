
import type { ReactNode } from "react";

const paths = {
  cluster: (<>
    <path d="M12 2 21 7v10l-9 5-9-5V7zM3 7l9 5 9-5M12 12v10M8 4.5l9 5"/>
  </>),
  terminal: (
    <>
      <path d="m5 7 5 5-5 5" />
      <path d="M12 17h7" />
    </>
  ),
  terminalPlus: (
    <>
      <path d="m4 7 5 5-5 5" />
      <path d="M17 9v6M14 12h6" />
    </>
  ),
  server: (
    <>
      <rect x="3" y="4" width="18" height="6.5" rx="2" />
      <rect x="3" y="13.5" width="18" height="6.5" rx="2" />
      <circle cx="7" cy="7.25" r="0.8" fill="currentColor" stroke="none" />
      <circle cx="7" cy="16.75" r="0.8" fill="currentColor" stroke="none" />
      <path d="M15.5 7.25h2M15.5 16.75h2" />
    </>
  ),
  serverPlus: (
    <>
      <rect x="3" y="4" width="18" height="6.5" rx="2" />
      <path d="M12 13.5H5a2 2 0 0 0-2 2V18a2 2 0 0 0 2 2h7" />
      <circle cx="7" cy="7.25" r="0.8" fill="currentColor" stroke="none" />
      <circle cx="7" cy="16.75" r="0.8" fill="currentColor" stroke="none" />
      <path d="M18 14v6M15 17h6" />
    </>
  ),
  sessionAccess: (
    <path d="M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M3 21v-2q0-4 6-4h5M16 18l2 2 4-5" />
  ),
  secretKey: (
    <path d="M14 14a6.3 6.3 0 1 0-4-4L3 17v4h4v-3h3v-2h2zM16 8h.1" />
  ),
  approval: (
    <>
      <rect x="4" y="4" width="16" height="16" rx="2.5" />
      <path d="m8.5 12 2.3 2.3 4.7-4.8" />
    </>
  ),
  activity: (
    <path d="M3 12h4l2.5-6.5L14 18.5 16.5 12H21" />
  ),
  grid: (
    <>
      <rect x="3.5" y="3.5" width="7" height="7" rx="1.75" />
      <rect x="13.5" y="3.5" width="7" height="7" rx="1.75" />
      <rect x="3.5" y="13.5" width="7" height="7" rx="1.75" />
      <rect x="13.5" y="13.5" width="7" height="7" rx="1.75" />
    </>
  ),
  folder: (
    <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
  ),
  folderOpen: (
    <path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2" />
  ),
  folderPlus: (
    <>
      <path d="M12 10v6" />
      <path d="M9 13h6" />
      <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
    </>
  ),
  filter: (
    <>
      <path d="M4.5 7h15" />
      <path d="M7.5 12h9" />
      <path d="M10.5 17h3" />
    </>
  ),
  plus: <path d="M12 5.5v13M5.5 12h13" />,
  search: (
    <>
      <circle cx="10.5" cy="10.5" r="6" />
      <path d="m15.2 15.2 4.3 4.3" />
    </>
  ),
  close: <path d="m6.5 6.5 11 11M6.5 17.5l11-11" />,
  refresh: (
    <>
      <path d="M20 7.5v4.5h-4.5M4 16.5V12h4.5" />
      <path d="M5.6 9A7.5 7.5 0 0 1 18.4 6.8L20 7.5M4 16.5l1.6.7A7.5 7.5 0 0 0 18.4 15" />
    </>
  ),
  panel: (
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2.2" />
      <path d="M9.2 4.5v15" />
    </>
  ),
  inspector: (
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2.2" />
      <path d="M14.8 4.5v15" />
    </>
  ),
  expand: <path d="M15 4.5h4.5V9M9 19.5H4.5V15M19.5 4.5l-5.5 5.5M4.5 19.5l5.5-5.5" />,
  appearance: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 3v18a9 9 0 0 0 0-18Z" fill="currentColor" />
    </>
  ),
  keyboard: (
    <>
      <rect x="2" y="5" width="20" height="14" rx="2.5" />
      <path d="M5.5 9h.1M9.8 9h.1M14.1 9h.1M18.4 9h.1M5.5 12h.1M9.8 12h.1M14.1 12h.1M18.4 12h.1M8 15.5h8" />
    </>
  ),
  transfer: <path d="M4 8h16l-4-4M20 16H4l4 4" />,
  settings: (
    <>
      <path d="M4 7.5h16M4 16.5h16" />
      <circle cx="9" cy="7.5" r="2" fill="var(--bg-sidebar)" />
      <circle cx="15" cy="16.5" r="2" fill="var(--bg-sidebar)" />
    </>
  ),
  connect: <path d="M13 3 4.5 13.5h6.5L10 21l9.5-10.5H13L13 3Z" />,
  disconnect: (
    <>
      <path d="M5.5 5.5 18.5 18.5" />
      <path d="M10.5 6.5 13 4a4.2 4.2 0 0 1 6 6l-2.5 2.5" />
      <path d="M13.5 17.5 11 20a4.2 4.2 0 0 1-6-6l2.5-2.5" />
    </>
  ),
  copy: (
    <>
      <rect x="8.5" y="8.5" width="11" height="12" rx="2" />
      <path d="M15.5 8.5V6a2 2 0 0 0-2-2H6.5a2 2 0 0 0-2 2v8.5a2 2 0 0 0 2 2H8.5" />
    </>
  ),
  check: <path d="m5.5 12.5 4 4L18.5 7" />,
  star: <path d="m12 2.8 2.9 5.9 6.5.95-4.7 4.58 1.1 6.47-5.8-3.06-5.8 3.06 1.1-6.47-4.7-4.58 6.5-.95Z" />,
  message: <path d="M6 4h12a2.5 2.5 0 0 1 2.5 2.5v9A2.5 2.5 0 0 1 18 18H9l-5.5 3V6.5A2.5 2.5 0 0 1 6 4ZM8 9h8m-8 4h5" />,
  file: (
    <>
      <path d="M14 3.5H6.5a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2h11a2 2 0 0 0 2-2V9Z" />
      <path d="M14 3.5V9h5.5M8.5 13h7M8.5 16.5h4.5" />
    </>
  ),
  info: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 11v5M12 8h.01" />
    </>
  ),
  bell: (
    <>
      <path d="M17.5 8.5a5.5 5.5 0 0 0-11 0c0 6-2.5 6.5-2.5 8.5h16c0-2-2.5-2.5-2.5-8.5" />
      <path d="M10 20a2.2 2.2 0 0 0 4 0" />
    </>
  ),
  shield: (
    <>
      <path d="m12 3.5 7.5 2.8v5.5c0 4.8-7.5 8.7-7.5 8.7s-7.5-3.9-7.5-8.7V6.3Z" />
      <path d="m9 12 2.2 2.2 4.3-4.6" />
    </>
  ),
  lock: (
    <>
      <rect x="4.5" y="10.5" width="15" height="9.5" rx="2.2" />
      <path d="M8 10.5V7.5a4 4 0 0 1 8 0v3" />
      <circle cx="12" cy="15.2" r="1.2" fill="currentColor" stroke="none" />
    </>
  ),
  stop: <rect x="6" y="6" width="12" height="12" rx="2.2" />,
  chevron: <path d="m9.5 6 6 6-6 6" />,
  chevronDown: <path d="m6 9.5 6 6 6-6" />,
  arrowDown: <path d="M12 5v14m-5.5-5.5L12 19l5.5-5.5" />,
  wrap: <path d="M3.5 6.5h17M3.5 12h13.5a3.5 3.5 0 0 1 0 7h-3.5M3.5 17.5h4m8-1-2.5 2.5 2.5 2.5" />,
  clock: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 1.8" />
    </>
  ),
  more: (
    <>
      <circle cx="6" cy="12" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="18" cy="12" r="1.4" fill="currentColor" stroke="none" />
    </>
  ),
  upload: (
    <>
      <path d="M12 16V4.5m-4.5 4.5L12 4.5 16.5 9" />
      <path d="M4.5 16.5v2a1.5 1.5 0 0 0 1.5 1.5h12a1.5 1.5 0 0 0 1.5-1.5v-2" />
    </>
  ),
  download: (
    <>
      <path d="M12 4.5V16m-4.5-4.5L12 16l4.5-4.5" />
      <path d="M4.5 16.5v2a1.5 1.5 0 0 0 1.5 1.5h12a1.5 1.5 0 0 0 1.5-1.5v-2" />
    </>
  ),
  arrowUp: <path d="M12 19V5m-5.5 5.5L12 5l5.5 5.5" />,
  arrowLeft: <path d="M19 12H5m5.5-5.5L5 12l5.5 5.5" />,
  arrowRight: <path d="M5 12h14m-5.5-5.5L19 12l-5.5 5.5" />,
  home: (
    <>
      <path d="m4 11 8-6.5L20 11" />
      <path d="M6.5 10.5V19a1 1 0 0 0 1 1h9a1 1 0 0 0 1-1v-8.5" />
    </>
  ),
  edit: (
    <>
      <path d="M15.5 4.5 19.5 8.5 9 19H5v-4L15.5 4.5Z" />
      <path d="m13 7 4 4" />
    </>
  ),
  trash: (
    <>
      <path d="M4.5 6.5h15" />
      <path d="M9.5 4h5a1 1 0 0 1 1 1v1.5h-7V5a1 1 0 0 1 1-1Z" />
      <path d="M6.5 6.5 7.5 19a1.5 1.5 0 0 0 1.5 1.4h6a1.5 1.5 0 0 0 1.5-1.4l1-12.5" />
    </>
  ),
  link: (
    <>
      <path d="M10 14a4.2 4.2 0 0 0 6 0l2.5-2.5a4.2 4.2 0 0 0-6-6L11 7" />
      <path d="M14 10a4.2 4.2 0 0 0-6 0L5.5 12.5a4.2 4.2 0 0 0 6 6L13 17" />
    </>
  ),
  eye: (
    <>
      <path d="M2.5 12s3.5-6 9.5-6 9.5 6 9.5 6-3.5 6-9.5 6-9.5-6-9.5-6Z" />
      <circle cx="12" cy="12" r="2.6" />
    </>
  ),
} satisfies Record<string, ReactNode>;

export type IconName = keyof typeof paths;

export function Icon({
  name,
  className = "",
}: {
  name: IconName;
  className?: string;
}) {
  return (
    <svg
      className={`icon ${className}`}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {paths[name]}
    </svg>
  );
}
