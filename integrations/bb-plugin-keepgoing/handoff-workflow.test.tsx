import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { refusalMessage, type ContinuationCandidate, type SetupPlan, type SetupResult } from "./setup-contract.ts";
import type { HandoffWorkflowInput, HandoffWorkflowResult } from "./handoff-workflow-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });

const { render, fireEvent, waitFor, cleanup } = await import("@testing-library/react");
const { SetupPanel } = await import("./setup-panel.tsx");

const predCandidate: ContinuationCandidate = {
  configPath: "/private/example-prev/looptender.yaml",
  loop: "example-prev",
  displayName: "Example Coordinator",
  project: "example",
  sameProject: true,
  controlState: "enabled",
  archived: false,
  threadId: "thr_example_old",
  hasDecisionsRecord: true,
  hasMemoryBinding: true,
  hasMemoryDir: true,
};

const samplePlan: SetupPlan = {
  loop: "example-coordinator-2",
  displayName: "Example Coordinator",
  project: "/projects/example",
  configPath: "/private/example-coordinator-2/looptender.yaml",
  stateDir: "/private/example-coordinator-2/state",
  threadId: "thr_example_new",
  provider: "codex",
  limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 },
  succeeds: { configPath: predCandidate.configPath, loop: "example-prev", displayName: "Example Coordinator" },
  decisionsRecord: { path: "/private/decisions/example.md", source: "inherited", from: "Example Coordinator" },
  memoryBinding: "declared",
  hasMemoryDir: true,
};

const sampleRecord = {
  id: "rec_example_2",
  loop: samplePlan.loop,
  configPath: samplePlan.configPath,
  threadId: samplePlan.threadId,
  project: samplePlan.project,
  provider: samplePlan.provider,
  environmentId: "env_example",
  projectId: "proj_example",
  hostId: "host_example",
};

function stepStatus(container: HTMLElement, step: string): string | null {
  return container.querySelector(`[data-step="${step}"]`)?.getAttribute("data-status") ?? null;
}

