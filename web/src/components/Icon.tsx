// Authored line icons: 24 px grid, 1.75 px round stroke, currentColor.
// Decorative by default; pass a label when the icon carries meaning alone.

const paths = {
  menu: "M4 7h16M4 12h16M4 17h10",
  close: "M6 6l12 12M18 6L6 18",
  home: "M4 11.5L12 5l8 6.5M6.5 10v9h11v-9M10 19v-5h4v5",
  calendar: "M5 7.5A1.5 1.5 0 0 1 6.5 6h11A1.5 1.5 0 0 1 19 7.5v11a1.5 1.5 0 0 1-1.5 1.5h-11A1.5 1.5 0 0 1 5 18.5zM5 10.5h14M9 4v3.5M15 4v3.5",
  inbox: "M4 13.5l2.4-7.2A1.5 1.5 0 0 1 7.8 5.3h8.4a1.5 1.5 0 0 1 1.4 1l2.4 7.2v4.8a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18.3zM4 13.5h4.5l1.2 2.2h4.6l1.2-2.2H20",
  user: "M12 12a3.75 3.75 0 1 0 0-7.5 3.75 3.75 0 0 0 0 7.5zM5 20a7 7 0 0 1 14 0",
  family: "M9 11a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM3.5 19a5.5 5.5 0 0 1 11 0M16 11.5a2.5 2.5 0 1 0 0-5M17 19h3.5a4.5 4.5 0 0 0-4.6-4.5",
  store: "M4.5 9.5L6 5h12l1.5 4.5M4.5 9.5a2.5 2.5 0 0 0 5 0 2.5 2.5 0 0 0 5 0 2.5 2.5 0 0 0 5 0M6 12v7.5h12V12M10 19.5v-4h4v4",
  shield: "M12 4l7 2.5v5c0 4.2-2.9 7.4-7 8.5-4.1-1.1-7-4.3-7-8.5v-5zM9 12l2 2 4-4",
  offline: "M4 9a12 12 0 0 1 4.2-2.6M12 6c3 0 5.8 1.1 8 3M7 12.5a7 7 0 0 1 2.6-1.6M14.6 11a7 7 0 0 1 2.4 1.5M10.2 16a2.6 2.6 0 0 1 3.6 0M12 19.5h.01M4 4l16 16",
  alert: "M12 5l8.5 14.5h-17zM12 10.5v4M12 17.25h.01",
  info: "M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM12 11v5M12 8h.01",
  check: "M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM8.5 12.2l2.3 2.3 4.7-4.8",
  error: "M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM12 8v4.5M12 15.75h.01",
  refresh: "M19 12a7 7 0 1 1-2.05-4.95M19 5v4h-4",
  update: "M12 4v10M8 10l4 4 4-4M5 19h14",
  clock: "M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM12 8v4.5l3 1.75",
  requests: "M7 4.5h10A1.5 1.5 0 0 1 18.5 6v13.5L15 17.5l-3 2-3-2-3.5 2V6A1.5 1.5 0 0 1 7 4.5zM9 9h6M9 12.5h4",
  schedule: "M5 6h14M5 12h14M5 18h14M9 4v4M15 10v4M11 16v4",
  services: "M6 20a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM18 20a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM7.8 15.8L17 4M16.2 15.8L7 4",
  policy: "M7 4h7l4 4v11.5a.5.5 0 0 1-.5.5h-10.5a.5.5 0 0 1-.5-.5V4.5A.5.5 0 0 1 7 4zM14 4v4h4M9.5 12.5h5M9.5 16h5",
  team: "M8.5 11a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM15.5 11a3 3 0 1 0 0-6M3 19a5.5 5.5 0 0 1 11 0M15 13.6A5.5 5.5 0 0 1 21 19",
  ledger: "M5 7.5A1.5 1.5 0 0 1 6.5 6H18v12H6.5A1.5 1.5 0 0 1 5 16.5zM5 9h13M14.5 13h.01",
  chart: "M5 19V5M5 19h14M9 15v-4M13 15V8M17 15v-6",
  star: "M12 4.5l2.3 4.7 5.2.8-3.8 3.6.9 5.1-4.6-2.4-4.6 2.4.9-5.1-3.8-3.6 5.2-.8z",
  bellOff: "M9.5 19a2.5 2.5 0 0 0 5 0M6.5 9.5a5.5 5.5 0 0 1 9-4.2M17.5 9.5v3.2l1.5 2.8H7.8M6.5 9.5v3.2L5 15.5M4 4l16 16",
  settings: "M12 14.75a2.75 2.75 0 1 0 0-5.5 2.75 2.75 0 0 0 0 5.5zM12 3.5v2.25M12 18.25v2.25M3.5 12h2.25M18.25 12h2.25M6 6l1.6 1.6M16.4 16.4L18 18M6 18l1.6-1.6M16.4 7.6L18 6",
  link: "M10 14a4 4 0 0 0 5.7 0l2.8-2.8a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-2.8 2.8a4 4 0 0 0 5.7 5.7l1-1",
  history: "M4.5 12a7.5 7.5 0 1 0 2.2-5.3M4.5 4.5v3.75h3.75M12 8.5V12l2.5 1.5",
  checklist: "M10 6.5h9M10 12h9M10 17.5h9M4.5 6.5l1.25 1.25L8 5.5M4.5 12l1.25 1.25L8 11M4.5 17.5l1.25 1.25L8 16.5",
  file: "M7 4h7l4 4v11.5a.5.5 0 0 1-.5.5h-10.5a.5.5 0 0 1-.5-.5V4.5A.5.5 0 0 1 7 4zM14 4v4h4",
  queue: "M5 6.5h14M5 12h14M5 17.5h8",
  limits: "M5 8h9M18 8h1M5 16h3M12 16h7M16 10a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM10 18a2 2 0 1 0 0-4 2 2 0 0 0 0 4z",
  flag: "M6 20V5M6 5h10l-2 3.5 2 3.5H6",
  signOut: "M14 5h3.5A1.5 1.5 0 0 1 19 6.5v11a1.5 1.5 0 0 1-1.5 1.5H14M10 8l-4 4 4 4M6 12h9",
  signIn: "M14 5h3.5A1.5 1.5 0 0 1 19 6.5v11a1.5 1.5 0 0 1-1.5 1.5H14M10 8l4 4-4 4M14 12H5",
  leaf: "M5 19c0-8 5-13 14-14-1 9-6 14-14 14zM5 19l7-7",
  plus: "M12 5v14M5 12h14",
} as const;

export type IconName = keyof typeof paths;

export interface IconProps {
  name: IconName;
  /** Accessible name; omit when nearby text already says what the icon means. */
  label?: string;
  className?: string;
}

export function Icon({ name, label, className }: IconProps) {
  return (
    <svg
      className={className ? `icon ${className}` : "icon"}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      focusable="false"
    >
      <path d={paths[name]} />
    </svg>
  );
}
