import { useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { Camera01Icon, CheckmarkBadge01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { PageHead } from "./Shell";
import { Skel, SkelText } from "./Skeleton";
import { Avatar } from "./Avatar";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed, deleteAccount, forgotPassword, logOut, resendVerification } from "../lib/session";
import { confirm } from "./Confirm";
import { CopyButton } from "./parts";
import QrCode from "./QrCode";
import { TeamCard } from "./Team";
import { currentOrg, loadMe, useMe } from "../lib/account";
import { navigate } from "../lib/router";

const msg = (e: unknown) => (e instanceof ApiError ? e.message : "Something went wrong. Try again.");

export default function Settings() {
  const { me } = useMe();
  const org = currentOrg();
  if (!me) {
    return (
      <>
        <PageHead title="Settings" />
        <div className="card" role="status" aria-label="Loading">
          <div className="skel-row"><Skel w={64} h={64} r={999} /><div className="skel-lines"><Skel w="30%" h={16} /><Skel w="45%" /></div></div>
        </div>
        <div className="card"><SkelText lines={2} /></div>
      </>
    );
  }
  const verified = Boolean(me.email_verified_at);
  return (
    <>
      <PageHead title="Settings" />
      <div className="settings">
        <h3 className="settings-group">Account</h3>
        <Profile key={me.id} name={me.name} email={me.email} avatar={me.avatar_url} confirmed={verified} />
        {!verified && me.email_verification_required && <ConfirmEmail email={me.email} />}

        {org && (
          <>
            <h3 className="settings-group">Team</h3>
            <TeamCard key={org.id} orgId={org.id} orgName={org.name} meId={me.id} />
          </>
        )}

        <h3 className="settings-group">Security</h3>
        <section className="card settings-list">
          <Password email={me.email} />
          <TwoStep on={Boolean(me.mfa_enabled)} email={me.email} />
        </section>

        <section className="card settings-list">
          <div className="settings-row">
            <div>
              <h2>Sign out</h2>
              <p className="muted small">End your session on this device.</p>
            </div>
            <button
              type="button"
              className="btn btn-ghost btn-danger-text"
              onClick={async () => {
                if (!(await confirm({ title: "Sign out?", text: "You'll need to sign in again to use the dashboard on this device.", yes: "Sign out" }))) return;
                const ended = await logOut();
                navigate(ended ? "/login" : "/login?signout=incomplete", true);
              }}
            >
              Sign out
            </button>
          </div>
          <DeleteAccount email={me.email} hasPassword={me.has_password !== false} mfaOn={Boolean(me.mfa_enabled)} />
        </section>
      </div>
    </>
  );
}

function Profile({ name: initial, email, avatar, confirmed }: { name: string; email: string; avatar?: string | null; confirmed: boolean }) {
  const [name, setName] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [pic, setPic] = useState<"idle" | "uploading" | "removing">("idle");
  const file = useRef<HTMLInputElement>(null);

  async function choose(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    e.target.value = ""; // picking the same file again still fires
    if (!f) return;
    setError(null);
    if (!["image/png", "image/jpeg", "image/gif"].includes(f.type)) {
      setError("Pick a PNG, JPEG or GIF picture.");
      return;
    }
    if (f.size > 5 * 1024 * 1024) {
      setError("That picture is over 5 MB. Pick a smaller one.");
      return;
    }
    setPic("uploading");
    try {
      await authed("/v1/me/avatar", { method: "PUT", body: f });
      await loadMe(true);
    } catch (err) {
      setError(msg(err));
    } finally {
      setPic("idle");
    }
  }

  async function removePic() {
    if (!(await confirm({ title: "Remove your picture?", text: "Your initials show instead. You can add a picture again any time.", yes: "Remove picture", danger: true }))) return;
    setError(null);
    setPic("removing");
    try {
      await authed("/v1/me/avatar", { method: "DELETE" });
      await loadMe(true);
    } catch (err) {
      setError(msg(err));
    } finally {
      setPic("idle");
    }
  }

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!name.trim()) {
      setError("Your name can't be empty.");
      return;
    }
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      await authed("/v1/me", { method: "PATCH", body: { name: name.trim() } });
      await loadMe(true);
      setSaved(true);
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="card">
      <div className="profile">
        <button type="button" className="profile-pic" onClick={() => file.current?.click()} disabled={pic !== "idle"} aria-label={avatar ? "Change picture" : "Add a picture"}>
          <Avatar name={name || initial} url={avatar} size={72} />
          <span className="profile-pic-cam"><Icon icon={Camera01Icon} size={15} /></span>
        </button>
        <input ref={file} type="file" accept="image/png,image/jpeg,image/gif" hidden onChange={choose} />
        <div className="profile-text">
          <b>
            {initial}
            {confirmed && <span className="verified" role="img" aria-label="Email confirmed" title="Email confirmed"><Icon icon={CheckmarkBadge01Icon} size={18} /></span>}
          </b>
          <span>{email}</span>
          {(avatar || pic !== "idle") && (
            <span className="profile-actions">
              {pic === "uploading" ? (
                <span className="muted small">Uploading...</span>
              ) : (
                <button type="button" className="text-link danger" onClick={removePic} disabled={pic !== "idle"}>
                  {pic === "removing" ? "Removing..." : "Remove picture"}
                </button>
              )}
            </span>
          )}
        </div>
      </div>
      <form className="inline-form" onSubmit={save} noValidate>
        <AuthAlert message={error} />
        <label className="field-label" htmlFor="profile-name">Name</label>
        <div className="combo">
          <input id="profile-name" className="combo-input" value={name} onChange={(e) => { setName(e.target.value); setSaved(false); }} maxLength={100} autoComplete="name" />
          <button className="btn btn-primary" type="submit" disabled={busy}>{busy ? "Saving..." : "Save"}</button>
        </div>
        {saved && <p className="ok-note" role="status">Saved.</p>}
      </form>
    </section>
  );
}

