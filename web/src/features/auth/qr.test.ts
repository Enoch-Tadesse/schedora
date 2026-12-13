import { describe, expect, it } from "vitest";

import { encodeQrMatrix, qrMatrixToSvgPath } from "./qr";

describe("QR encoder", () => {
  it("encodes an otpauth URI into an odd-sized square matrix and SVG path", () => {
    const uri =
      "otpauth://totp/Schedora:user@example.com?secret=JBSWY3DPEHPK3PXP&issuer=Schedora&period=30&digits=6&algorithm=SHA1";
    const matrix = encodeQrMatrix(uri);

    expect(matrix.length).toBeGreaterThanOrEqual(21);
    expect(matrix.length % 4).toBe(1);
    expect(matrix.every((row) => row.length === matrix.length)).toBe(true);

    // Top-left finder pattern center [3][3] is dark.
    expect(matrix[3]?.[3]).toBe(true);
    // Quiet ring inside top-left finder [1][1] is light.
    expect(matrix[1]?.[1]).toBe(false);

    const path = qrMatrixToSvgPath(matrix);
    expect(path.startsWith("M")).toBe(true);
    expect(path.length).toBeGreaterThan(100);
  });
});
