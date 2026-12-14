import { test } from "node:test";
import assert from "node:assert/strict";
import { qrMatrix } from "../src/lib/qr.ts";

// The authenticator QR is drawn in the page. Check it is a real QR grid:
// square, a valid size, and the three corner finder squares in place.
// (Decoding was checked against a QR reader when this was written.)
const URI = "otpauth://totp/MailX:demo%40mailx.test?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=MailX";

function finderAt(m, r, c) {
  for (let i = 0; i < 7; i++) for (let j = 0; j < 7; j++) {
    const ring = i === 0 || i === 6 || j === 0 || j === 6;
    const core = i >= 2 && i <= 4 && j >= 2 && j <= 4;
    if (m[r + i][c + j] !== (ring || core)) return false;
  }
  return true;
}

test("qrMatrix makes a valid QR grid for an authenticator link", () => {
  const m = qrMatrix(URI);
  const n = m.length;
  assert.ok(n >= 21 && (n - 17) % 4 === 0, `bad size ${n}`);
  assert.ok(m.every((row) => row.length === n), "not square");
  assert.ok(finderAt(m, 0, 0) && finderAt(m, 0, n - 7) && finderAt(m, n - 7, 0), "corner squares missing");
  assert.deepEqual(qrMatrix(URI), m, "same text must give the same code");
  assert.notDeepEqual(qrMatrix(URI.replace("JBSW", "KBSW")), m, "different secret must change the code");
});