test("End-to-End Looptender Handoff Workflow executes all 5 steps in order with safe explicit archival", async () => {
  const wfCalls: HandoffWorkflowInput[] = [];
  const activeChanges: boolean[] = [];
  let closed = 0;

  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") {
      return {
        ok: true,
        message: "No loop yet",
        threadTitle: "Continue from Example Coordinator",
        continuationCandidates: [predCandidate],
        predecessor: {
          configPath: predCandidate.configPath,
          loop: predCandidate.loop,
          displayName: predCandidate.displayName,
          controlState: predCandidate.controlState,
          threadId: predCandidate.threadId,
          via: "fork",
        },
        predecessorChecked: true,
      };
    }
    if (input.action === "preview") {
      return { ok: true, message: "Preview ready", plan: samplePlan, ticket: "ticket-example" };
    }
    if (input.action === "create") {
      return { ok: true, message: "Supervision started", record: sampleRecord, started: true, handoffTicket: "htkt_example_1" };
    }
    return { ok: true, message: "OK" };
  };

  const handoffCall = async (input: HandoffWorkflowInput): Promise<HandoffWorkflowResult> => {
    wfCalls.push(input);
    assert.deepEqual(input.appForm, { form: "continue", ticket: "htkt_example_1" });
    if (input.action === "renameNew") {
      return { ok: true, renamedTitle: input.title, message: `Renamed this thread to "${input.title}".` };
    }
    if (input.action === "renameOldRetired") {
      return { ok: true, alreadyRetired: false, renamedTitle: "Example Coordinator (retired)", message: 'Renamed earlier thread to "Example Coordinator (retired)".' };
    }
    if (input.action === "archiveOld") {
      return {
        ok: true,
        archived: true,
        worktreeCheck: { verdict: "clean", checkedWorktrees: 2, dirtyChildren: [] },
        message: "Verified all 2 child worktrees clean and archived the earlier thread.",
      };
    }
    return { ok: true, message: "OK" };
  };

  const ui = render(
    <SetupPanel
      threadId="thr_example_new"
      continueFrom={predCandidate.configPath}
      call={call as never}
      handoffCall={handoffCall}
      onChanged={() => {}}
      onClose={() => { closed++; }}
      onHandoffActiveChange={a => { activeChanges.push(a); }}
    />,
  );

  try {
    await ui.findByRole("heading", { name: "End-to-End Looptender Handoff" });
    assert.ok(ui.getByRole("region", { name: "End-to-End Looptender Handoff Workflow" }));

    // Defaults: Step 1 checked ("Continue from..."), Step 4 checked, Step 5 unchecked.
    assert.equal((ui.getByLabelText("Rename new thread") as HTMLInputElement).checked, true);
    assert.equal((ui.getByLabelText("Rename old thread to (retired)") as HTMLInputElement).checked, true);
    assert.equal((ui.getByLabelText("Archive old thread after clean child worktree check") as HTMLInputElement).checked, false);

    // Continuity pointers visible before preview (no raw private paths leaked).
    assert.ok(ui.getByText(/Project work register \(loop\.memory\)/));
    assert.ok(ui.getByText(/Project memory directory/));
    assert.ok(!ui.container.textContent?.includes("/private/decisions/example.md"));

    // Preview then Create setup.
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.equal(wfCalls.length, 0, "preview must never rename or mutate threads");

    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await waitFor(() => assert.equal(stepStatus(ui.container, "rename_old"), "done"));

    assert.equal(stepStatus(ui.container, "rename_new"), "done");
    assert.equal(stepStatus(ui.container, "latch_looptender"), "done");
    assert.equal(stepStatus(ui.container, "continuity_summary"), "done");
    assert.equal(stepStatus(ui.container, "rename_old"), "done");
    assert.equal(stepStatus(ui.container, "archive_old"), "pending");
    assert.deepEqual(wfCalls.map(c => c.action), ["renameNew", "renameOldRetired"]);
    assert.deepEqual(activeChanges, [true]);

    // Explicit Step 5 archival button verifies child worktrees and archives.
    fireEvent.click(ui.getByRole("button", { name: "Check child worktrees & archive old thread" }));
    await waitFor(() => assert.equal(stepStatus(ui.container, "archive_old"), "done"));
    assert.deepEqual(wfCalls.map(c => c.action), ["renameNew", "renameOldRetired", "archiveOld"]);

    // Closing notifies host to exit handoff-active keep-alive mode.
    fireEvent.click(ui.getByRole("button", { name: "Done" }));
    assert.deepEqual(activeChanges, [true, false]);
    assert.equal(closed, 1);
  } finally {
    ui.unmount();
    cleanup();
  }
});

