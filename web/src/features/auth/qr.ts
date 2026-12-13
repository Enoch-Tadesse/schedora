// Pure TypeScript ISO/IEC 18004 QR Code encoder (Byte mode, ECC Level L, Versions 1-10)
// producing a boolean matrix and compact inline SVG for TOTP provisioning URIs.

interface VersionSpec {
  version: number;
  dataBytesCapacity: number;
  eccPerBlock: number;
  blocksG1: number;
  dataG1: number;
  blocksG2: number;
  dataG2: number;
  alignPositions: readonly number[];
}

const VERSIONS: readonly VersionSpec[] = [
  { version: 1, dataBytesCapacity: 17, eccPerBlock: 7, blocksG1: 1, dataG1: 19, blocksG2: 0, dataG2: 0, alignPositions: [] },
  { version: 2, dataBytesCapacity: 32, eccPerBlock: 10, blocksG1: 1, dataG1: 34, blocksG2: 0, dataG2: 0, alignPositions: [6, 18] },
  { version: 3, dataBytesCapacity: 53, eccPerBlock: 15, blocksG1: 1, dataG1: 55, blocksG2: 0, dataG2: 0, alignPositions: [6, 22] },
  { version: 4, dataBytesCapacity: 78, eccPerBlock: 20, blocksG1: 1, dataG1: 80, blocksG2: 0, dataG2: 0, alignPositions: [6, 26] },
  { version: 5, dataBytesCapacity: 106, eccPerBlock: 26, blocksG1: 1, dataG1: 108, blocksG2: 0, dataG2: 0, alignPositions: [6, 30] },
  { version: 6, dataBytesCapacity: 134, eccPerBlock: 18, blocksG1: 2, dataG1: 68, blocksG2: 0, dataG2: 0, alignPositions: [6, 34] },
  { version: 7, dataBytesCapacity: 154, eccPerBlock: 20, blocksG1: 2, dataG1: 78, blocksG2: 0, dataG2: 0, alignPositions: [6, 22, 38] },
  { version: 8, dataBytesCapacity: 192, eccPerBlock: 24, blocksG1: 2, dataG1: 97, blocksG2: 0, dataG2: 0, alignPositions: [6, 24, 42] },
  { version: 9, dataBytesCapacity: 230, eccPerBlock: 30, blocksG1: 2, dataG1: 116, blocksG2: 0, dataG2: 0, alignPositions: [6, 26, 46] },
  { version: 10, dataBytesCapacity: 271, eccPerBlock: 18, blocksG1: 2, dataG1: 68, blocksG2: 2, dataG2: 69, alignPositions: [6, 28, 50] },
];

const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);

(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) {
      x ^= 0x11d;
    }
  }
  for (let i = 255; i < 512; i++) {
    GF_EXP[i] = GF_EXP[i - 255] ?? 0;
  }
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  const logSum = (GF_LOG[a] ?? 0) + (GF_LOG[b] ?? 0);
  return GF_EXP[logSum] ?? 0;
}

function rsGenerator(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const root = GF_EXP[i] ?? 1;
    for (let j = 0; j < poly.length; j++) {
      const coeff = poly[j] ?? 0;
      next[j] = (next[j] ?? 0) ^ coeff;
      next[j + 1] = (next[j + 1] ?? 0) ^ gfMul(coeff, root);
    }
    poly = next;
  }
  return poly;
}

function rsRemainder(data: Uint8Array, eccLen: number): Uint8Array {
  const gen = rsGenerator(eccLen);
  const work = new Uint8Array(data.length + eccLen);
  work.set(data);
  for (let i = 0; i < data.length; i++) {
    const factor = work[i] ?? 0;
    if (factor !== 0) {
      for (let j = 0; j < gen.length; j++) {
        work[i + j] = (work[i + j] ?? 0) ^ gfMul(gen[j] ?? 0, factor);
      }
    }
  }
  return work.slice(data.length);
}

