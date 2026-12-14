import { useState, type FormEvent } from "react";
import { Mail01Icon, UserAdd01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { SkelText } from "./Skeleton";
import { Avatar } from "./Avatar";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { confirm } from "./Confirm";
import { shortDate } from "./types";
import { loadMe, orgApi, useApi } from "../lib/account";
import Link from "../components/Link";
import type { Usage } from "./types";
import { looksLikeEmail } from "../lib/email";

const msg = (e: unknown) => (e instanceof ApiError ? e.message : "Something went wrong. Try again.");

type Member = { human_id: string; name: string; email: string; avatar_url?: string | null; role: string; joined_at: string };
type Invite = { id: string; email: string; expires_at: string; created_at: string };

/** Workspace name, people and invitations. Owners can change them; others see them. */
/** Workspace name, people and invitations, shown in Settings. Owners change them; others see them. */
export function TeamCard({ orgId, orgName, meId }: { orgId: string; orgName: string; meId: string }) {
  const members = useApi(() => authed<{ data: Member[] }>(`/v1/orgs/${orgId}/members`), [orgId]);
  const owner = members.data?.data.find((m) => m.human_id === meId)?.role === "owner";
  const invites = useApi(() => (owner ? authed<{ data: Invite[] }>(`/v1/orgs/${orgId}/invites`) : Promise.resolve({ data: [] as Invite[] })), [orgId, owner]);
  const usage = useApi(() => orgApi<Usage>("/v1/usage"), [orgId]);
  // Free allows one member (the server refuses invites: billing.Plans). Lock the
  // people list only while it is just you, so nobody loses sight of people
  // already in the workspace.
  const alone = (members.data?.data.length ?? 0) <= 1 && (invites.data?.data.length ?? 0) === 0;
  const locked = Boolean(usage.data?.metered && usage.data.plan === "free" && members.data && alone);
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

      <div className={`settings-block${locked ? " is-locked" : ""}`}>
        <h2>People</h2>
        <div className="lock-body" {...(locked ? { "aria-hidden": true, inert: "" } : {})}>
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
        {locked && (
          <div className="lock-cta">
            <b>Invite your team</b>
            <span>Pay as you go lets up to 10 people share this workspace.</span>
            <Link className="btn btn-primary btn-sm" to="/billing">Upgrade to pay as you go</Link>
          </div>
        )}
      </div>
      {note && <p className="settings-note">{note}</p>}
      <AuthAlert message={error} />
    </section>
  );
}