function Password({ email }: { email: string }) {
  const [state, setState] = useState<"idle" | "busy" | "sent">("idle");
  const [error, setError] = useState<string | null>(null);
  return (
    <div className="settings-block">
      <div className="settings-row">
        <div>
          <h2>Password</h2>
          <p className="muted small">{state === "sent" ? `We sent a link to ${email}. It works for 5 minutes.` : "We'll email you a link to set a new one."}</p>
        </div>
        <button
          type="button"
          className="btn btn-ghost"
          disabled={state !== "idle"}
          onClick={async () => {
            setState("busy");
            setError(null);
            try {
              await forgotPassword(email);
              setState("sent");
            } catch (err) {
              setError(msg(err));
              setState("idle");
            }
          }}
        >
          {state === "busy" ? "Sending..." : state === "sent" ? "Link sent" : "Change password"}
        </button>
      </div>
      <AuthAlert message={error} />
    </div>
  );
}

function ConfirmEmail({ email }: { email: string }) {
  const [state, setState] = useState<"idle" | "busy" | "sent">("idle");
  const [error, setError] = useState<string | null>(null);
  return (
    <section className="card settings-list">
      <div className="settings-row">
        <div>
          <h2>Confirm your email</h2>
          <p className="muted small">{state === "sent" ? `Check ${email} for the link.` : "You need to confirm it before you can send."}</p>
        </div>
        <button
          type="button"
          className="btn btn-primary"
          disabled={state !== "idle"}
          onClick={async () => {
            setState("busy");
            setError(null);
            try {
              await resendVerification(email);
              setState("sent");
            } catch (err) {
              setError(msg(err));
              setState("idle");
            }
          }}
        >
          {state === "busy" ? "Sending..." : state === "sent" ? "Sent" : "Send link"}
        </button>
      </div>
      <AuthAlert message={error} />
    </section>
  );
}