function encodeDataCodewords(bytes: Uint8Array, spec: VersionSpec): Uint8Array {
  const totalData = spec.blocksG1 * spec.dataG1 + spec.blocksG2 * spec.dataG2;
  const bits: number[] = [];
  const pushBits = (val: number, count: number) => {
    for (let i = count - 1; i >= 0; i--) {
      bits.push((val >>> i) & 1);
    }
  };

  // Mode indicator 0100 (Byte), count (8 bits for V1-9, 16 bits for V10)
  pushBits(0b0100, 4);
  pushBits(bytes.length, spec.version <= 9 ? 8 : 16);
  for (const b of bytes) {
    pushBits(b, 8);
  }
  const capacityBits = totalData * 8;
  const terminator = Math.min(4, capacityBits - bits.length);
  pushBits(0, terminator);
  while (bits.length % 8 !== 0) {
    bits.push(0);
  }
  const out = new Uint8Array(totalData);
  let byteIdx = 0;
  for (let i = 0; i < bits.length; i += 8) {
    let v = 0;
    for (let j = 0; j < 8; j++) {
      v = (v << 1) | (bits[i + j] ?? 0);
    }
    out[byteIdx++] = v;
  }
  const pads = [0xec, 0x11];
  let padIdx = 0;
  while (byteIdx < totalData) {
    out[byteIdx++] = pads[padIdx % 2] ?? 0xec;
    padIdx++;
  }
  return out;
}

function interleaveCodewords(data: Uint8Array, spec: VersionSpec): Uint8Array {
  const dataBlocks: Uint8Array[] = [];
  const eccBlocks: Uint8Array[] = [];
  let offset = 0;
  for (let i = 0; i < spec.blocksG1; i++) {
    const block = data.slice(offset, offset + spec.dataG1);
    offset += spec.dataG1;
    dataBlocks.push(block);
    eccBlocks.push(rsRemainder(block, spec.eccPerBlock));
  }
  for (let i = 0; i < spec.blocksG2; i++) {
    const block = data.slice(offset, offset + spec.dataG2);
    offset += spec.dataG2;
    dataBlocks.push(block);
    eccBlocks.push(rsRemainder(block, spec.eccPerBlock));
  }

  const maxDataLen = Math.max(spec.dataG1, spec.dataG2);
  const result: number[] = [];
  for (let i = 0; i < maxDataLen; i++) {
    for (const block of dataBlocks) {
      if (i < block.length) result.push(block[i] ?? 0);
    }
  }
  for (let i = 0; i < spec.eccPerBlock; i++) {
    for (const block of eccBlocks) {
      result.push(block[i] ?? 0);
    }
  }
  return new Uint8Array(result);
}

function placeFinder(grid: (boolean | null)[][], row: number, col: number): void {
  for (let dr = -1; dr <= 7; dr++) {
    for (let dc = -1; dc <= 7; dc++) {
      const r = row + dr;
      const c = col + dc;
      if (r < 0 || r >= grid.length || c < 0 || c >= grid.length) continue;
      const rowArr = grid[r];
      if (!rowArr) continue;
      if (dr === -1 || dr === 7 || dc === -1 || dc === 7) {
        rowArr[c] = false;
      } else if (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4)) {
        rowArr[c] = true;
      } else {
        rowArr[c] = false;
      }
    }
  }
}

function placeAlignment(grid: (boolean | null)[][], row: number, col: number): void {
  for (let dr = -2; dr <= 2; dr++) {
    for (let dc = -2; dc <= 2; dc++) {
      const r = row + dr;
      const c = col + dc;
      const rowArr = grid[r];
      if (!rowArr) continue;
      const dark = Math.abs(dr) === 2 || Math.abs(dc) === 2 || (dr === 0 && dc === 0);
      rowArr[c] = dark;
    }
  }
}

