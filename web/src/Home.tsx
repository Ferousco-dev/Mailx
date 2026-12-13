import AuthLayout from "./auth/AuthLayout";
import { currentHuman, logOut } from "./lib/session";
import { navigate } from "./lib/router";

// Placeholder until the dashboard lands: proves the session works.
export default function Home() {
  const human = currentHuman();
  return (
    <AuthLayout title={`Hi ${human?.name ?? "there"}`} intro={<>Signed in as <b>{human?.email}</b>. The dashboard is coming next.</>}>
      <div className="auth-form">
        <button
          className="btn btn-ghost auth-submit"
          type="button"
          onClick={async () => {
            await logOut();
            navigate("/login", true);
          }}
        >
          Sign out
        </button>
      </div>
    </AuthLayout>
  );
}
