/** The brand mark: a dragon fruit cut open, with a crown of leaf scales. */
export function Mark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 44 48" className={className} aria-hidden="true" focusable="false">
      <g fill="var(--leaf-tip)">
        <path d="M22 13C15 11 11 6 12 0c6 2 10 6 10 13Z" />
        <path d="M22 13c0-7 4-11 11-12 0 6-4 11-11 12Z" />
        <path d="M12 20C6 19 2 15 2 9c6 1 10 5 10 11Z" />
        <path d="M32 20c0-6 4-10 10-11 0 6-4 10-10 11Z" />
      </g>
      <path d="M22 9c10 0 17 8.5 17 19.5S32 48 22 48 5 39.5 5 28.5 12 9 22 9Z" fill="var(--mark-skin, var(--pitaya))" />
      <path d="M22 13c7.6 0 13 6.8 13 15.5S29.6 44 22 44 9 37.2 9 28.5 14.4 13 22 13Z" fill="#fff" />
      <g fill="#201619">
        <circle cx="17" cy="21" r="1.7" />
        <circle cx="25.5" cy="19.5" r="1.7" />
        <circle cx="29.5" cy="27" r="1.7" />
        <circle cx="21.5" cy="27.5" r="1.7" />
        <circle cx="14" cy="30" r="1.7" />
        <circle cx="26" cy="35" r="1.7" />
        <circle cx="18.5" cy="37" r="1.7" />
      </g>
    </svg>
  );
}
