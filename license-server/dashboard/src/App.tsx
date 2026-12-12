import { useEffect, useState } from "react";
import { api, session, setUnauthorizedHandler } from "./api";
import { Activity, Devices, Licenses, Overview } from "./pages";
import { Icon } from "./ui";

const PAGES = [
  { id: "overview", label: "Overview", icon: "grid" },
  { id: "licenses", label: "Licenses", icon: "key" },
  { id: "devices", label: "Devices", icon: "monitor" },
  { id: "activity", label: "Activity", icon: "pulse" },
] as const;
type Page = (typeof PAGES)[number]["id"];

const pageFromHash = (): Page => {
  const h = location.hash.slice(1);
  return (PAGES.find((p) => p.id === h)?.id ?? "overview") as Page;
};

export function App() {
  const [signedIn, setSignedIn] = useState(!!session.get());
  const [page, setPage] = useState<Page>(pageFromHash);

  useEffect(() => {
    setUnauthorizedHandler(() => setSignedIn(false));
    const h = () => setPage(pageFromHash());
    window.addEventListener("hashchange", h);
    return () => window.removeEventListener("hashchange", h);
  }, []);

  if (!signedIn) return <Login onDone={() => setSignedIn(true)} />;

  const go = (p: string) => (location.hash = p);
  return (
    <div className="app">
      <aside className="sidebar">
        <div className="brand">
          <span className="logo">
            <Icon name="check" size={14} />
          </span>
          <div>
            <strong>Skillshare Offline</strong>
            <small>License admin</small>
          </div>
        </div>
        <nav>
          {PAGES.map((p) => (
            <a key={p.id} href={`#${p.id}`} className={page === p.id ? "on" : ""}>
              <Icon name={p.icon} />
              {p.label}
            </a>
          ))}
        </nav>
        <button
          type="button"
          className="signout"
          onClick={() => {
            session.clear();
            setSignedIn(false);
          }}
        >
          <Icon name="logout" /> Sign out
        </button>
      </aside>
      <main className="main">
        {page === "overview" && <Overview go={go} />}
        {page === "licenses" && <Licenses />}
        {page === "devices" && <Devices />}
        {page === "activity" && <Activity />}
      </main>
    </div>
  );
}

function Login({ onDone }: { onDone: () => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <div className="login">
      <form
        className="login-card"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            const { token } = await api.login(password);
            session.set(token);
            onDone();
          } catch (err) {
            setError((err as Error).message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <span className="logo big">
          <Icon name="check" size={18} />
        </span>
        <h1>License admin</h1>
        <p className="muted">Sign in to manage Skillshare Offline licenses.</p>
        <input
          type="password"
          autoFocus
          placeholder="Admin password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          autoComplete="current-password"
        />
        <button type="submit" className="btn btn-primary" disabled={busy || !password}>
          {busy ? "Signing in…" : "Sign in"}
        </button>
        {error && <p className="error">{error}</p>}
      </form>
    </div>
  );
}
