import { useRef, type ClipboardEvent, type KeyboardEvent } from "react";

type Props = {
  id: string;
  label: string;
  value: string;
  onChange: (v: string) => void;
  /** Box counts per group, e.g. [4, 4] for XXXX-XXXX or [3, 3] for a 6-digit code. */
  groups: number[];
  kind: "letters" | "digits";
  error?: boolean;
  autoFocus?: boolean;
  onComplete?: (v: string) => void;
};

const clean = (s: string, kind: Props["kind"]) =>
  (kind === "digits" ? s.replace(/\D/g, "") : s.toUpperCase().replace(/[^A-Z]/g, ""));

/** One box per character, in groups, like a one-time code. */
export default function CodeInput({ id, label, value, onChange, groups, kind, error, autoFocus, onComplete }: Props) {
  const total = groups.reduce((a, b) => a + b, 0);
  const refs = useRef<(HTMLInputElement | null)[]>([]);
  // The latest value, read by onFocus before React re-renders.
  const latest = useRef(value);
  latest.current = value;
  const chars = value.padEnd(total, " ").slice(0, total).split("");

  function set(next: string, focusAt: number) {
    const v = next.slice(0, total);
    latest.current = v;
    onChange(v);
    refs.current[Math.min(focusAt, total - 1)]?.focus();
    if (v.length === total) onComplete?.(v);
  }

  function type(i: number, raw: string) {
    let got = clean(raw, kind);
    if (!got) return;
    // Typing into a filled box whose text was not selected gives old+new:
    // keep only the new character.
    if (i < value.length && got.length === 2) got = got[0] === value[i] ? got[1] : got[0];
    // Replace from i, and keep whatever already follows the typed part.
    set(value.slice(0, i) + got + value.slice(i + got.length), i + got.length);
  }

  function key(i: number, e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Backspace") {
      e.preventDefault();
      const at = value.length > i ? i : Math.max(0, i - 1);
      latest.current = value.slice(0, at) + value.slice(at + 1); // the rest moves up a box
      onChange(latest.current);
      refs.current[at]?.focus();
    } else if (e.key === "ArrowLeft" && i > 0) refs.current[i - 1]?.focus();
    else if (e.key === "ArrowRight" && i < Math.min(value.length, total - 1)) refs.current[i + 1]?.focus();
  }

  function paste(e: ClipboardEvent<HTMLInputElement>) {
    e.preventDefault();
    const got = clean(e.clipboardData.getData("text"), kind);
    if (got) set(got, got.length);
  }

  let n = 0;
  return (
    <div className={`code${error ? " is-error" : ""}`} role="group" aria-labelledby={`${id}-label`}>
      <span id={`${id}-label`} className="sr-only">{label}</span>
      {groups.map((size, g) => (
        <div className="code-group" key={g}>
          {g > 0 && <span className="code-sep" aria-hidden="true" />}
          {Array.from({ length: size }, () => {
            const i = n++;
            const filled = chars[i] !== " ";
            return (
              <input
                key={i}
                ref={(el) => {
                  refs.current[i] = el;
                }}
                id={i === 0 ? id : undefined}
                className={`code-box${filled ? " is-filled" : ""}`}
                value={filled ? chars[i] : ""}
                onChange={(e) => type(i, e.target.value)}
                onKeyDown={(e) => key(i, e)}
                onPaste={paste}
                onFocus={(e) => {
                  // Always type into the first empty box.
                  const len = latest.current.length;
                  if (i > len) refs.current[Math.min(len, total - 1)]?.focus();
                  else e.target.select();
                }}
                inputMode={kind === "digits" ? "numeric" : "text"}
                autoComplete={i === 0 ? "one-time-code" : "off"}
                autoCapitalize="characters"
                spellCheck={false}
                autoFocus={autoFocus && i === 0}
                aria-label={`${label}, character ${i + 1} of ${total}`}
                maxLength={total}
              />
            );
          })}
        </div>
      ))}
    </div>
  );
}
