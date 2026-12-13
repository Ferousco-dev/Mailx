import { useState } from "react";
import { GithubIcon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { startOAuth } from "../lib/session";

/**
 * On the sign-up page pass `terms`: GitHub may then create an account, so the
 * Terms box must be ticked first (`terms.agreed`); `terms.missing()` points the
 * person at the box when it isn't.
 */
export default function GitHubButton({ next, onError, terms }: {
  next: string;
  onError: (m: string) => void;
  terms?: { agreed: boolean; missing: () => void };
}) {
  const [busy, setBusy] = useState(false);
  return (
    <>
      <button
        type="button"
        className="btn btn-ghost auth-github"
        disabled={busy}
        onClick={async () => {
          if (terms && !terms.agreed) {
            terms.missing();
            return;
          }
          setBusy(true);
          try {
            await startOAuth("github", next, terms?.agreed ?? false);
          } catch (e) {
            onError(
              e instanceof ApiError && e.code === "oauth_provider_not_configured"
                ? "GitHub sign-in isn't set up on this server yet."
                : e instanceof ApiError ? e.message : "Could not start GitHub sign-in. Try again.",
            );
            setBusy(false);
          }
        }}
      >
        <Icon icon={GithubIcon} size={19} />
        {busy ? "Opening GitHub..." : "Continue with GitHub"}
      </button>
      <p className="auth-divider">or</p>
    </>
  );
}
