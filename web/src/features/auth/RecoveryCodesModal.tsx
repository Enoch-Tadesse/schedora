import { useEffect, useState } from "react";

export interface RecoveryCodesModalProps {
  codes: string[];
  regenerated?: boolean;
  onConfirm: () => void;
  showNotice: (msg: string) => void;
}

export function RecoveryCodesModal({
  codes,
  regenerated = false,
  onConfirm,
  showNotice,
}: RecoveryCodesModalProps) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        onConfirm();
      }
    };
    window.addEventListener("keydown", handleKey);
    return () => window.removeEventListener("keydown", handleKey);
  }, [onConfirm]);

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(codes.join("\n"));
      setCopied(true);
      showNotice("Copied recovery codes");
    } catch {
      setCopied(false);
    }
  };

  const handleDownload = () => {
    const blob = new Blob([`${codes.join("\n")}\n`], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = "schedora-recovery-codes.txt";
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="recovery-codes-title"
      style={{
        position: "fixed",
        inset: 0,
        background: "rgba(0,0,0,0.45)",
        display: "grid",
        placeItems: "center",
        padding: "1rem",
        zIndex: 900,
      }}
    >
      <div
        style={{
          background: "#ffffff",
          color: "#111827",
          padding: "1.5rem",
          borderRadius: "0.5rem",
          maxWidth: "28rem",
          width: "100%",
        }}
      >
        <h2 id="recovery-codes-title">Recovery codes</h2>
        <p>
          Save these 10 single-use recovery codes now. They are shown only once.
          {regenerated ? " Any previous recovery codes are now invalid." : ""}
        </p>

        <ul
          style={{
            display: "grid",
            gridTemplateColumns: "1fr 1fr",
            gap: "0.5rem",
            listStyle: "none",
            padding: 0,
            fontFamily: "monospace",
          }}
        >
          {codes.map((code) => (
            <li key={code}>{code}</li>
          ))}
        </ul>

        <div style={{ display: "flex", flexWrap: "wrap", gap: "0.5rem", marginTop: "1rem" }}>
          <button type="button" onClick={() => void handleCopy()}>
            {copied ? "Copied" : "Copy"}
          </button>
          <button type="button" onClick={handleDownload}>
            Download as text
          </button>
          <button type="button" onClick={onConfirm}>
            I saved these codes
          </button>
        </div>
      </div>
    </div>
  );
}
