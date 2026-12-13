import type { ReactNode } from "react";
import Wordmark from "../components/Wordmark";

type Props = { title: ReactNode; intro?: ReactNode; children: ReactNode; footer?: ReactNode; mark?: ReactNode };

export default function AuthLayout({ title, intro, children, footer, mark }: Props) {
  return (
    <div className="auth">
      <a className="skip" href="#main">Skip to content</a>
      <header className="auth-top">
        <Wordmark />
      </header>
      <main id="main" className="auth-main">
        <div className="auth-column">
          {mark}
          <h1 className="auth-title">{title}</h1>
          {intro && <p className="auth-intro">{intro}</p>}
          {children}
          {footer && <p className="auth-switch">{footer}</p>}
        </div>
      </main>
    </div>
  );
}