test("held predecessor routes into Dock approval and holds Steps 4-5 strictly until approved", async () => {
  const sampleReqId = "hreq_0123456789abcdef0123456789abcdef";
  const refused = { code: "predecessor_held" as const, otherLoop: "example-prev", successionHold: "paused" as const };
  const wfCalls: HandoffWorkflowInput[] = [];

  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") {
      return {
        ok: true,
        message: "No loop yet",
        threadTitle: "Continue from Example Coordinator",
        continuationCandidates: [{ ...predCandidate, controlState: "paused" }],
      };
    }
    if (input.action === "preview") {
      return { ok: false, refused, canRequestPanelApproval: true, message: refusalMessage(refused, "init") };
    }
    if (input.action === "requestApproval") {
      return {
        ok: true,
        approvalRequest: { id: sampleReqId, status: "pending", predecessorLoop: "example-prev", targetLoop: "example-prev-2" },
        message: "Waiting for your approval in Looptender's panel.",
      };
    }
    if (input.action === "approvalStatus") {
      return {
        ok: true,
        approvalRequest: { id: sampleReqId, status: "approved", predecessorLoop: "example-prev", targetLoop: "example-prev-2", createdLoop: "example-prev-2" },
        handoffTicket: "htkt_dock_approved",
        message: "Approved in Looptender's panel.",
      };
    }
    return { ok: true, message: "OK" };
  };

  const handoffCall = async (input: HandoffWorkflowInput): Promise<HandoffWorkflowResult> => {
    wfCalls.push(input);
    assert.deepEqual(input.appForm, { form: "continue", ticket: "htkt_dock_approved" });
    if (input.action === "renameNew") return { ok: true, renamedTitle: input.title, message: "Renamed." };
    if (input.action === "renameOldRetired") return { ok: true, alreadyRetired: false, renamedTitle: "Example Coordinator (retired)", message: "Retired." };
    return { ok: true, message: "OK" };
  };

  const ui = render(
    <SetupPanel
      threadId="thr_example_new"
      call={call as never}
      handoffCall={handoffCall}
      onChanged={() => {}}
    />,
  );

  try {
    await ui.findByText("No loop yet");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: predCandidate.configPath } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Request approval in Looptender panel" });

    assert.equal(stepStatus(ui.container, "latch_looptender"), "blocked");
    assert.equal(stepStatus(ui.container, "rename_old"), "pending");
    assert.equal(stepStatus(ui.container, "archive_old"), "pending");
    assert.equal(wfCalls.length, 0);

    fireEvent.click(ui.getByRole("button", { name: "Request approval in Looptender panel" }));
    await ui.findByRole("heading", { name: "Waiting for your approval in Looptender's panel" });
    assert.equal(stepStatus(ui.container, "latch_looptender"), "awaiting_approval");
    assert.ok(ui.getByText("Awaiting Dock approval"));
    assert.equal(wfCalls.length, 0, "predecessor must never be mutated while approval is pending");

    fireEvent.click(ui.getByRole("button", { name: "Check approval status" }));
    await ui.findByRole("heading", { name: "Approved in Looptender's panel" });
    await waitFor(() => assert.equal(stepStatus(ui.container, "rename_old"), "done"));

    assert.equal(stepStatus(ui.container, "rename_new"), "done");
    assert.equal(stepStatus(ui.container, "latch_looptender"), "done");
    assert.equal(stepStatus(ui.container, "archive_old"), "pending");
    assert.deepEqual(wfCalls.map(c => c.action), ["renameNew", "renameOldRetired"]);
  } finally {
    ui.unmount();
    cleanup();
  }
});

test("dirty and unverified child worktrees hard-block Step 5 with safe summary and allow retry once clean", async () => {
  let archiveAttempt = 0;
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") {
      return {
        ok: true,
        message: "No loop yet",
        threadTitle: "Continue from Example Coordinator",
        continuationCandidates: [predCandidate],
        predecessor: {
          configPath: predCandidate.configPath,
          loop: predCandidate.loop,
          displayName: predCandidate.displayName,
          controlState: predCandidate.controlState,
          threadId: predCandidate.threadId,
          via: "fork",
        },
        predecessorChecked: true,
      };
    }
    if (input.action === "preview") return { ok: true, message: "Preview ready", plan: samplePlan, ticket: "ticket-example" };
    if (input.action === "create") return { ok: true, message: "Supervision started", record: sampleRecord, started: true };
    return { ok: true, message: "OK" };
  };

  const handoffCall = async (input: HandoffWorkflowInput): Promise<HandoffWorkflowResult> => {
    if (input.action === "renameNew") return { ok: true, renamedTitle: input.title, message: "Renamed." };
    if (input.action === "renameOldRetired") return { ok: true, alreadyRetired: false, renamedTitle: "Example Coordinator (retired)", message: "Retired." };
    if (input.action === "archiveOld") {
      archiveAttempt++;
      if (archiveAttempt === 1) {
        return {
          ok: false,
          archived: false,
          worktreeCheck: {
            verdict: "dirty",
            checkedWorktrees: 2,
            dirtyChildren: [{ threadId: "thr_example_lane_dirty", title: "Feature Lane", changedFiles: 4 }],
            reason: "1 child worktree has uncommitted or untracked changes.",
          },
          message: "Refused to archive earlier thread: 1 child worktree has uncommitted or untracked changes.",
        };
      }
      if (archiveAttempt === 2) {
        return {
          ok: false,
          archived: false,
          worktreeCheck: {
            verdict: "unverified",
            checkedWorktrees: 0,
            dirtyChildren: [],
            reason: "Host Git status check failed for child worktrees; archival blocked to protect uncommitted work.",
          },
          message: "Refused to archive earlier thread: Host Git status check failed.",
        };
      }
      return {
        ok: true,
        archived: true,
        worktreeCheck: { verdict: "clean", checkedWorktrees: 2, dirtyChildren: [] },
        message: "Verified all 2 child worktrees clean and archived the earlier thread.",
      };
    }
    return { ok: true, message: "OK" };
  };

  const ui = render(
    <SetupPanel
      threadId="thr_example_new"
      continueFrom={predCandidate.configPath}
      call={call as never}
      handoffCall={handoffCall}
      onChanged={() => {}}
    />,
  );

  try {
    await ui.findByRole("heading", { name: "End-to-End Looptender Handoff" });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await waitFor(() => assert.equal(stepStatus(ui.container, "rename_old"), "done"));

    // 1st attempt: dirty child worktree blocks archival and shows exact dirty lane count without private paths.
    fireEvent.click(ui.getByRole("button", { name: "Check child worktrees & archive old thread" }));
    await waitFor(() => assert.equal(stepStatus(ui.container, "archive_old"), "blocked"));
    assert.ok(ui.getByText(/Feature Lane \(thr_example_lane_dirty\): 4 uncommitted\/untracked files/));
    assert.ok(!ui.container.textContent?.includes("/Users/"));

    // 2nd attempt: unverified worktree check still hard-blocks (fail closed).
    fireEvent.click(ui.getByRole("button", { name: "Re-check worktrees & archive old thread" }));
    await ui.findByText(/worktrees unverified/);
    assert.equal(stepStatus(ui.container, "archive_old"), "blocked");

    // 3rd attempt: clean worktrees succeed.
    fireEvent.click(ui.getByRole("button", { name: "Re-check worktrees & archive old thread" }));
    await waitFor(() => assert.equal(stepStatus(ui.container, "archive_old"), "done"));
  } finally {
    ui.unmount();
    cleanup();
  }
});