/** Two-step sign-in with an authenticator app (TOTP). */
/** Saves backup codes as a text file. Built in the page; nothing is uploaded. */
function downloadBackupCodes(codes: string[], email: string) {
  const text = [
    "MailX backup codes",
    `Account: ${email}`,
    `Made: ${new Date().toISOString().slice(0, 10)}`,
    "",
    "Each code works once. Use one if you lose your authenticator app.",
    "",
    ...codes,
    "",
  ].join("\n");
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = "mailx-backup-codes.txt";
  document.body.appendChild(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function TwoStep({ on, email }: { on: boolean; email: string }) {
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string; backup_codes: string[] } | null>(null);
  const [saved, setSaved] = useState<string[] | null>(null);
  const [code, setCode] = useState("");
  const [disableCode, setDisableCode] = useState("");
  const [password, setPassword] = useState("");
  const [turningOff, setTurningOff] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function start() {
    setBusy(true);
    setError(null);
    try {
      setSetup(await authed("/v1/auth/mfa/enroll", { method: "POST" }));
    } catch (err) {
      setError(err instanceof ApiError && err.code === "mfa_not_configured" ? "Two-step sign-in isn't available on this server yet." : msg(err));
    } finally {
      setBusy(false);
    }
  }

  async function finish(e: FormEvent) {
    e.preventDefault();
    if (!/^\d{6}$/.test(code.trim())) return setError("Enter the 6-digit code from your app.");
    setBusy(true);
    setError(null);
    try {
      await authed("/v1/auth/mfa/confirm", { method: "POST", body: { code: code.trim() } });
      // Two-step is on now: hand over the backup codes as a file right away.
      const codes = setup?.backup_codes ?? [];
      if (codes.length) downloadBackupCodes(codes, email);
      setSaved(codes);
      setSetup(null);
      setCode("");
      await loadMe(true);
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(false);
    }
  }

  async function turnOff(e: FormEvent) {
    e.preventDefault();
    if (!password) return setError("Enter your password to turn it off.");
    if (!disableCode.trim()) return setError("Enter your 6-digit code or a backup code.");
    if (!(await confirm({ title: "Turn off two-step sign-in?", text: "Signing in will only need your password. Your backup codes stop working.", yes: "Turn off", danger: true }))) return;
    setBusy(true);
    setError(null);
    try {
      await authed("/v1/auth/mfa/disable", { method: "POST", body: { password, code: disableCode.trim() } });
      setPassword("");
      setDisableCode("");
      setTurningOff(false);
      await loadMe(true);
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(false);
    }
  }

  const grouped = (s: string) => s.replace(/(.{4})/g, "$1 ").trim();

  return (
    <div className="settings-block">
      <div className="settings-row">
        <div>
          <h2>
            Two-step sign-in <span className={on ? "status is-ok" : "status"}>{on ? "On" : "Off"}</span>
          </h2>
          <p className="muted small">Ask for a code from an authenticator app when you sign in.</p>
        </div>
        {!setup && !turningOff && !saved && (
          on ? (
            <button type="button" className="btn btn-ghost btn-danger-text" onClick={() => setTurningOff(true)}>Turn off</button>
          ) : (
            <button type="button" className="btn btn-ghost" onClick={start} disabled={busy}>{busy ? "Starting..." : "Turn on"}</button>
          )
        )}
      </div>

      {setup && (
        <div className="twostep">
          <ol className="twostep-steps">
            <li>
              <b>Scan this with your authenticator app.</b>
              <span>Google Authenticator, 1Password, Authy or any app that makes 6-digit codes.</span>
              <QrCode text={setup.otpauth_uri} label="QR code to add MailX to your authenticator app" />
              <span>Can't scan it? Copy this key into the app, or <a className="text-link" href={setup.otpauth_uri}>open it in the app</a> on this device.</span>
              <span className="secret"><code>{grouped(setup.secret)}</code><CopyButton text={setup.secret} what="key" /></span>
            </li>
            <li>
              <b>Enter the code your app shows.</b>
              <span>We'll download your backup codes as soon as it's on.</span>
              <form className="combo" onSubmit={finish} noValidate>
                <input className="combo-input" inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))} placeholder="6-digit code" aria-label="Code from your app" />
                <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{busy ? "Checking..." : "Turn on"}</button>
              </form>
            </li>
          </ol>
          <button type="button" className="text-link" onClick={() => { setSetup(null); setError(null); }}>Cancel</button>
        </div>
      )}

      {saved && (
        <div className="twostep">
          <p className="settings-note">Two-step sign-in is on. Your backup codes were saved to your downloads as mailx-backup-codes.txt.</p>
          <p className="muted small">Keep them somewhere safe. Each one works once if you lose your phone. You won't see them again after you leave this page.</p>
          <span className="backup"><ul className="backup-codes">{saved.map((c) => <li key={c}><code>{c}</code></li>)}</ul><CopyButton text={saved.join("\n")} what="backup codes" /></span>
          <div className="row-actions">
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => downloadBackupCodes(saved, email)}>Download again</button>
            <button type="button" className="btn btn-primary btn-sm" onClick={() => setSaved(null)}>Done</button>
          </div>
        </div>
      )}

      {turningOff && (
        <form className="combo" onSubmit={turnOff} noValidate>
          <input className="combo-input" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="Your password" aria-label="Your password" />
          <input className="combo-input" autoComplete="one-time-code" value={disableCode} onChange={(e) => setDisableCode(e.target.value)} placeholder="6-digit or backup code" aria-label="Code from your app or backup code" />
          <button type="submit" className="btn btn-danger btn-sm" disabled={busy}>{busy ? "Turning off..." : "Turn off"}</button>
          <button type="button" className="btn btn-ghost btn-sm" onClick={() => { setTurningOff(false); setDisableCode(""); setError(null); }}>Keep on</button>
        </form>
      )}
      <AuthAlert message={error} />
    </div>
  );
}

