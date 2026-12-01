import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { AttachResult, AttachableLoop } from "./attach-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });

const { render, fireEvent, cleanup, waitFor } = await import("@testing-library/react");
const { loadPluginApp, renderSlot } = await import("@get-bb/plugin-sdk/testing/app");
const { AttachBanner, StaleConfigNotice } = await import("./attach-banner.tsx");
const app = await loadPluginApp(() => import("./app.tsx"));

const sampleLoop: AttachableLoop = {
  registryId: "loop_0123456789abcdef0123456789abcdef",
  loop: "example-cli-loop",
  displayName: "Example CLI loop",
  controlState: "enabled",
};

test("AttachBanner runs preview then attach on one click without starting or resuming", async () => {
  const seen: { action: string; registryId?: string; ticket?: string }[] = [];
  let attachedCount = 0;
  const call = async (input: { action: string; registryId?: string; ticket?: string }): Promise<AttachResult> => {
    seen.push(input);
    if (input.action === "preview") return { ok: true, ticket: "ticket-1", message: "Preview ok" };
    if (input.action === "attach") return { ok: true, attached: true, message: "Attached" };
    throw new Error(`unexpected action ${input.action}`);
  };
  const ui = render(<AttachBanner threadId="thr_cli_one" loop={sampleLoop} call={call} onAttached={() => { attachedCount++; }} />);
  try {
    assert.ok(ui.getByText(/Example CLI loop/));
    fireEvent.click(ui.getByRole("button", { name: "Attach existing loop" }));
    await waitFor(() => assert.equal(attachedCount, 1));
    assert.deepEqual(seen, [
      { action: "preview", threadId: "thr_cli_one", registryId: sampleLoop.registryId },
      { action: "attach", threadId: "thr_cli_one", registryId: sampleLoop.registryId, ticket: "ticket-1" },
    ]);
  } finally {
    cleanup();
  }
});

test("AttachBanner surfaces failure in an alert without retrying", async () => {
  const seen: string[] = [];
  const call = async (input: { action: string }): Promise<AttachResult> => {
    seen.push(input.action);
    return { ok: false, message: "Verification failed on host." };
  };
  const ui = render(<AttachBanner threadId="thr_cli_fail" loop={sampleLoop} call={call} onAttached={() => { throw new Error("must not fire"); }} />);
  try {
    fireEvent.click(ui.getByRole("button", { name: "Attach existing loop" }));
    const alert = await ui.findByRole("alert");
    assert.match(alert.textContent ?? "", /Verification failed on host/);
    assert.deepEqual(seen, ["preview"]);
  } finally {
    cleanup();
  }
});

test("CardRow keeps Add to Looptender visible alongside a stale config warning and shows AttachBanner when an attachable loop is discovered", async () => {
  const ui = renderSlot(
    app.threadContextCardRows[0]!,
    { threadId: "thr_attach_card_1", projectId: "proj_example", environment: null },
    {
      rpc: {
        forThread: () => ({
          loops: [],
          errors: [],
          warnings: ["1 path in the Loop configs setting no longer exists on disk and was skipped. Remove stale entries with: bb plugin config keepgoing get configs"],
          attachable: sampleLoop,
        }),
        lineage: () => ({ child: false }),
        predecessor: () => ({}),
      },
    },
  );
  try {
    await ui.findByRole("button", { name: "Attach existing loop" });
    assert.ok(ui.getByRole("button", { name: "Add to Looptender" }));
    assert.match(ui.getByLabelText("Stale Loop configs warning").textContent ?? "", /1 path in the Loop configs setting no longer exists/);
  } finally {
    ui.lifecycle.unmount();
    cleanup();
  }
});

test("StaleConfigNotice renders nothing when there are no warnings", () => {
  const ui = render(<StaleConfigNotice warnings={[]} />);
  try {
    assert.equal(ui.container.firstChild, null);
  } finally {
    cleanup();
  }
});

test("BannerDetails renders AttachBanner via non-blocking discoverAttachable RPC when expanded", async () => {
  const details = app.threadContextSegments[0]!.details!;
  const ui = renderSlot(
    { component: details },
    { threadId: "thr_attach_banner_details", projectId: "proj_example", environment: null, segments: [], isExpanded: true, onToggle() {} },
    {
      rpc: {
        forThread: () => ({ loops: [], errors: [] }),
        discoverAttachable: () => ({ attachable: sampleLoop }),
        lineage: () => ({ child: false }),
        predecessor: () => ({}),
      },
    },
  );
  try {
    await ui.findByRole("button", { name: "Attach existing loop" });
    assert.ok(ui.getByText(/Example CLI loop/));
  } finally {
    ui.lifecycle.unmount();
    cleanup();
  }
});

test("AttachBanner guards state updates if unmounted while attach is in flight", async () => {
  let resolvePreview!: (value: AttachResult) => void;
  const call = () => new Promise<AttachResult>(r => { resolvePreview = r; });
  const ui = render(<AttachBanner threadId="thr_attach_unmount" loop={sampleLoop} call={call} onAttached={() => { throw new Error("must not fire after unmount"); }} />);
  fireEvent.click(ui.getByRole("button", { name: "Attach existing loop" }));
  ui.unmount();
  resolvePreview({ ok: true, ticket: "t1", message: "ok" });
  await new Promise(r => setTimeout(r, 10));
  cleanup();
});