function computeFormatBits(mask: number): number {
  // ECC Level L = 01
  const data = (0b01 << 3) | mask;
  let rem = data << 10;
  for (let i = 14; i >= 10; i--) {
    if ((rem >>> i) & 1) {
      rem ^= 0b10100110111 << (i - 10);
    }
  }
  return ((data << 10) | rem) ^ 0b101010000010010;
}

function computeVersionBits(version: number): number {
  let rem = version << 12;
  for (let i = 17; i >= 12; i--) {
    if ((rem >>> i) & 1) {
      rem ^= 0b1111100100101 << (i - 12);
    }
  }
  return (version << 12) | rem;
}

function writeFormatAndVersion(grid: boolean[][], isFunc: boolean[][], version: number, mask: number): void {
  const size = grid.length;
  const fmt = computeFormatBits(mask);
  const setCell = (r: number, c: number, dark: boolean) => {
    const row = grid[r];
    if (row) row[c] = dark;
  };
  for (let i = 0; i < 15; i++) {
    const bit = ((fmt >>> i) & 1) === 1;
    if (i < 6) setCell(8, i, bit);
    else if (i < 8) setCell(8, i + 1, bit);
    else setCell(8, size - 15 + i, bit);

    if (i < 8) setCell(size - 1 - i, 8, bit);
    else if (i < 9) setCell(15 - i, 8, bit);
    else setCell(14 - i, 8, bit);
  }
  setCell(size - 8, 8, true);

  if (version >= 7) {
    const vbits = computeVersionBits(version);
    for (let i = 0; i < 18; i++) {
      const bit = ((vbits >>> i) & 1) === 1;
      const a = Math.floor(i / 3);
      const b = i % 3;
      setCell(a, size - 11 + b, bit);
      setCell(size - 11 + b, a, bit);
    }
  }
  void isFunc;
}

function applyMask(grid: (boolean | null)[][], isFunc: boolean[][], mask: number): boolean[][] {
  const size = grid.length;
  const out: boolean[][] = Array.from({ length: size }, (_, r) =>
    Array.from({ length: size }, (_, c) => {
      const v = grid[r]?.[c] ?? false;
      if (isFunc[r]?.[c]) return v;
      const flip =
        mask === 0
          ? (r + c) % 2 === 0
          : mask === 1
            ? r % 2 === 0
            : mask === 2
              ? c % 3 === 0
              : (r + c) % 3 === 0;
      return flip ? !v : v;
    }),
  );
  return out;
}

function penaltyScore(m: boolean[][]): number {
  const size = m.length;
  let score = 0;
  for (let r = 0; r < size; r++) {
    let run = 1;
    for (let c = 1; c < size; c++) {
      if (m[r]?.[c] === m[r]?.[c - 1]) {
        run++;
        if (run === 5) score += 3;
        else if (run > 5) score += 1;
      } else {
        run = 1;
      }
    }
  }
  for (let c = 0; c < size; c++) {
    let run = 1;
    for (let r = 1; r < size; r++) {
      if (m[r]?.[c] === m[r - 1]?.[c]) {
        run++;
        if (run === 5) score += 3;
        else if (run > 5) score += 1;
      } else {
        run = 1;
      }
    }
  }
  for (let r = 0; r < size - 1; r++) {
    for (let c = 0; c < size - 1; c++) {
      const v = m[r]?.[c];
      if (v === m[r]?.[c + 1] && v === m[r + 1]?.[c] && v === m[r + 1]?.[c + 1]) {
        score += 3;
      }
    }
  }
  return score;
}