function DeleteAccount({ email, hasPassword, mfaOn }: { email: string; hasPassword: boolean; mfaOn: boolean }) {
  const [open, setOpen] = useState(false);
  const [confirmEmail, setConfirmEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (confirmEmail.trim().toLowerCase() !== email.trim().toLowerCase()) {
      return setError("Type your email address to confirm.");
    }
    if (hasPassword && !password) {
      return setError("Enter your password to confirm.");
    }
    if (mfaOn && !code.trim()) {
      return setError("Enter the code from your authenticator app or a backup code.");
    }
    if (!(await confirm({
      title: "Delete your account?",
      text: "Your account will be deleted for good in 30 days. You won't be able to sign in. We'll email you a link in case you change your mind.",
      yes: "Delete account",
      danger: true,
    }))) return;

    setBusy(true);
    setError(null);
    try {
      await deleteAccount(confirmEmail.trim(), password, code.trim());
      navigate("/login?deleted=1", true);
    } catch (err) {
      setError(msg(err));
      setBusy(false);
    }
  }

  return (
    <div className="settings-block">
      <div className="settings-row">
        <div>
          <h2>Delete account</h2>
          <p className="muted small">Your account will be deleted for good in 30 days. You won't be able to sign in.</p>
        </div>
        {!open && (
          <button type="button" className="btn btn-ghost btn-danger-text" onClick={() => { setOpen(true); setError(null); }}>
            Delete account
          </button>
        )}
      </div>

      {open && (
        <form className="inline-form" onSubmit={submit} noValidate>
          <AuthAlert message={error} />
          <label className="field-label" htmlFor="delete-email">Type {email} to confirm</label>
          <input
            id="delete-email"
            className="field-plain"
            type="email"
            autoComplete="off"
            placeholder={email}
            value={confirmEmail}
            onChange={(e) => setConfirmEmail(e.target.value)}
          />
          {hasPassword && (
            <>
              <label className="field-label" htmlFor="delete-password">Password</label>
              <input
                id="delete-password"
                className="field-plain"
                type="password"
                autoComplete="current-password"
                placeholder="Your password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </>
          )}
          {mfaOn && (
            <>
              <label className="field-label" htmlFor="delete-mfa">Two-step code</label>
              <input
                id="delete-mfa"
                className="field-plain"
                type="text"
                autoComplete="one-time-code"
                placeholder="6-digit app code or backup code"
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
            </>
          )}
          <div className="row-actions">
            <button type="submit" className="btn btn-danger btn-sm" disabled={busy}>
              {busy ? "Deleting..." : "Delete account"}
            </button>
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              onClick={() => { setOpen(false); setConfirmEmail(""); setPassword(""); setCode(""); setError(null); }}
            >
              Cancel
            </button>
          </div>
        </form>
      )}
    </div>
  );
}
