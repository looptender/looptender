import type {
  ContinuityPointerItem,
  HandoffStepId,
  HandoffStepStatus,
  WorktreeCheckResult,
} from "./handoff-workflow-contract.ts";

export interface HandoffStepState {
  status: HandoffStepStatus;
  detail?: string;
}

export type HandoffStepsMap = Record<HandoffStepId, HandoffStepState>;

const STATUS_LABEL: Record<HandoffStepStatus, string> = {
  pending: "Pending",
  running: "Running…",
  awaiting_approval: "Awaiting Dock approval",
  done: "Done",
  blocked: "Blocked",
  skipped: "Skipped",
};

export interface HandoffWorkflowChecklistProps {
  threadId: string;
  targetTitle: string;
  predecessorLabel?: string;
  predecessorThreadId?: string;
  continuityItems: ContinuityPointerItem[];
  steps: HandoffStepsMap;
  renameNew: boolean;
  onToggleRenameNew(checked: boolean): void;
  renameOld: boolean;
  onToggleRenameOld(checked: boolean): void;
  archiveOld: boolean;
  onToggleArchiveOld(checked: boolean): void;
  worktreeCheck?: WorktreeCheckResult;
  latched: boolean;
  busy: boolean;
  canRunWorkflowRpc: boolean;
  onRunRetire?: () => void;
  onRunArchive?: () => void;
}