test("partial opt-out and missing predecessor thread ID skip steps cleanly without calling predecessor RPCs", async () => {
  const wfCalls: HandoffWorkflowInput[] = [];
  const noThreadCandidate: ContinuationCandidate = { ...predCandidate, threadId: undefined };

  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") {
      return {
        ok: true,
        message: "No loop yet",
        threadTitle: "Custom Non-Generic Title",
        continuationCandidates: [noThreadCandidate],
      };
    }
    if (input.action === "preview") return { ok: true, message: "Preview ready", plan: samplePlan, ticket: "ticket-example" };
    if (input.action === "create") return { ok: true, message: "Supervision started", record: sampleRecord, started: true };
    return { ok: true, message: "OK" };
  };

  const handoffCall = async (input: HandoffWorkflowInput): Promise<HandoffWorkflowResult> => {
    wfCalls.push(input);
    return { ok: true, message: "OK" };
  };

  const ui = render(
    <SetupPanel
      threadId="thr_example_new"
      call={call as never}
      handoffCall={handoffCall}
      onChanged={() => {}}
    />,
  );

  try {
    await ui.findByText("No loop yet");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: noThreadCandidate.configPath } });

    // Non-generic title -> Step 1 unchecked by default.
    assert.equal((ui.getByLabelText("Rename new thread") as HTMLInputElement).checked, false);

    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await waitFor(() => assert.equal(stepStatus(ui.container, "latch_looptender"), "done"));

    assert.equal(stepStatus(ui.container, "rename_new"), "skipped");
    assert.equal(stepStatus(ui.container, "rename_old"), "skipped");
    assert.equal(stepStatus(ui.container, "archive_old"), "skipped");
    assert.equal(wfCalls.length, 0);
  } finally {
    ui.unmount();
    cleanup();
  }
});

