import { useEffect, useRef, useState } from "react";

export type ConfirmOptions = {
  title: string;
  text: string;
  yes: string; // the action, e.g. "Revoke key"
  no?: string;
  danger?: boolean;
};

type Pending = ConfirmOptions & { resolve: (ok: boolean) => void };
let show: ((p: Pending) => void) | null = null;

/**
 * Ask before a risky action. Resolves true only when the person presses the
 * action button; Escape, Cancel or a click outside all resolve false.
 * Needs <ConfirmHost /> mounted once (the dashboard shell does this).
 */
export function confirm(opts: ConfirmOptions): Promise<boolean> {
  return new Promise((resolve) => {
    if (!show) return resolve(window.confirm(`${opts.title}\n\n${opts.text}`));
    show({ ...opts, resolve });
  });
}

export function ConfirmHost() {
  const [p, setP] = useState<Pending | null>(null);
  const ref = useRef<HTMLDialogElement>(null);
  const body = useRef<HTMLDivElement>(null);

  useEffect(() => {
    show = (next) => setP(next);
    return () => {
      show = null;
    };
  }, []);

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (p && !d.open) {
      d.showModal();
      body.current?.focus(); // focus the card, not a button, so Enter never confirms by accident
    }
    if (!p && d.open) d.close();
  }, [p]);

  function done(ok: boolean) {
    p?.resolve(ok);
    setP(null);
  }

  return (
    <dialog
      ref={ref}
      className="confirm-dialog"
      aria-labelledby="confirm-title"
      aria-describedby="confirm-text"
      onCancel={(e) => {
        e.preventDefault();
        done(false);
      }}
      onClick={(e) => e.target === e.currentTarget && done(false)}
    >
      {p && (
        <div className="confirm-body" ref={body} tabIndex={-1}>
          <h2 id="confirm-title">{p.title}</h2>
          <p id="confirm-text">{p.text}</p>
          <div className="confirm-actions">
            <button type="button" className="btn btn-ghost" onClick={() => done(false)}>
              {p.no ?? "Cancel"}
            </button>
            <button type="button" className={p.danger ? "btn btn-danger" : "btn btn-primary"} onClick={() => done(true)}>
              {p.yes}
            </button>
          </div>
        </div>
      )}
    </dialog>
  );
}
