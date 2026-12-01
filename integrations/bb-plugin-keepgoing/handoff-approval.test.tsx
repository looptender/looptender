import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { JSDOM } from "jsdom";
import { handoffRequestOnHost, type Execute } from "./setup-host.ts";
import { createSetupController } from "./setup-controller.ts";
import { refusalMessage, type SetupResult } from "./setup-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });

const { render, fireEvent, cleanup } = await import("@testing-library/react");
const { SetupPanel } = await import("./setup-panel.tsx");

const sampleReqId = "hreq_0123456789abcdef0123456789abcdef";

test("handoffRequestOnHost files continue requests without --accept-predecessor-hold and checks status", async () => {
  const project = await realpath(await mkdtemp(join(tmpdir(), "looptender-hreq-")));
  try {
    const target = { threadId: "thr_next", provider: "codex", projectId: "proj_example", environmentId: "env_example", hostId: "host_example", project };
    const seenArgs: string[][] = [];
    const seenInputs: string[] = [];
    const run: Execute = async (_bin, args, input, threadId) => {
      assert.equal(threadId, target.threadId);
      seenArgs.push(args);
      seenInputs.push(input);
      if (args[1] === "create") {
        return {
          code: 0,
          data: {
            schemaVersion: 1,
            request: {
              id: sampleReqId,
              status: "pending",
              predecessorLoop: "example-prev",
              targetLoop: "example-next",
              expiresAt: "2030-05-02T12:00:00Z",
            },
          },
        };
      }
      return {
        code: 0,
        data: {
          schemaVersion: 1,
          id: sampleReqId,
          status: "approved",
          request: {
            id: sampleReqId,
            status: "approved",
            predecessorLoop: "example-prev",
            targetLoop: "example-next",
            createdLoop: "example-next",
            createdRegistryId: "loop_0123456789abcdef0123456789abcdef",
          },
        },
      };
    };

    const created = await handoffRequestOnHost({
      operation: "create",
      bin: "looptender",
      target,
      name: "example-next",
      displayName: "Example   Next\tLoop",
      task: "Continue fictional goal",
      succeeds: "/private/example-prev/looptender.yaml",
      withGoal: true,
    }, undefined, run);
    assert.ok("request" in created);
    assert.equal(created.request.id, sampleReqId);
    assert.equal(seenInputs[0], "Continue fictional goal");
    assert.ok(!seenArgs[0]!.includes("--accept-predecessor-hold"), "host must never pass --accept-predecessor-hold");
    assert.ok(seenArgs[0]!.includes("handoff-request"));
    assert.ok(seenArgs[0]!.includes("--kind"));
    const dnIdx = seenArgs[0]!.indexOf("--display-name");
    assert.ok(dnIdx >= 0 && seenArgs[0]![dnIdx + 1] === "Example Next Loop");

    const st = await handoffRequestOnHost({ operation: "status", bin: "looptender", target, requestId: sampleReqId }, undefined, run);
    assert.ok("request" in st);
    assert.equal(st.request.status, "approved");
    assert.equal(st.request.createdLoop, "example-next");
  } finally {
    await rm(project, { recursive: true, force: true });
  }
});

