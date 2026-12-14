import qrcode from "qrcode-generator";

/**
 * The dark/light squares of a QR code for `text`, row by row. Drawn in the
 * browser so a secret (like an authenticator key) never leaves the page.
 * Error correction "M" survives a little glare or a scuffed screen.
 */
export function qrMatrix(text: string): boolean[][] {
  const qr = qrcode(0, "M");
  qr.addData(text, "Byte");
  qr.make();
  const n = qr.getModuleCount();
  return Array.from({ length: n }, (_, r) => Array.from({ length: n }, (_, c) => qr.isDark(r, c)));
}