export function encodeQrMatrix(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text);
  const spec = VERSIONS.find((v) => bytes.length <= v.dataBytesCapacity);
  if (!spec) {
    throw new Error("QR payload too long.");
  }

  const size = spec.version * 4 + 17;
  const grid: (boolean | null)[][] = Array.from({ length: size }, () => Array<boolean | null>(size).fill(null));
  const isFunc: boolean[][] = Array.from({ length: size }, () => Array<boolean>(size).fill(false));

  placeFinder(grid, 0, 0);
  placeFinder(grid, 0, size - 7);
  placeFinder(grid, size - 7, 0);

  for (let i = 8; i < size - 8; i++) {
    const dark = i % 2 === 0;
    const r6 = grid[6];
    if (r6) r6[i] = dark;
    const ri = grid[i];
    if (ri) ri[6] = dark;
  }

  const positions = spec.alignPositions;
  for (let i = 0; i < positions.length; i++) {
    for (let j = 0; j < positions.length; j++) {
      const last = positions.length - 1;
      if ((i === 0 && j === 0) || (i === 0 && j === last) || (i === last && j === 0)) {
        continue;
      }
      const r = positions[i];
      const c = positions[j];
      if (r !== undefined && c !== undefined) {
        placeAlignment(grid, r, c);
      }
    }
  }

  // Reserve format info cells & dark module so data placement skips them.
  for (let i = 0; i < 9; i++) {
    const r8 = grid[8];
    if (r8 && r8[i] === null) r8[i] = false;
    const ri = grid[i];
    if (ri && ri[8] === null) ri[8] = false;
  }
  for (let i = size - 8; i < size; i++) {
    const r8 = grid[8];
    if (r8 && r8[i] === null) r8[i] = false;
    const ri = grid[i];
    if (ri && ri[8] === null) ri[8] = false;
  }
  const rDark = grid[size - 8];
  if (rDark) rDark[8] = true;

  if (spec.version >= 7) {
    for (let a = 0; a < 6; a++) {
      for (let b = 0; b < 3; b++) {
        const ra = grid[a];
        if (ra) ra[size - 11 + b] = false;
        const rsb = grid[size - 11 + b];
        if (rsb) rsb[a] = false;
      }
    }
  }

  for (let r = 0; r < size; r++) {
    for (let c = 0; c < size; c++) {
      const fnRow = isFunc[r];
      if (fnRow) fnRow[c] = grid[r]?.[c] !== null;
    }
  }

  const dataWords = encodeDataCodewords(bytes, spec);
  const codewords = interleaveCodewords(dataWords, spec);

  let bitIdx = 0;
  const totalBits = codewords.length * 8;
  let upward = true;
  for (let rightCol = size - 1; rightCol >= 1; rightCol -= 2) {
    if (rightCol === 6) rightCol = 5;
    for (let step = 0; step < size; step++) {
      const r = upward ? size - 1 - step : step;
      for (let dc = 0; dc < 2; dc++) {
        const c = rightCol - dc;
        if (grid[r]?.[c] !== null) continue;
        let bit = false;
        if (bitIdx < totalBits) {
          const word = codewords[Math.floor(bitIdx / 8)] ?? 0;
          bit = ((word >>> (7 - (bitIdx % 8))) & 1) === 1;
          bitIdx++;
        }
        const rowArr = grid[r];
        if (rowArr) rowArr[c] = bit;
      }
    }
    upward = !upward;
  }

  let bestMatrix: boolean[][] | null = null;
  let bestScore = Number.POSITIVE_INFINITY;
  for (const mask of [0, 1, 2, 3]) {
    const candidate = applyMask(grid, isFunc, mask);
    writeFormatAndVersion(candidate, isFunc, spec.version, mask);
    const score = penaltyScore(candidate);
    if (score < bestScore) {
      bestScore = score;
      bestMatrix = candidate;
    }
  }

  return bestMatrix ?? [];
}

export function qrMatrixToSvgPath(matrix: boolean[][]): string {
  const parts: string[] = [];
  for (let r = 0; r < matrix.length; r++) {
    const row = matrix[r];
    if (!row) continue;
    for (let c = 0; c < row.length; c++) {
      if (row[c]) {
        parts.push(`M${c} ${r}h1v1h-1z`);
      }
    }
  }
  return parts.join("");
}