export function HandoffWorkflowChecklist({
  threadId,
  targetTitle,
  predecessorLabel,
  predecessorThreadId,
  continuityItems,
  steps,
  renameNew,
  onToggleRenameNew,
  renameOld,
  onToggleRenameOld,
  archiveOld,
  onToggleArchiveOld,
  worktreeCheck,
  latched,
  busy,
  canRunWorkflowRpc,
  onRunRetire,
  onRunArchive,
}: HandoffWorkflowChecklistProps) {
  const stepBadge = (id: HandoffStepId) => {
    const s = steps[id].status;
    return <span className={`kgs-badge kgs-badge-${s}`} data-step={id} data-status={s}>{STATUS_LABEL[s]}</span>;
  };

  return (
    <div className="card kgs-wf" role="region" aria-label="End-to-End Looptender Handoff Workflow">
      <div className="kgs-wf-head">
        <h4>End-to-End Looptender Handoff Workflow</h4>
        <p className="help">5 steps handled in order. The earlier thread is never retired or archived until Step 2 latches Looptender.</p>
      </div>
      <ol className="kgs-steps" aria-label="Handoff workflow steps">
        <li className="kgs-step" data-step="rename_new" data-status={steps.rename_new.status}>
          <div className="kgs-step-top">
            <span className="kgs-step-title">1. Rename new thread</span>
            {stepBadge("rename_new")}
          </div>
          {!latched && canRunWorkflowRpc && (
            <label className="kgs-step-opt">
              <input
                type="checkbox"
                aria-label="Rename new thread"
                checked={renameNew}
                disabled={busy}
                onChange={e => onToggleRenameNew(e.target.checked)}
              />
              <span>Rename this thread to <strong>{targetTitle || "selected loop name"}</strong></span>
            </label>
          )}
          {steps.rename_new.detail && <p className="help">{steps.rename_new.detail}</p>}
        </li>

        <li className="kgs-step" data-step="latch_looptender" data-status={steps.latch_looptender.status}>
          <div className="kgs-step-top">
            <span className="kgs-step-title">2. Latch Looptender</span>
            {stepBadge("latch_looptender")}
          </div>
          <p className="help">
            {steps.latch_looptender.detail ?? "Preview and create the successor loop; held predecessors route to Looptender's panel for your approval."}
          </p>
        </li>

        <li className="kgs-step" data-step="continuity_summary" data-status={steps.continuity_summary.status}>
          <div className="kgs-step-top">
            <span className="kgs-step-title">3. Memory &amp; decisions continuity</span>
            {stepBadge("continuity_summary")}
          </div>
          <ul className="kgs-continuity-list" aria-label="Continuity pointers">
            {continuityItems.map(item => (
              <li key={item.label}>
                <strong>{item.label}:</strong> {item.detail}
              </li>
            ))}
          </ul>
        </li>

        <li className="kgs-step" data-step="rename_old" data-status={steps.rename_old.status}>
          <div className="kgs-step-top">
            <span className="kgs-step-title">4. Rename old thread to (retired)</span>
            {stepBadge("rename_old")}
          </div>
          {!predecessorThreadId ? (
            <p className="help">Earlier thread ID is unavailable for {predecessorLabel ?? "this loop"}; this step will be skipped.</p>
          ) : !latched && canRunWorkflowRpc ? (
            <label className="kgs-step-opt">
              <input
                type="checkbox"
                aria-label="Rename old thread to (retired)"
                checked={renameOld}
                disabled={busy}
                onChange={e => onToggleRenameOld(e.target.checked)}
              />
              <span>Append <code>(retired)</code> to the earlier thread after Step 2 latches</span>
            </label>
          ) : null}
          {steps.rename_old.detail && <p className="help">{steps.rename_old.detail}</p>}
          {latched && canRunWorkflowRpc && predecessorThreadId && steps.rename_old.status !== "done" && onRunRetire && (
            <div className="kgs-step-act">
              <button type="button" className="btn" disabled={busy} onClick={onRunRetire}>
                Rename old thread to (retired)
              </button>
            </div>
          )}
        </li>

        <li className="kgs-step" data-step="archive_old" data-status={steps.archive_old.status}>
          <div className="kgs-step-top">
            <span className="kgs-step-title">5. Archive old thread</span>
            {stepBadge("archive_old")}
          </div>
          {!predecessorThreadId ? (
            <p className="help">Earlier thread ID is unavailable; archival will be skipped.</p>
          ) : !latched && canRunWorkflowRpc ? (
            <label className="kgs-step-opt">
              <input
                type="checkbox"
                aria-label="Archive old thread after clean child worktree check"
                checked={archiveOld}
                disabled={busy}
                onChange={e => onToggleArchiveOld(e.target.checked)}
              />
              <span>Check child worktrees and archive the earlier thread after Step 2 latches (hard-blocked if any child worktree is dirty or unverified)</span>
            </label>
          ) : null}
          {steps.archive_old.detail && <p className="help">{steps.archive_old.detail}</p>}
          {worktreeCheck && worktreeCheck.verdict !== "clean" && (
            <div className="msg" role="alert" aria-label={`Child worktree check ${threadId}`}>
              <strong>Archive blocked ({worktreeCheck.verdict === "dirty" ? `${worktreeCheck.dirtyChildren.length} dirty child worktree${worktreeCheck.dirtyChildren.length === 1 ? "" : "s"}` : "worktrees unverified"}):</strong>{" "}
              {worktreeCheck.reason ?? "Uncommitted or unverified child worktrees prevent archiving the earlier thread."}
              {worktreeCheck.dirtyChildren.length > 0 && (
                <ul className="kgs-dirty-list" aria-label="Dirty child worktrees">
                  {worktreeCheck.dirtyChildren.map(child => (
                    <li key={child.threadId}>
                      {child.title ? `${child.title} (${child.threadId})` : child.threadId}: {child.changedFiles} uncommitted/untracked file{child.changedFiles === 1 ? "" : "s"}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
          {latched && canRunWorkflowRpc && predecessorThreadId && steps.archive_old.status !== "done" && onRunArchive && (
            <div className="kgs-step-act">
              <button type="button" className="btn" disabled={busy} onClick={onRunArchive}>
                {worktreeCheck && worktreeCheck.verdict !== "clean" ? "Re-check worktrees & archive old thread" : "Check child worktrees & archive old thread"}
              </button>
            </div>
          )}
        </li>
      </ol>
    </div>
  );
}