test("failed create never calls renameNew before latch, and toggling checkboxes while awaiting Dock approval is respected", async () => {
  // Part 1: refused create must never mutate the new thread title.
  const failedWfCalls: HandoffWorkflowInput[] = [];
  const refused = { code: "predecessor_held" as const, otherLoop: "example-prev", successionHold: "paused" as const };
  const failCall = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") {
      return {
        ok: true,
        message: "No loop yet",
        threadTitle: "Continue from Example Coordinator",
        continuationCandidates: [predCandidate],
        predecessor: {
          configPath: predCandidate.configPath,
          loop: predCandidate.loop,
          displayName: predCandidate.displayName,
          controlState: predCandidate.controlState,
          threadId: predCandidate.threadId,
          via: "fork",
        },
        predecessorChecked: true,
      };
    }
    if (input.action === "preview") return { ok: true, message: "Preview ready", plan: samplePlan, ticket: "ticket-example" };
    if (input.action === "create") return { ok: false, refused, message: refusalMessage(refused, "init") };
    return { ok: true, message: "OK" };
  };
  const ui1 = render(
    <SetupPanel
      threadId="thr_example_new"
      continueFrom={predCandidate.configPath}
      call={failCall as never}
      handoffCall={async i => { failedWfCalls.push(i); return { ok: true, message: "OK" }; }}
      onChanged={() => {}}
    />,
  );
  try {
    await ui1.findByRole("heading", { name: "End-to-End Looptender Handoff" });
    fireEvent.click(ui1.getByRole("button", { name: "Preview setup" }));
    await ui1.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui1.getByRole("button", { name: "Create setup" }));
    await ui1.findByRole("alert");
    assert.equal(failedWfCalls.length, 0, "failed create must not call renameNew or any handoff RPC");
    assert.equal(stepStatus(ui1.container, "rename_new"), "pending");
  } finally {
    ui1.unmount();
    cleanup();
  }

  // Part 2: toggling checkboxes while awaiting Dock approval is respected on approval resolution.
  const sampleReqId = "hreq_fedcba9876543210fedcba9876543210";
  const pollWfCalls: HandoffWorkflowInput[] = [];
  const pollCall = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") {
      return {
        ok: true,
        message: "No loop yet",
        threadTitle: "Continue from Example Coordinator",
        continuationCandidates: [{ ...predCandidate, controlState: "paused" }],
      };
    }
    if (input.action === "preview") return { ok: false, refused, canRequestPanelApproval: true, message: refusalMessage(refused, "init") };
    if (input.action === "requestApproval") {
      return {
        ok: true,
        approvalRequest: { id: sampleReqId, status: "pending", predecessorLoop: "example-prev", targetLoop: "example-prev-2" },
        message: "Waiting for your approval in Looptender's panel.",
      };
    }
    if (input.action === "approvalStatus") {
      return {
        ok: true,
        approvalRequest: { id: sampleReqId, status: "approved", predecessorLoop: "example-prev", targetLoop: "example-prev-2", createdLoop: "example-prev-2" },
        handoffTicket: "htkt_poll_toggle",
        message: "Approved in Looptender's panel.",
      };
    }
    return { ok: true, message: "OK" };
  };
  const ui2 = render(
    <SetupPanel
      threadId="thr_example_new"
      call={pollCall as never}
      handoffCall={async i => {
        pollWfCalls.push(i);
        if (i.action === "archiveOld") {
          return { ok: true, archived: true, worktreeCheck: { verdict: "clean", checkedWorktrees: 0, dirtyChildren: [] }, message: "Archived." };
        }
        return { ok: true, message: "OK" };
      }}
      onChanged={() => {}}
    />,
  );
  try {
    await ui2.findByText("No loop yet");
    fireEvent.click(ui2.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui2.getByLabelText("Loop to continue"), { target: { value: predCandidate.configPath } });
    fireEvent.click(ui2.getByRole("button", { name: "Preview setup" }));
    await ui2.findByRole("button", { name: "Request approval in Looptender panel" });
    fireEvent.click(ui2.getByRole("button", { name: "Request approval in Looptender panel" }));
    await ui2.findByRole("heading", { name: "Waiting for your approval in Looptender's panel" });

    // While waiting for approval: uncheck Step 1, uncheck Step 4, check Step 5!
    fireEvent.click(ui2.getByLabelText("Rename new thread"));
    fireEvent.click(ui2.getByLabelText("Rename old thread to (retired)"));
    fireEvent.click(ui2.getByLabelText("Archive old thread after clean child worktree check"));

    fireEvent.click(ui2.getByRole("button", { name: "Check approval status" }));
    await waitFor(() => assert.equal(stepStatus(ui2.container, "archive_old"), "done"));
    assert.equal(stepStatus(ui2.container, "rename_new"), "skipped");
    assert.equal(stepStatus(ui2.container, "rename_old"), "skipped");
    assert.deepEqual(pollWfCalls.map(c => c.action), ["archiveOld"]);
  } finally {
    ui2.unmount();
    cleanup();
  }
});
