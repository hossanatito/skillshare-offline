import { useState } from "react";
import { type License, api } from "./api";
import { PlanFields, type PlanState, defaultPlan, planInput } from "./PlanFields";
import { CopyButton, Modal, useUi } from "./ui";

export function CreateLicense({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [plan, setPlan] = useState<PlanState>(defaultPlan);
  const [count, setCount] = useState("1");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [created, setCreated] = useState<License[] | null>(null);
  const { toast } = useUi();

  async function submit() {
    setBusy(true);
    setError("");
    try {
      const res = await api.create({ ...planInput(plan), count: Number(count) });
      setCreated(res.licenses);
      onCreated();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  if (created) {
    const all = created.map((l) => l.key).join("\n");
    return (
      <Modal
        title={created.length === 1 ? "License created" : `${created.length} licenses created`}
        onClose={onClose}
        footer={
          <>
            <button
              type="button"
              className="btn"
              onClick={async () => {
                await navigator.clipboard.writeText(all);
                toast(created.length === 1 ? "Key copied" : "Keys copied");
              }}
            >
              Copy {created.length === 1 ? "key" : "all"}
            </button>
            <button type="button" className="btn btn-primary" onClick={onClose}>
              Done
            </button>
          </>
        }
      >
        <p className="muted">Send the key to your customer. They enter it in the app to activate it.</p>
        <ul className="keys">
          {created.map((l) => (
            <li key={l.id}>
              <code>{l.key}</code>
              <CopyButton text={l.key} />
            </li>
          ))}
        </ul>
      </Modal>
    );
  }

  return (
    <Modal
      title="New license"
      onClose={onClose}
      width={580}
      footer={
        <>
          <label className="inline quantity">
            <span className="muted">Quantity</span>
            <input className="num-input" type="number" min={1} max={100} value={count} onChange={(e) => setCount(e.target.value)} />
          </label>
          <button type="button" className="btn" onClick={onClose}>
            Cancel
          </button>
          <button type="button" className="btn btn-primary" disabled={busy} onClick={submit}>
            {busy ? "Creating…" : Number(count) > 1 ? `Create ${count} licenses` : "Create license"}
          </button>
        </>
      }
    >
      <PlanFields plan={plan} set={(p) => setPlan((s) => ({ ...s, ...p }))} />
      {error && <p className="error">{error}</p>}
    </Modal>
  );
}
