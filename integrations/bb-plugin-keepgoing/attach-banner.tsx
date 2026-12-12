import { useEffect, useRef, useState } from "react";
import type { z } from "zod";
import { attachInput, notAttachableText, type AttachResult, type AttachableLoop, type Recognition, type RecognizedLoop } from "./attach-contract.ts";
import { SetupStyles } from "./setup-style.tsx";

type Call = (input: z.infer<typeof attachInput>) => Promise<AttachResult>;

export function StaleConfigNotice({ warnings }: { warnings: string[] }) {
  if (!warnings.length) return null;
  return (
    <div
      role="status"
      aria-label="Stale Loop configs warning"
      className="kg-t"
      style={{
        margin: "4px 12px",
        padding: "7px 10px",
        borderRadius: 6,
        border: "1px solid color-mix(in srgb, #b45309 48%, currentColor)",
        background: "color-mix(in srgb, #b45309 8%, transparent)",
        fontSize: 12,
        display: "grid",
        gap: 4,
        overflowWrap: "anywhere",
      }}
    >
      {warnings.map((line, i) => <div key={i}>{line}</div>)}
    </div>
  );
}

export function AttachBanner({ threadId, loop, call, onAttached }: {
  threadId: string;
  loop: AttachableLoop;
  call: Call;
  onAttached(): void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);
  const title = loop.displayName ?? loop.loop;
  async function attachNow() {
    setBusy(true);
    setError(undefined);
    try {
      const preview = await call({ action: "preview", threadId, registryId: loop.registryId });
      if (!mountedRef.current) return;
      if (!preview.ok || !preview.ticket) {
        setError(preview.message || "Could not verify the registered loop. Nothing was changed.");
        return;
      }
      const attached = await call({ action: "attach", threadId, registryId: loop.registryId, ticket: preview.ticket });
      if (!mountedRef.current) return;
      if (attached.ok && attached.attached) {
        onAttached();
        return;
      }
      setError(attached.message || "Could not attach the registered loop. Check attachment status before trying again; no automatic retry was performed.");
    } catch (e) {
      if (!mountedRef.current) return;
      const timedOut = e instanceof Error && (e.name === "TimeoutError" || e.name === "AbortError");
      setError(`Attaching did not finish: ${timedOut ? "the request timed out" : "the request to the plugin failed"}. Check attachment status before trying again; the reference may have been saved. No automatic retry or start was requested.`);
    } finally {
      if (mountedRef.current) setBusy(false);
    }
  }
  return (
    <section className="kgs" aria-label="Attach existing loop">
      <SetupStyles />
      <div className="card">
        <h4>Loop already registered for this thread</h4>
        <p>
          <strong>{title}</strong>
          {loop.displayName ? ` (${loop.loop})` : ""}
          {loop.controlState ? ` · ${loop.controlState}` : ""} is registered on this device for this thread.
        </p>
        <p className="help">Attach it to show controls here. Attaching only saves a reference; it never starts or resumes supervision.</p>
        <div className="actions">
          <div className="row">
            <button type="button" className="btn primary" disabled={busy} onClick={() => void attachNow()}>
              {busy ? "Attaching…" : "Attach existing loop"}
            </button>
          </div>
        </div>
        {busy && <p role="status" className="help">Attaching existing loop…</p>}
        {error && <p className="msg" role="alert">{error}</p>}
      </div>
    </section>
  );
}

const nameOf = (l: RecognizedLoop) => l.displayName ?? l.loop;

export function registeredChip(recognition: Recognition | undefined): { text: string; title: string } {
  if (!recognition) return { text: "looptender: checking status", title: "Checking whether a loop is registered for this thread." };
  const first = recognition.recognized[0];
  if (first) return {
    text: recognition.recognized.length > 1 ? `looptender: ${recognition.recognized.length} registered loops · not attached` : `looptender: ${nameOf(first)}${first.controlState ? ` · ${first.controlState}` : ""} · not attached`,
    title: "A loop is registered for this thread on its device. Open to attach it or see why it cannot be attached here. This thread is not offered a new setup.",
  };
  return { text: "looptender: registered loops unreadable", title: "Some registered loops could not be read, so this thread may already be supervised. Open for details." };
}

export function RegisteredLoops({ threadId, recognition, attachable, call, recheck, onAttached }: {
  threadId: string;
  recognition: Recognition | undefined;
  attachable: AttachableLoop | undefined;
  call: Call;
  recheck(): void;
  onAttached(): void;
}) {
  if (!recognition) return <section className="kgs" aria-label="looptender registration"><SetupStyles /><p role="status" className="help">looptender: checking whether a loop is registered for this thread…</p></section>;
  const others = recognition.recognized.filter(l => !attachable || l.registryId !== attachable.registryId);
  return <>
    {attachable && <AttachBanner threadId={threadId} loop={attachable} call={call} onAttached={onAttached} />}
    {others.length > 0 && <section className="kgs" aria-label="Supervised, not attached">
      <SetupStyles />
      <div className="card">
        <h4>{others.length === 1 ? "This thread is supervised by a registered loop" : `This thread is named by ${others.length} registered loops`}</h4>
        {others.map(l => <p key={l.registryId}>
          <strong>{nameOf(l)}</strong>{l.displayName ? ` (${l.loop})` : ""}{l.controlState ? ` · ${l.controlState}` : ""}. Not attached here: {notAttachableText(l.reason)}.
        </p>)}
        <p className="help">Its controls are in looptender status and the looptender panel on its device. A new setup is not offered for this thread, so it never gets a second loop.</p>
      </div>
    </section>}
    {!recognition.complete && recognition.recognized.length === 0 && <section className="kgs" aria-label="Registered loops unreadable">
      <SetupStyles />
      <div className="card">
        <h4>looptender could not read every registered loop</h4>
        <p>{recognition.unreadable?.length ? `Could not read: ${recognition.unreadable.join(", ")}. ` : ""}One of them may already supervise this thread, so a new setup is not offered until they can be read.</p>
        <p className="help">On the thread's device, looptender registry list names them and looptender client status --id &lt;id&gt; says why one cannot be read; a reference whose loop is gone is removed with looptender registry remove --id &lt;id&gt;.</p>
        <div className="actions"><div className="row"><button type="button" className="btn" onClick={recheck}>Check again</button></div></div>
      </div>
    </section>}
  </>;
}
