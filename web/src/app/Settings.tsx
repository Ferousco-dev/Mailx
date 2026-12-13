import { useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { Camera01Icon, CheckmarkBadge01Icon, Mail01Icon, UserAdd01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { PageHead } from "./Shell";
import { Skel, SkelText } from "./Skeleton";
import { Avatar } from "./Avatar";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed, deleteAccount, forgotPassword, logOut, resendVerification } from "../lib/session";
import { confirm } from "./Confirm";
import { CopyButton } from "./parts";
import { shortDate } from "./types";
import { currentOrg, loadMe, useApi, useMe } from "../lib/account";
import { navigate } from "../lib/router";
import { looksLikeEmail } from "../lib/email";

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
            <h3 className="settings-group">Workspace</h3>
            <Team key={org.id} orgId={org.id} orgName={org.name} meId={me.id} />
          </>
        )}

        <h3 className="settings-group">Security</h3>
        <section className="card settings-list">
          <Password email={me.email} />
          <TwoStep on={Boolean(me.mfa_enabled)} />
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

type Member = { human_id: string; name: string; email: string; avatar_url?: string | null; role: string; joined_at: string };
type Invite = { id: string; email: string; expires_at: string; created_at: string };

/** Workspace name, people and invitations. Owners can change them; others see them. */
function Team({ orgId, orgName, meId }: { orgId: string; orgName: string; meId: string }) {
  const members = useApi(() => authed<{ data: Member[] }>(`/v1/orgs/${orgId}/members`), [orgId]);
  const owner = members.data?.data.find((m) => m.human_id === meId)?.role === "owner";
  const invites = useApi(() => (owner ? authed<{ data: Invite[] }>(`/v1/orgs/${orgId}/invites`) : Promise.resolve({ data: [] as Invite[] })), [orgId, owner]);
  const [name, setName] = useState(orgName);
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState<"name" | "invite" | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function rename(e: FormEvent) {
    e.preventDefault();
    if (!name.trim()) return setError("The workspace needs a name.");
    setBusy("name");
    setError(null);
    setNote(null);
    try {
      await authed(`/v1/orgs/${orgId}`, { method: "PATCH", body: { name: name.trim() } });
      await loadMe(true);
      setNote("Workspace name saved.");
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(null);
    }
  }

  async function invite(e: FormEvent) {
    e.preventDefault();
    if (!looksLikeEmail(email)) return setError("Enter the email address of the person to invite.");
    setBusy("invite");
    setError(null);
    setNote(null);
    try {
      await authed(`/v1/orgs/${orgId}/invites`, { method: "POST", body: { email: email.trim() } });
      setNote(`Invite sent to ${email.trim()}.`);
      setEmail("");
      invites.reload();
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(null);
    }
  }

  async function removeMember(m: Member) {
    if (!(await confirm({ title: `Remove ${m.name || m.email}?`, text: "They lose access to this workspace at once. You can invite them again later.", yes: "Remove", danger: true }))) return;
    setError(null);
    try {
      await authed(`/v1/orgs/${orgId}/members/${m.human_id}`, { method: "DELETE" });
      members.reload();
    } catch (err) {
      setError(msg(err));
    }
  }

  async function cancelInvite(i: Invite) {
    if (!(await confirm({ title: "Cancel this invite?", text: `The link sent to ${i.email} stops working.`, yes: "Cancel invite", no: "Keep it", danger: true }))) return;
    setError(null);
    try {
      await authed(`/v1/orgs/${orgId}/invites/${i.id}`, { method: "DELETE" });
      invites.reload();
    } catch (err) {
      setError(msg(err));
    }
  }

  return (
    <section className="card settings-list">
      <div className="settings-block">
        <h2>Workspace name</h2>
        <p className="muted small">Your domains, keys and emails belong to it.</p>
        {owner ? (
          <form className="combo" onSubmit={rename} noValidate>
            <input className="combo-input" value={name} onChange={(e) => setName(e.target.value)} aria-label="Workspace name" maxLength={200} />
            <button type="submit" className="btn btn-primary btn-sm" disabled={busy === "name"}>{busy === "name" ? "Saving..." : "Save"}</button>
          </form>
        ) : (
          <b className="settings-value">{orgName}</b>
        )}
      </div>

      <div className="settings-block">
        <h2>People</h2>
        {!members.data && !members.error && <SkelText lines={2} />}
        {members.error && <p className="empty">{members.error}</p>}
        {members.data && (
          <ul className="people">
            {members.data.data.map((m) => (
              <li key={m.human_id}>
                <Avatar name={m.name || m.email} url={m.avatar_url} size={36} />
                <span className="people-text">
                  <b>{m.name || m.email}{m.human_id === meId && <span className="muted"> (you)</span>}</b>
                  <span>{m.email}</span>
                </span>
                <span className="status">{m.role === "owner" ? "Owner" : "Member"}</span>
                {owner && m.human_id !== meId && (
                  <button type="button" className="btn btn-ghost btn-sm btn-danger-text" onClick={() => removeMember(m)}>Remove</button>
                )}
              </li>
            ))}
            {(invites.data?.data ?? []).map((i) => (
              <li key={i.id} className="is-invite">
                <span className="avatar people-pending" style={{ width: 36, height: 36 }} aria-hidden="true"><Icon icon={Mail01Icon} size={16} /></span>
                <span className="people-text">
                  <b>{i.email}</b>
                  <span>Invited {shortDate(i.created_at)}</span>
                </span>
                <span className="status is-wait">Invited</span>
                <button type="button" className="btn btn-ghost btn-sm btn-danger-text" onClick={() => cancelInvite(i)}>Cancel</button>
              </li>
            ))}
          </ul>
        )}
        {owner && (
          <form className="combo" onSubmit={invite} noValidate>
            <span className="combo-lead"><Icon icon={UserAdd01Icon} size={18} /></span>
            <input className="combo-input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="Invite by email" aria-label="Email to invite" autoComplete="off" />
            <button type="submit" className="btn btn-primary btn-sm" disabled={busy === "invite"}>{busy === "invite" ? "Sending..." : "Invite"}</button>
          </form>
        )}
      </div>
      {note && <p className="settings-note">{note}</p>}
      <AuthAlert message={error} />
    </section>
  );
}

/** Two-step sign-in with an authenticator app (TOTP). */
function TwoStep({ on }: { on: boolean }) {
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string; backup_codes: string[] } | null>(null);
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
        {!setup && !turningOff && (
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
              <b>Add MailX to your authenticator app.</b>
              <span>Type this key in, or <a className="text-link" href={setup.otpauth_uri}>open it in the app</a> on this device.</span>
              <span className="secret"><code>{grouped(setup.secret)}</code><CopyButton text={setup.secret} what="key" /></span>
            </li>
            <li>
              <b>Save your backup codes.</b>
              <span>Each one works once if you lose your phone. You won't see them again.</span>
              <span className="backup"><ul className="backup-codes">{setup.backup_codes.map((c) => <li key={c}><code>{c}</code></li>)}</ul><CopyButton text={setup.backup_codes.join("\n")} what="backup codes" /></span>
            </li>
            <li>
              <b>Enter the code your app shows.</b>
              <form className="combo" onSubmit={finish} noValidate>
                <input className="combo-input" inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))} placeholder="6-digit code" aria-label="Code from your app" />
                <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{busy ? "Checking..." : "Turn on"}</button>
              </form>
            </li>
          </ol>
          <button type="button" className="text-link" onClick={() => { setSetup(null); setError(null); }}>Cancel</button>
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
            className="input"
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
                className="input"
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
                className="input"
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
