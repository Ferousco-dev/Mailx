import { useMemo } from "react";
import { qrMatrix } from "../lib/qr";

/** A QR code as plain SVG squares, with the quiet border scanners need. */
export default function QrCode({ text, label, size = 184 }: { text: string; label: string; size?: number }) {
  const cells = useMemo(() => qrMatrix(text), [text]);
  const quiet = 4;
  const n = cells.length + quiet * 2;
  let d = "";
  cells.forEach((row, r) => row.forEach((on, c) => { if (on) d += `M${c + quiet} ${r + quiet}h1v1h-1z`; }));
  return (
    <svg className="qr" viewBox={`0 0 ${n} ${n}`} width={size} height={size} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={n} height={n} fill="#fff" />
      <path d={d} fill="#0b0b0c" />
    </svg>
  );
}
