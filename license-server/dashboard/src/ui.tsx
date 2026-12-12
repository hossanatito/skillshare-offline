import { type ReactNode, createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { DisplayStatus } from "./api";

// ---- icons: a handful of strokes, 16px ----

const PATHS: Record<string, string> = {
  grid: "M3 3h4v4H3zM9 3h4v4H9zM3 9h4v4H3zM9 9h4v4H9z",
  key: "M10 2.5a3.5 3.5 0 1 0 2 6.4l1 1v1.6h1.6V13H13l-.9-.9M6.6 7.6 2.5 11.7v1.8h1.8l.7-.7v-1.3h1.3l1.2-1.2",
  monitor: "M2 3h12v8H2zM6 14h4M8 11v3",
  pulse: "M1.5 8h3l2-5 3 10 2-5h3",
  plus: "M8 3v10M3 8h10",
  search: "M7 12A5 5 0 1 0 7 2a5 5 0 0 0 0 10zM14 14l-3.5-3.5",
  copy: "M5 5h8v8H5zM3 11V3h8",
  check: "M3 8.5 6.5 12 13 4.5",
  x: "M4 4l8 8M12 4l-8 8",
  logout: "M6 14H3V2h3M10 11l3-3-3-3M13 8H6",
  more: "M3.5 8h.01M8 8h.01M12.5 8h.01",
  refresh: "M13 3v3.5H9.5M3 13V9.5h3.5M12.4 6.2A5 5 0 0 0 3.6 5M3.6 9.8a5 5 0 0 0 8.8 1.2",
};

export function Icon({ name, size = 16 }: { name: keyof typeof PATHS | string; size?: number }) {
  return (
    <svg
      className="icon"
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={PATHS[name]} />
    </svg>
  );
}

// ---- badges ----

const STATUS_LABEL: Record<string, string> = {
  active: "Active",
  expired: "Expired",
  suspended: "Suspended",
  revoked: "Revoked",
  unused: "Not activated",
};

export function StatusBadge({ status }: { status: DisplayStatus | "unused" }) {
  return (
    <span className={`badge badge-${status}`}>
      <span className="dot" />
      {STATUS_LABEL[status] ?? status}
    </span>
  );
}

// ---- copy to clipboard ----

export function CopyButton({ text, label }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className="btn btn-ghost btn-icon"
      title={label ?? "Copy"}
      onClick={async (e) => {
        e.stopPropagation();
        await navigator.clipboard.writeText(text);
        setDone(true);
        setTimeout(() => setDone(false), 1200);
      }}
    >
      <Icon name={done ? "check" : "copy"} size={14} />
    </button>
  );
}

// ---- segmented control ----

export function Segmented<T extends string>({
  value,
  options,
  onChange,
}: {
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
}) {
  return (
    <div className="segmented" role="radiogroup">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          className={value === o.value ? "on" : ""}
          onClick={() => onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

// ---- usage meter ----

export function Meter({ used, limit }: { used: number; limit: number | null }) {
  if (limit === null) return <span className="muted">{used} · unlimited</span>;
  const pct = limit === 0 ? 100 : Math.min(100, (used / limit) * 100);
  const tone = pct >= 100 ? "full" : pct >= 80 ? "high" : "";
  return (
    <div className="meter-wrap">
      <div className={`meter ${tone}`}>
        <div style={{ width: `${pct}%` }} />
      </div>
      <span className="num">
        {used}/{limit}
      </span>
    </div>
  );
}

// ---- overlays ----

function useEscape(onClose: () => void) {
  useEffect(() => {
    const h = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [onClose]);
}

export function Modal({
  title,
  onClose,
  children,
  footer,
  width = 520,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  width?: number;
}) {
  useEscape(onClose);
  return createPortal(
    <div className="overlay" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="modal" style={{ width }} role="dialog" aria-modal="true" aria-label={title}>
        <header>
          <h2>{title}</h2>
          <button type="button" className="btn btn-ghost btn-icon" onClick={onClose} aria-label="Close">
            <Icon name="x" />
          </button>
        </header>
        <div className="modal-body">{children}</div>
        {footer && <footer>{footer}</footer>}
      </div>
    </div>,
    document.body,
  );
}

export function Drawer({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  useEscape(onClose);
  return createPortal(
    <div className="overlay overlay-drawer" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <aside className="drawer" role="dialog" aria-modal="true">
        {children}
      </aside>
    </div>,
    document.body,
  );
}

// ---- confirm and toasts, through context ----

interface ConfirmOptions {
  title: string;
  body: string;
  action: string;
  danger?: boolean;
}

interface Ui {
  confirm: (o: ConfirmOptions) => Promise<boolean>;
  toast: (message: string, tone?: "ok" | "bad") => void;
}

const UiContext = createContext<Ui>({ confirm: async () => false, toast: () => {} });
export const useUi = () => useContext(UiContext);

export function UiProvider({ children }: { children: ReactNode }) {
  const [pending, setPending] = useState<(ConfirmOptions & { resolve: (v: boolean) => void }) | null>(null);
  const [toasts, setToasts] = useState<{ id: number; message: string; tone: "ok" | "bad" }[]>([]);
  const next = useRef(0);

  const confirm = useCallback(
    (o: ConfirmOptions) => new Promise<boolean>((resolve) => setPending({ ...o, resolve })),
    [],
  );
  const toast = useCallback((message: string, tone: "ok" | "bad" = "ok") => {
    const id = ++next.current;
    setToasts((t) => [...t, { id, message, tone }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), 3200);
  }, []);
  const close = (v: boolean) => {
    pending?.resolve(v);
    setPending(null);
  };

  return (
    <UiContext.Provider value={{ confirm, toast }}>
      {children}
      {pending && (
        <Modal
          title={pending.title}
          onClose={() => close(false)}
          width={420}
          footer={
            <>
              <button type="button" className="btn" onClick={() => close(false)}>
                Cancel
              </button>
              <button
                type="button"
                autoFocus
                className={`btn ${pending.danger ? "btn-danger" : "btn-primary"}`}
                onClick={() => close(true)}
              >
                {pending.action}
              </button>
            </>
          }
        >
          <p className="muted">{pending.body}</p>
        </Modal>
      )}
      <div className="toasts" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast-${t.tone}`}>
            <Icon name={t.tone === "ok" ? "check" : "x"} size={14} />
            {t.message}
          </div>
        ))}
      </div>
    </UiContext.Provider>
  );
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      <h3>{title}</h3>
      {children && <p className="muted">{children}</p>}
    </div>
  );
}
