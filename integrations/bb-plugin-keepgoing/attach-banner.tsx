import { useEffect, useRef, useState } from "react";
import type { z } from "zod";
import { attachInput, blockingLoops, missingText, notAttachableText, recordedText, supervises, uncheckedText, unknownText, unreadableLoops, type AttachResult, type AttachableLoop, type Recognition, type UnreadableLoop } from "./attach-contract.ts";
import { labelOf, nameOf, type NamedLoop } from "./loop-label.ts";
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

export function AttachBanner({ threadId, loop, among = [], call, onAttached }: {
  threadId: string;
  loop: AttachableLoop;
  among?: readonly NamedLoop[];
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
          <strong>{labelOf(loop, among)}</strong>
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

export function registeredChip(recognition: Recognition | undefined): { text: string; title: string } {
  if (!recognition) return { text: "looptender: checking status", title: "Checking whether a loop is registered for this thread." };
  const blocking = blockingLoops(recognition);
  const first = blocking[0];
  return {
    text: !first ? "looptender" : blocking.length > 1 ? `looptender: ${blocking.length} registered loops · not attached` : `looptender: ${nameOf(first)}${first.controlState ? ` · ${first.controlState}` : ""} · not attached`,
    title: "A loop is registered for this thread on its device. Open to attach it or see why it cannot be attached here. This thread is not offered a new setup.",
  };
}

export function RegisteredLoops({ threadId, recognition, attachable, call, onAttached }: {
  threadId: string;
  recognition: Recognition | undefined;
  attachable: AttachableLoop | undefined;
  call: Call;
  onAttached(): void;
}) {
  if (!recognition) return <section className="kgs" aria-label="looptender registration"><SetupStyles /><p role="status" className="help">looptender: checking whether a loop is registered for this thread…</p></section>;
  const among = recognition.recognized;
  const others = blockingLoops(recognition).filter(l => !attachable || l.registryId !== attachable.registryId);
  return <>
    {attachable && <AttachBanner threadId={threadId} loop={attachable} among={among} call={call} onAttached={onAttached} />}
    {others.length > 0 && <section className="kgs" aria-label="Supervised, not attached">
      <SetupStyles />
      <div className="card">
        <h4>{others.length === 1 ? "This thread is supervised by a registered loop" : `This thread is named by ${others.length} registered loops`}</h4>
        {others.map(l => <p key={l.registryId}>
          <strong>{labelOf(l, among)}</strong>{l.controlState ? ` · ${l.controlState}` : ""}. Not attached here: {notAttachableText(l.reason)}.
        </p>)}
        <p className="help">Its controls are in looptender status and the looptender panel on its device. A new setup is not offered for this thread, so it never gets a second loop.</p>
      </div>
    </section>}
  </>;
}

const SHOWN_IDS = 10;

export function NamedUnreadable({ recognition }: { recognition: Recognition | undefined }) {
  const { named } = unreadableLoops(recognition);
  if (!named.length) return null;
  return <section className="kgs" aria-label="Loop for this thread unreadable">
    <SetupStyles />
    {named.map(l => <div key={l.registryId} className="card">
      <h4>A loop for this thread could not be read</h4>
      <p>It {recordedText(l.state)}. Find out why it cannot be read before you add another loop.</p>
      <details><summary>How to check it</summary>
        {l.loop && <p style={{ userSelect: "text" }}>Loop ID: {l.loop}</p>}
        <p><code>looptender client status --id {l.registryId}</code> says why it cannot be read.</p>
        <p className="help">Nothing here removes or changes it.</p>
      </details>
    </div>)}
  </section>;
}

function RegistrationIds({ loops }: { loops: UnreadableLoop[] }) {
  return <ul aria-label="Registrations">
    {loops.slice(0, SHOWN_IDS).map(l => <li key={l.registryId}><code>{l.registryId}</code></li>)}
    {loops.length > SHOWN_IDS && <li>and {loops.length - SHOWN_IDS} more</li>}
  </ul>;
}

function OtherUnreadable({ recognition, recheck }: { recognition: Recognition; recheck(): void }) {
  const { named, unknown, missing } = unreadableLoops(recognition);
  const others = [...unknown, ...missing];
  if (named.length && !others.length) return null;
  return <section className="kgs" aria-label="Registered loops unreadable">
    <SetupStyles />
    <p className="help">{unknown.length ? unknownText(unknown.length) : missing.length ? missingText(missing.length) : "The registered loops on this device could not be listed. One of them could be for this thread."}</p>
    <details><summary>Details</summary>
      {unknown.length > 0 && <RegistrationIds loops={unknown} />}
      {missing.length > 0 && <>
        {unknown.length > 0 && <p>{missingText(missing.length)}</p>}
        <RegistrationIds loops={missing} />
        <p className="help">Their configuration and state are missing. If they were on a drive that is not connected, connect it before you remove anything.</p>
      </>}
      {others.length > 0
        ? <p><code>looptender client status --id ID</code> says why one cannot be read. <code>looptender registry remove --id ID</code> removes one whose loop is gone; it deletes no files.</p>
        : <p><code>looptender registry list</code> says why.</p>}
      <p className="help">You can still add this thread. looptender checks for a second loop first, but can miss one it cannot read.</p>
      <div className="actions"><div className="row"><button type="button" className="btn" onClick={recheck}>Check again</button></div></div>
    </details>
  </section>;
}

export function RegisteredNotice({ threadId, recognition, attachable, call, recheck, onAttached }: {
  threadId: string;
  recognition: Recognition | undefined;
  attachable: AttachableLoop | undefined;
  call: Call;
  recheck(): void;
  onAttached(): void;
}) {
  const among = recognition?.recognized ?? [];
  const idle = among.filter(l => !supervises(l) && (!attachable || l.registryId !== attachable.registryId));
  return <>
    {attachable && <AttachBanner threadId={threadId} loop={attachable} among={among} call={call} onAttached={onAttached} />}
    {idle.length > 0 && <section className="kgs" aria-label="Registered, not supervising">
      <SetupStyles />
      <div className="card">
        {idle.map(l => <p key={l.registryId}>
          Registered loop <strong>{labelOf(l, among)}</strong> · {l.controlState}. It is not supervising this thread{l.attachable ? "" : ` and is not attached here: ${notAttachableText(l.reason)}`}.
        </p>)}
        <p className="help">Add to Looptender sets up a new loop; looptender's own check decides whether that is allowed.</p>
      </div>
    </section>}
    {recognition?.unchecked && <p role="status" className="help" style={{ padding: "0 12px", fontSize: 12 }}>Registered loops were not checked: {uncheckedText(recognition.unchecked)}.</p>}
    {recognition && !recognition.unchecked && !recognition.complete && <>
      <NamedUnreadable recognition={recognition} />
      <OtherUnreadable recognition={recognition} recheck={recheck} />
    </>}
  </>;
}