test("setup controller offers panel approval on predecessor_held, files pending request, and reports status", async () => {
  const target = { threadId: "thr_next", provider: "codex", projectId: "proj_example", environmentId: "env_example", hostId: "host_example", project: "/projects/example" };
  let changedCalls = 0;
  let statusValue: "pending" | "approved" = "pending";
  let seenDisplayName: string | undefined;
  const ctrl = createSetupController({
    target: async () => target,
    binary: async () => "looptender",
    records: async () => [],
    save: async () => {},
    guard: async () => {},
    init: async () => ({ refused: { code: "predecessor_held", otherLoop: "example-prev", successionHold: "paused" } }),
    standardRoutes: async () => false,
    command: async () => ({ code: 0, data: null }),
    continuationCandidates: async () => [
      { configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", controlState: "paused", archived: false, sameProject: true },
    ],
    handoffRequestCreate: async (_bin, _target, _name, _task, _succeeds, opts) => {
      seenDisplayName = opts?.displayName;
      return {
        request: { id: sampleReqId, status: "pending", predecessorLoop: "example-prev", targetLoop: "example-next", expiresAt: "2030-05-02T12:00:00Z" },
      };
    },
    handoffRequestStatus: async () => ({
      request: { id: sampleReqId, status: statusValue, predecessorLoop: "example-prev", targetLoop: "example-next", ...(statusValue === "approved" ? { createdLoop: "example-next" } : {}) },
    }),
    changed: () => { changedCalls++; },
  });

  const preview = await ctrl.call({
    action: "preview",
    threadId: target.threadId,
    name: "example-next",
    task: "Continue task",
    succeeds: "/private/example-prev/looptender.yaml",
    appForm: { form: "continue" },
  });
  assert.equal(preview.ok, false);
  assert.equal(preview.refused?.code, "predecessor_held");
  assert.equal(preview.canRequestPanelApproval, true);

  const filed = await ctrl.call({
    action: "requestApproval",
    threadId: target.threadId,
    name: "example-next",
    displayName: "Example   Next",
    task: "Continue task",
    succeeds: "/private/example-prev/looptender.yaml",
    appForm: { form: "continue" },
  });
  assert.equal(filed.ok, true);
  assert.equal(seenDisplayName, "Example Next");
  assert.equal(filed.approvalRequest?.id, sampleReqId);
  assert.match(filed.message, /Waiting for your approval in Looptender's panel/);

  statusValue = "approved";
  const checked = await ctrl.call({ action: "approvalStatus", threadId: target.threadId, requestId: sampleReqId });
  assert.equal(checked.ok, true);
  assert.equal(checked.approvalRequest?.status, "approved");
  assert.equal(changedCalls, 1);
});

test("SetupPanel offers Request approval in Looptender panel on predecessor_held and shows waiting status card", async () => {
  const candidates = [
    { configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", displayName: "Example Prev", project: "example", sameProject: true, controlState: "paused", archived: false },
  ];
  const refused = { code: "predecessor_held" as const, otherLoop: "example-prev", successionHold: "paused" as const };
  const actions: string[] = [];
  let changed = 0;
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    actions.push(String(input.action));
    if (input.action === "inspect") return { ok: true, message: "No loop yet", continuationCandidates: candidates };
    if (input.action === "preview") return { ok: false, refused, canRequestPanelApproval: true, message: refusalMessage(refused, "init") };
    if (input.action === "requestApproval") {
      return {
        ok: true,
        approvalRequest: { id: sampleReqId, status: "pending", predecessorLoop: "example-prev", targetLoop: "example-prev-2" },
        message: "Waiting for your approval in Looptender's panel. Open looptender panel from a terminal outside BB to review and approve or reject this handoff; nothing was created yet.",
      };
    }
    if (input.action === "approvalStatus") {
      assert.equal(input.requestId, sampleReqId);
      return {
        ok: true,
        approvalRequest: { id: sampleReqId, status: "approved", predecessorLoop: "example-prev", targetLoop: "example-prev-2", createdLoop: "example-prev-2" },
        message: "Approved in Looptender's panel: loop example-prev-2 was created switched off.",
      };
    }
    return { ok: true, message: "No loop yet" };
  };

  const ui = render(<SetupPanel threadId="thr_example_next" call={call as never} onChanged={() => { changed++; }} />);
  try {
    await ui.findByText("No loop yet");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[0]!.configPath } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("alert");

    const reqBtn = await ui.findByRole("button", { name: "Request approval in Looptender panel" });
    fireEvent.click(reqBtn);
    await ui.findByRole("heading", { name: "Waiting for your approval in Looptender's panel" });

    const checkBtn = ui.getByRole("button", { name: "Check approval status" });
    fireEvent.click(checkBtn);
    await ui.findByRole("heading", { name: "Approved in Looptender's panel" });
    assert.equal(changed, 1);
    assert.deepEqual(actions, ["inspect", "preview", "requestApproval", "approvalStatus"]);
  } finally {
    ui.unmount();
    cleanup();
  }
});

test("setup controller refuses requestApproval on a child lane without calling handoffRequestCreate", async () => {
  const target = { threadId: "thr_lane", provider: "codex", projectId: "proj_example", environmentId: "env_example", hostId: "host_example", project: "/projects/example" };
  let createCalls = 0;
  const ctrl = createSetupController({
    target: async () => target,
    binary: async () => "looptender",
    records: async () => [],
    save: async () => {},
    guard: async () => {},
    init: async () => ({ refused: { code: "predecessor_held", otherLoop: "example-prev", successionHold: "paused" } }),
    standardRoutes: async () => false,
    command: async () => ({ code: 0, data: null }),
    threadLinks: async () => ({ parentThreadId: "thr_parent", sourceThreadId: null }),
    continuationCandidates: async () => [
      { configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", controlState: "paused", archived: false, sameProject: true },
    ],
    handoffRequestCreate: async () => {
      createCalls++;
      throw new Error("should not be called for child lane");
    },
    handoffRequestStatus: async () => ({ request: { id: sampleReqId, status: "pending", predecessorLoop: "example-prev" } }),
    changed: () => {},
  });

  const res = await ctrl.call({
    action: "requestApproval",
    threadId: target.threadId,
    name: "example-lane-next",
    task: "Continue task",
    succeeds: "/private/example-prev/looptender.yaml",
    appForm: { form: "continue" },
  });
  assert.equal(res.ok, false);
  assert.match(res.message, /child lane/i);
  assert.equal(createCalls, 0);
});
