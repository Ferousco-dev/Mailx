import { useState, type InputHTMLAttributes, type ReactNode } from "react";
import { Alert02Icon, ViewIcon, ViewOffIcon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";

type FieldProps = Omit<InputHTMLAttributes<HTMLInputElement>, "id"> & {
  id: string;
  label: string;
  error?: string;
  hint?: string;
};

export function TextField({ id, label, error, hint, ...input }: FieldProps) {
  const describedBy = error ? `${id}-error` : hint ? `${id}-hint` : undefined;
  return (
    <div className="auth-field">
      <label className="sr-only" htmlFor={id}>{label}</label>
      <input id={id} className={`auth-input${error ? " is-error" : ""}`} aria-invalid={Boolean(error)} aria-describedby={describedBy} {...input} />
      <FieldMessage id={id} error={error} hint={hint} />
    </div>
  );
}

export function PasswordField({ id, label, error, hint, ...input }: FieldProps) {
  const [visible, setVisible] = useState(false);
  const describedBy = error ? `${id}-error` : hint ? `${id}-hint` : undefined;
  return (
    <div className="auth-field">
      <label className="sr-only" htmlFor={id}>{label}</label>
      <div className="auth-password">
        <input
          id={id}
          type={visible ? "text" : "password"}
          className={`auth-input auth-input-password${error ? " is-error" : ""}`}
          aria-invalid={Boolean(error)}
          aria-describedby={describedBy}
          {...input}
        />
        <button
          type="button"
          className="auth-eye"
          aria-label={visible ? "Hide password" : "Show password"}
          aria-pressed={visible}
          onClick={() => setVisible((v) => !v)}
        >
          <Icon icon={visible ? ViewOffIcon : ViewIcon} size={18} />
        </button>
      </div>
      <FieldMessage id={id} error={error} hint={hint} />
    </div>
  );
}

function FieldMessage({ id, error, hint }: { id: string; error?: string; hint?: string }) {
  if (error) return <p id={`${id}-error`} className="auth-field-error">{error}</p>;
  if (hint) return <p id={`${id}-hint`} className="auth-field-hint">{hint}</p>;
  return null;
}

export function AuthAlert({ message, children }: { message: string | null; children?: ReactNode }) {
  if (!message) return null;
  return (
    <div className="auth-alert" role="alert">
      <Icon icon={Alert02Icon} size={18} />
      <div>
        <p>{message}</p>
        {children}
      </div>
    </div>
  );
}
