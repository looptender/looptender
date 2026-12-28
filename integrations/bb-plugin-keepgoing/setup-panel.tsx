import { TASK_MAX_BYTES, taskBytes, taskTextProblem } from "./task-text.ts";
import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { goalLabel } from "./status-details.ts";
import { cleanDisplayName, decisionsRecordPathSchema, DISPLAY_NAME_MAX_CHARS, displayNameFromPredecessor, displayNameFromTitle, type DecisionsChoice, fallbackSlug, normalizeDisplayName, slugFromDisplayName, slugFromPredecessor, slugFromTitle, successionFreshLine, type ContinuationCandidate, type SetupPlan, type SetupResult, type ThreadSetupMeta, type NamingFacts, type TitleChange } from "./setup-contract.ts";
import { issueText, nameIssues, projectPart, proposeCoordinator, proposeSuccessor, proposeTask, providerName, random4, takenNumbers, type KnownLoop, type LoopRole } from "./coordinator-name.ts";
import type { z } from "zod";
import type { setupInput } from "./setup-contract.ts";
import { labelOf, type NamedLoop } from "./loop-label.ts";
import { SetupStyles } from "./setup-style.tsx";
import { lostMessage } from "./setup-lost.ts";
import {
  continuityPointersSummary,
  shouldDefaultRenameNew,
  type HandoffWorkflowInput,
  type HandoffWorkflowResult,
  type WorktreeCheckResult,
} from "./handoff-workflow-contract.ts";
import { HandoffWorkflowChecklist, type HandoffStepsMap, type HandoffStepState } from "./handoff-workflow.tsx";

type Call = (input: z.infer<typeof setupInput>) => Promise<SetupResult>;
type HandoffCall = (input: HandoffWorkflowInput) => Promise<HandoffWorkflowResult>;
type Action = "preview" | "create" | "inspect" | "start" | "requestApproval" | "approvalStatus" | "retitle";
const NAME = /^[a-z0-9][a-z0-9-]{0,63}$/;
const APPROVAL_POLL_MS = 5_000;

function formatThreadSetup(meta: ThreadSetupMeta | undefined): string | undefined {
  if (!meta) return undefined;
  const provider = meta.providerLabel ?? meta.provider;
  const model = meta.modelLabel ?? meta.model;
  const base = [provider, model].filter(Boolean).join(" · ");
  if (!base) return undefined;
  return meta.reasoningLevel ? `${base} (${meta.reasoningLevel})` : base;
}

function continueLine(p: { loop: string; displayName?: string }): string {
  const name = p.displayName ?? p.loop;
  return `Create setup saves this setup and starts this loop. ${name} holds itself and is left as it is; it is archived after this loop's first completed check.`;
}

export const IDLE_SPACING_HELP_ON = "A wake after which no commit or tracked-file change is seen is followed by a longer wait: 10 minutes, doubling to 50 minutes at most. Files Git does not track yet are not counted. The cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured.";
export const IDLE_SPACING_HELP_OFF = "Left out: an idle thread is woken at every check.";
export function idleSpacingReview(s: SetupPlan["idleSpacing"]): string {
  if (!s) return "Not written: this looptender does not set up idle spacing. An idle thread is woken at every check.";
  if (s.written) return `Spaced when no commit or tracked-file change is seen after the last wake (files Git does not track yet are not counted): the next waits ${s.first ?? "a set time"}, doubling to ${s.max ?? "a set cap"} at most (progress.idle_spacing, no hold). The cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured. Clear "Space idle wakes when no change is seen" to leave it out.`;
  if (s.reason === "declined") return "Not written, as chosen: an idle thread is woken at every check.";
  if (s.reason === "observed_session") return "Not written: looptender only observes this session and sends it nothing, so there is no idle wake to space.";
  return "Not written.";
}

export function SetupPanel({ threadId, call, handoffCall, onChanged, onClose, onHandoffActiveChange, hideStart = false, continueFrom }: { threadId: string; call: Call; handoffCall?: HandoffCall; onChanged(): void; onClose?(): void; onHandoffActiveChange?(active: boolean): void; hideStart?: boolean; continueFrom?: string }) {
  const [intent, setIntent] = useState<"new" | "continue">("new");
  const [threadTitle, setThreadTitle] = useState<string | undefined>();
  const [threadMeta, setThreadMeta] = useState<ThreadSetupMeta | undefined>();
  const [candidates, setCandidates] = useState<ContinuationCandidate[]>([]);
  const [succeedsPath, setSucceedsPath] = useState("");
  const [renameNewChecked, setRenameNewChecked] = useState(false);
  const [renameNewTouched, setRenameNewTouched] = useState(false);
  const [renameOldChecked, setRenameOldChecked] = useState(true);
  const [archiveOldChecked, setArchiveOldChecked] = useState(false);
  const [renameNewState, setRenameNewState] = useState<HandoffStepState>({ status: "pending" });
  const [renameOldState, setRenameOldState] = useState<HandoffStepState>({ status: "pending" });
  const [archiveOldState, setArchiveOldState] = useState<HandoffStepState>({ status: "pending" });
  const [worktreeCheck, setWorktreeCheck] = useState<WorktreeCheckResult | undefined>();
  const [workflowBusy, setWorkflowBusy] = useState(false);
  const [latchedPredecessor, setLatchedPredecessor] = useState<{ threadId?: string; configPath: string; label: string } | undefined>();
  const [sentLoop, setSentLoop] = useState<NamedLoop | undefined>();
  const [latchedPlan, setLatchedPlan] = useState<SetupPlan | undefined>();
  const [handoffTicket, setHandoffTicket] = useState<string | undefined>();
  const [repoText, setRepoText] = useState<string | undefined>();
  const [sentRepos, setSentRepos] = useState<string[] | undefined>();
  const [continueGone, setContinueGone] = useState<"gone" | "unconfirmed" | undefined>();
  const [nameState, setNameState] = useState<{ value: string; fromPredecessor: boolean }>(() => ({
    value: fallbackSlug(threadId),
    fromPredecessor: false,
  }));
  const [nameEdited, setNameEdited] = useState(false);
  const [naming, setNaming] = useState<NamingFacts | undefined>();
  const [role, setRole] = useState<LoopRole | undefined>();
  const [rand] = useState(random4);
  const [keepMine, setKeepMine] = useState(false);
  const [projectChoice, setProjectChoice] = useState<string | undefined>();
  const [titleTicked, setTitleTicked] = useState(true);
  const titleSentRef = useRef<TitleChange | undefined>(undefined);
  const [customSlug, setCustomSlug] = useState("");
  const [withGoal, setWithGoal] = useState(true);
  const [spaceIdle, setSpaceIdle] = useState(true);
  const [decisionsOn, setDecisionsOn] = useState(false);
  const [decisionsPath, setDecisionsPath] = useState("");
  const [decisionsCreate, setDecisionsCreate] = useState(true);
  const [carryOver, setCarryOver] = useState(true);
  const [followStandard, setFollowStandard] = useState(false);
  const [standardRoutes, setStandardRoutes] = useState(false);
  const [takeover, setTakeover] = useState<"on" | "off">("off");
  const [offer, setOffer] = useState<{ provider: string; model: string }>();
  const [takeoverNone, setTakeoverNone] = useState(false);
  const [task, setTask] = useState("");
  const [conversation, setConversation] = useState<"none" | "unknown">("unknown");
  const [chosen, setChosen] = useState<"conversation" | "own" | undefined>();
  const [note, setNote] = useState("");
  const [result, setResult] = useState<SetupResult>();
  const [busy, setBusy] = useState(true);
  const [pending, setPending] = useState<Action>("inspect");
  const [created, setCreated] = useState(false);
  const [startMode, setStartMode] = useState<"service" | "background" | null>(null);
  const previewRef = useRef<HTMLDivElement>(null);
  const doneRef = useRef<HTMLHeadingElement>(null);
  const newTabRef = useRef<HTMLButtonElement>(null);
  const continueTabRef = useRef<HTMLButtonElement>(null);
  const uid = useId();
  const newTabId = `kgs-tab-new-${uid}`;
  const continueTabId = `kgs-tab-continue-${uid}`;
  const panelId = `kgs-tabpanel-${uid}`;
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);
  useEffect(() => {
    let mounted = true;
    call({ action: "inspect", threadId, ...(continueFrom ? { predecessor: true as const } : {}) }).then(r => {
      if (!mounted) return;
      setResult(r);
      setStandardRoutes(r.standardRoutes === true);
      setConversation(r.conversation ?? "unknown");
      setThreadTitle(r.threadTitle);
      if (r.threadMeta) setThreadMeta(r.threadMeta);
      if (r.continuationCandidates) setCandidates(r.continuationCandidates);
      if (r.naming) setNaming(r.naming);
      const existingLoops = (r.continuationCandidates ?? []).map(c => c.loop);
      const freshSuggested = displayNameFromTitle(r.threadTitle) ?? slugFromTitle(r.threadTitle, threadId, existingLoops, r.threadMeta);
      if (r.threadTitle || existingLoops.length > 0) {
        setNameState(prev => prev.value === fallbackSlug(threadId) ? { value: freshSuggested, fromPredecessor: false } : prev);
      }
      const preselected = continueFrom && r.predecessor?.configPath === continueFrom ? (r.continuationCandidates ?? []).find(c => c.configPath === continueFrom) : undefined;
      if (continueFrom && !preselected) setContinueGone(r.predecessorChecked === true ? "gone" : "unconfirmed");
      if (preselected) {
        setIntent("continue");
        setSucceedsPath(preselected.configPath);
        const suggested = displayNameFromPredecessor(preselected, r.threadTitle);
        setNameState(prev => (
          (prev.value === fallbackSlug(threadId) || prev.value === freshSuggested)
            ? { value: suggested.value, fromPredecessor: !suggested.fromTitle }
            : prev
        ));
        setRenameNewChecked(shouldDefaultRenameNew(r.threadTitle, suggested.value));
      } else {
        setRenameNewChecked(shouldDefaultRenameNew(r.threadTitle, freshSuggested));
      }
    })
      .catch(e => { if (mounted) setResult({ ok: false, message: lostMessage("inspect", e, 0, fallbackSlug(threadId)) }); })
      .finally(() => { if (mounted) setBusy(false); });
    return () => { mounted = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId, call]);
  const empty = conversation === "none";
  const mode = chosen ?? (empty ? "own" : "conversation");
  const selectedCandidate = candidates.find(c => c.configPath === succeedsPath);
  const existingLoops = candidates.map(c => c.loop);
  const knownLoops: KnownLoop[] = candidates.map(c => ({ loop: c.loop, ...(c.displayName ? { displayName: c.displayName } : {}), sameProject: c.sameProject, live: !c.archived && c.controlState !== "stopped" && c.controlState !== "completed" }));
  const provider = providerName(threadMeta);
  const effectiveRole: LoopRole | undefined = intent === "new" && naming ? role ?? (naming.lane ? "task" : "coordinator") : undefined;
  const coordinator = effectiveRole === "coordinator" ? proposeCoordinator({ facts: naming, provider, loops: knownLoops, random4: rand, ...(projectChoice ? { project: projectChoice } : {}) }) : undefined;
  const proposal = coordinator
    ?? (effectiveRole === "task" ? proposeTask({ facts: naming, title: threadTitle, loops: knownLoops, random4: rand }) : undefined)
    ?? (intent === "continue" && selectedCandidate && naming ? proposeSuccessor(selectedCandidate, provider, knownLoops) : undefined);
  const name = proposal && !nameEdited ? proposal.name : nameState.value;
  const nameFromPredecessor = proposal && !nameEdited ? false : nameState.fromPredecessor;
  const issues = coordinator && nameEdited && !keepMine ? nameIssues(name, { project: coordinator.project, provider, taken: takenNumbers(coordinator.project.project, knownLoops) }) : [];
  const singleLineName = normalizeDisplayName(name);
  const nameTooLong = [...singleLineName].length > DISPLAY_NAME_MAX_CHARS;
  const cleanedName = cleanDisplayName(name);
  const autoSlug = proposal ? proposal.id : intent === "continue" && selectedCandidate && !nameEdited
    ? slugFromPredecessor(selectedCandidate, existingLoops, threadMeta)
    : slugFromDisplayName(name, threadId, existingLoops, threadMeta);
  const slug = customSlug !== "" ? customSlug : autoSlug;
  const slugOk = NAME.test(slug);
  const customSlugInvalid = customSlug !== "" && !NAME.test(customSlug);
  const nameProblem = !cleanedName
    ? "Enter a loop name with at least one letter or digit."
    : nameTooLong
      ? `Loop names can be at most ${DISPLAY_NAME_MAX_CHARS} characters.`
      : !slugOk && !customSlugInvalid
        ? "Include at least one ASCII letter or digit, or set a custom Loop ID (slug) in Options."
        : null;
  const nameOk = !nameProblem && slugOk && issues.length === 0;
  const typedProject = coordinator ? projectPart(cleanedName) : "";
  const projectSpelling = coordinator && !keepMine && issues.length === 0 && typedProject && typedProject !== naming?.remembered && (projectChoice !== undefined || (nameEdited && typedProject !== coordinator.project.project)) ? typedProject : undefined;
  const titleChange: TitleChange | undefined = coordinator && titleTicked && cleanedName && cleanedName !== (threadTitle ?? "") ? { from: threadTitle ?? "", to: cleanedName } : undefined;
  const displayNameToSend = cleanedName && cleanedName !== slug && !(intent === "continue" && nameFromPredecessor && !nameEdited)
    ? cleanedName
    : undefined;
  const decisionsOk = !decisionsOn || decisionsRecordPathSchema.safeParse(decisionsPath).success;
  const continuing = intent === "continue";
  const decisionsChoice: DecisionsChoice | undefined = decisionsOn && decisionsOk && decisionsPath
    ? { path: decisionsPath, create: decisionsCreate }
    : continuing && !carryOver ? "decline" : undefined;
  const taskNeeded = mode === "own" && !task.trim();
  const taskProblem = mode === "own" ? taskTextProblem(task) : null;
  const taskByteCount = taskBytes(task);
  const continueMissing = intent === "continue" && !succeedsPath;

  function resetHandoffSteps() {
    setRenameNewState({ status: "pending" });
    setRenameOldState({ status: "pending" });
    setArchiveOldState({ status: "pending" });
    setWorktreeCheck(undefined);
    setLatchedPredecessor(undefined);
    setLatchedPlan(undefined);
    setHandoffTicket(undefined);
  }

  function selectIntent(next: "new" | "continue") {
    if (next === intent) return;
    setIntent(next);
    setRepoText(undefined); setSentRepos(undefined);
    resetHandoffSteps();
    edit();
    if (!nameEdited) {
      if (next === "continue" && selectedCandidate) {
        const suggested = displayNameFromPredecessor(selectedCandidate, threadTitle);
        setNameState({ value: suggested.value, fromPredecessor: !suggested.fromTitle });
        if (!renameNewTouched) setRenameNewChecked(shouldDefaultRenameNew(threadTitle, suggested.value));
      } else if (next === "new") {
        setNameState({ value: displayNameFromTitle(threadTitle) ?? slugFromTitle(threadTitle, threadId, existingLoops, threadMeta), fromPredecessor: false });
      }
    } else if (next === "continue" && !renameNewTouched) {
      setRenameNewChecked(shouldDefaultRenameNew(threadTitle, cleanedName));
    }
  }

  function selectPredecessor(configPath: string) {
    setSucceedsPath(configPath);
    setRepoText(undefined); setSentRepos(undefined);
    resetHandoffSteps();
    edit();
    const match = candidates.find(c => c.configPath === configPath);
    if (match && !nameEdited) {
      const suggested = displayNameFromPredecessor(match, threadTitle);
      setNameState({ value: suggested.value, fromPredecessor: !suggested.fromTitle });
      if (!renameNewTouched) setRenameNewChecked(shouldDefaultRenameNew(threadTitle, suggested.value));
    } else if (!renameNewTouched) {
      setRenameNewChecked(shouldDefaultRenameNew(threadTitle, cleanedName));
    }
  }

  function handleTabKeyDown(e: KeyboardEvent<HTMLButtonElement>) {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    const next = intent === "new" ? "continue" : "new";
    selectIntent(next);
    (next === "new" ? newTabRef : continueTabRef).current?.focus();
  }

  const workflowOptsRef = useRef({
    renameNewChecked,
    renameOldChecked,
    archiveOldChecked,
    cleanedName,
    handoffTicket,
  });
  workflowOptsRef.current = {
    renameNewChecked,
    renameOldChecked,
    archiveOldChecked,
    cleanedName,
    handoffTicket,
  };

  function handoffAppForm(ticketOverride?: string) {
    const t = ticketOverride ?? workflowOptsRef.current.handoffTicket;
    return { form: "continue" as const, ...(t ? { ticket: t } : {}) };
  }

  async function runRenameNewStep(titleToUse: string, ticketOverride?: string) {
    if (!handoffCall) return;
    if (!workflowOptsRef.current.renameNewChecked) {
      if (mountedRef.current) setRenameNewState({ status: "skipped", detail: "Skipped (unchecked)." });
      return;
    }
    if (!titleToUse) {
      if (mountedRef.current) setRenameNewState({ status: "skipped", detail: "No thread title provided." });
      return;
    }
    if (mountedRef.current) setRenameNewState({ status: "running", detail: `Renaming this thread to "${titleToUse}"…` });
    try {
      const res = await handoffCall({
        action: "renameNew",
        threadId,
        title: titleToUse,
        appForm: handoffAppForm(ticketOverride),
      });
      if (!mountedRef.current) return;
      setRenameNewState({ status: res.ok ? "done" : "blocked", detail: res.message });
    } catch {
      if (!mountedRef.current) return;
      setRenameNewState({ status: "blocked", detail: "Could not rename this thread; continuing handoff." });
    }
  }

  async function runRetireStep(pred: { threadId?: string; configPath?: string; label: string }, ticketOverride?: string) {
    if (!handoffCall) return;
    if (!pred.threadId) {
      if (mountedRef.current) setRenameOldState({ status: "skipped", detail: "Earlier thread ID is unavailable." });
      return;
    }
    if (mountedRef.current) {
      setWorkflowBusy(true);
      setRenameOldState({ status: "running", detail: "Appending (retired) to the earlier thread…" });
    }
    try {
      const res = await handoffCall({
        action: "renameOldRetired",
        threadId,
        predecessorThreadId: pred.threadId,
        ...(pred.configPath ? { predecessorConfigPath: pred.configPath } : {}),
        fallbackTitle: pred.label,
        appForm: handoffAppForm(ticketOverride),
      });
      if (!mountedRef.current) return;
      setRenameOldState({ status: res.ok ? "done" : "blocked", detail: res.message });
    } catch {
      if (!mountedRef.current) return;
      setRenameOldState({ status: "blocked", detail: "Could not reach BB to rename the earlier thread." });
    } finally {
      if (mountedRef.current) setWorkflowBusy(false);
    }
  }

  async function runArchiveStep(pred: { threadId?: string; configPath?: string; label: string }, ticketOverride?: string) {
    if (!handoffCall) return;
    if (!pred.threadId) {
      if (mountedRef.current) setArchiveOldState({ status: "skipped", detail: "Earlier thread ID is unavailable." });
      return;
    }
    if (mountedRef.current) {
      setWorkflowBusy(true);
      setArchiveOldState({ status: "running", detail: "Checking predecessor's descendant worktrees before archiving…" });
    }
    try {
      const res = await handoffCall({
        action: "archiveOld",
        threadId,
        predecessorThreadId: pred.threadId,
        ...(pred.configPath ? { predecessorConfigPath: pred.configPath } : {}),
        appForm: handoffAppForm(ticketOverride),
      });
      if (!mountedRef.current) return;
      if (res.worktreeCheck) setWorktreeCheck(res.worktreeCheck);
      setArchiveOldState({ status: res.ok && res.archived ? "done" : "blocked", detail: res.message });
    } catch {
      if (!mountedRef.current) return;
      const failClosed: WorktreeCheckResult = {
        verdict: "unverified",
        checkedWorktrees: 0,
        dirtyChildren: [],
        reason: "Could not verify descendant worktrees; archival blocked to protect uncommitted work.",
      };
      setWorktreeCheck(failClosed);
      setArchiveOldState({ status: "blocked", detail: failClosed.reason });
    } finally {
      if (mountedRef.current) setWorkflowBusy(false);
    }
  }

  async function runPostLatchSteps(pred: { threadId?: string; configPath?: string; label: string }, ticketOverride?: string) {
    if (!handoffCall) return;
    if (!pred.threadId) {
      if (mountedRef.current) {
        setRenameOldState({ status: "skipped", detail: "Earlier thread ID is unavailable." });
        setArchiveOldState({ status: "skipped", detail: "Earlier thread ID is unavailable." });
      }
      return;
    }
    if (workflowOptsRef.current.renameOldChecked) {
      await runRetireStep(pred, ticketOverride);
    } else if (mountedRef.current) {
      setRenameOldState({ status: "skipped", detail: "Skipped (unchecked). You can still retire it below." });
    }
    if (workflowOptsRef.current.archiveOldChecked) {
      await runArchiveStep(pred, ticketOverride);
    }
  }

  async function retryTitle() {
    const change = titleSentRef.current;
    if (!change) return;
    setBusy(true); setPending("retitle");
    try {
      const r = await call({ action: "retitle", threadId, title: change, appForm: { form: "add" } });
      if (!mountedRef.current) return;
      setResult(prev => prev ? { ...prev, ...(r.title ? { title: r.title } : {}), message: r.message } : r);
      if (r.ok) onChanged();
    } catch (e) {
      if (mountedRef.current && e) setResult(prev => prev ? { ...prev, ok: false, message: "Setting the thread's title did not finish. The loop is saved; refresh to see the thread's title before trying again." } : prev);
    } finally { if (mountedRef.current) setBusy(false); }
  }

  async function act(action: Action, takeoverOverride?: "on" | "off", requestId?: string) {
    if ((action === "preview" || action === "create" || action === "requestApproval") && taskProblem) return;
    setBusy(true); setPending(action);
    if (action === "create" || action === "requestApproval") setSentLoop({ loop: slug, displayName: result?.plan?.displayName ?? displayNameToSend });
    const began = Date.now();
    const effectiveTakeover = takeoverOverride ?? takeover;
    if (action === "create") titleSentRef.current = intent === "new" ? titleChange : undefined;
    try {
      const follow = followStandard && standardRoutes;
      const succeeds = intent === "continue" && succeedsPath ? succeedsPath : undefined;
      const typedRepos = (repoText ?? "").split("\n").map(l => l.trim()).filter(Boolean);
      const repositories = !succeeds ? undefined : action === "create" ? sentRepos : repoText !== undefined && typedRepos.length ? typedRepos : undefined;
      const r = await call({
        action,
        threadId,
        ...(action === "approvalStatus" && requestId ? { requestId } : {}),
        ...(action === "preview" || action === "create" || action === "requestApproval"
          ? {
              name: slug,
              ...(displayNameToSend ? { displayName: displayNameToSend } : {}),
              mode,
              ...(mode === "conversation" ? { note } : { task }),
              withGoal,
              ...(spaceIdle ? {} : { idleSpacing: "off" as const }),
              ...(succeeds ? { succeeds } : {}),
              ...(repositories ? { repositories } : {}),
              ...(decisionsChoice !== undefined && (decisionsChoice !== "decline" || succeeds) ? { decisionsRecord: decisionsChoice } : {}),
              ...(action !== "requestApproval" && result?.ticket ? { ticket: result.ticket } : {}),
              ...(succeeds ? { appForm: { form: "continue", ...(action === "create" && result?.ticket ? { ticket: result.ticket } : {}) } } : {}),
              ...(!succeeds && action === "create" && (titleChange || projectSpelling) ? { appForm: { form: "add" as const }, ...(titleChange ? { title: titleChange } : {}), ...(projectSpelling ? { projectSpelling } : {}) } : {}),
              ...(follow ? { followStandard: true } : { takeover: effectiveTakeover }),
            }
          : {}),
      });
      if (!mountedRef.current) return;
      if (r.plan?.takeoverOffer) {
        setOffer(r.plan.takeoverOffer);
        setTakeoverNone(false);
        if (effectiveTakeover === "on") setTakeover("on");
      } else if (action === "preview" && effectiveTakeover === "on" && r.ok) {
        setTakeover("off");
        setTakeoverNone(true);
      }
      if (r.threadMeta) setThreadMeta(r.threadMeta);
      if (action === "preview" && r.ok && r.plan?.succeeds) {
        setSentRepos(repositories);
        if (r.plan.repositories) setRepoText(r.plan.repositories.map(x => x.path).join("\n"));
      }
      const keepStarted = action === "inspect" && result?.started === true && r.started === undefined && !r.canStart;
      if (r.started === true) {
        setStartMode(/user service installed/i.test(r.message) ? "service" : "background");
      } else if (!keepStarted) {
        setStartMode(null);
      }
      const latchedNow = Boolean(r.record || r.approvalRequest?.status === "approved");
      const predInfo = intent === "continue" ? {
        threadId: selectedCandidate?.threadId,
        configPath: succeedsPath,
        label: selectedCandidate?.displayName ?? selectedCandidate?.loop ?? result?.plan?.succeeds?.displayName ?? result?.plan?.succeeds?.loop ?? r.approvalRequest?.predecessorLoop ?? "earlier loop",
      } : undefined;
      const freshTicket = r.handoffTicket ?? workflowOptsRef.current.handoffTicket;
      if (latchedNow && intent === "continue" && predInfo) {
        setLatchedPredecessor(predInfo);
        if (result?.plan) setLatchedPlan(result.plan);
        if (r.handoffTicket) setHandoffTicket(r.handoffTicket);
        onHandoffActiveChange?.(true);
      }
      setResult({
        ...r,
        ...(!r.ok && action === "create" && !r.record ? { plan: result?.plan } : {}),
        ...(!r.record && (action === "inspect" || action === "start") ? { record: result?.record } : {}),
        ...(keepStarted ? { started: true } : {}),
      });
      if (latchedNow) {
        setTask(""); setNote("");
        if (action === "create") setCreated(true);
        onChanged();
        if (intent === "continue" && predInfo && handoffCall) {
          if (renameNewState.status === "pending") {
            await runRenameNewStep(workflowOptsRef.current.cleanedName, freshTicket);
          }
          await runPostLatchSteps(predInfo, freshTicket);
        }
      }
    } catch (e) {
      if (!mountedRef.current) return;
      if (action !== "inspect" || !result?.started) setStartMode(null);
      const lostAction = action === "requestApproval" || action === "approvalStatus" ? "preview" : action === "retitle" ? "inspect" : action;
      setResult({ ok: false, record: result?.record, plan: result?.plan, approvalRequest: result?.approvalRequest, ...(action === "inspect" && result?.started ? { started: true } : {}), message: lostMessage(lostAction, e, Math.round((Date.now() - began) / 1000), slug || name) });
    }
    finally { if (mountedRef.current) setBusy(false); }
  }
  const actRef = useRef(act);
  actRef.current = act;
  const pendingApprovalId = result?.approvalRequest?.status === "pending" ? result.approvalRequest.id : undefined;
  useEffect(() => {
    if (!pendingApprovalId || busy) return;
    const timer = setTimeout(() => {
      void actRef.current("approvalStatus", undefined, pendingApprovalId);
    }, APPROVAL_POLL_MS);
    return () => clearTimeout(timer);
  }, [pendingApprovalId, busy]);
  useEffect(() => { if (result?.ticket && !busy) previewRef.current?.focus(); }, [result?.ticket, busy]);
  useEffect(() => { if (created && result?.record) doneRef.current?.focus(); }, [created, result?.record]);
  const edit = () => { setResult(undefined); setStartMode(null); };
  const handleClose = () => { onHandoffActiveChange?.(false); onClose?.(); };
  const anyBusy = busy || workflowBusy;
  const latched = Boolean(result?.record || result?.approvalRequest?.status === "approved");
  const effectivePredecessor = latchedPredecessor ?? (selectedCandidate ? {
    threadId: selectedCandidate.threadId,
    configPath: selectedCandidate.configPath,
    label: selectedCandidate.displayName ?? selectedCandidate.loop,
  } : undefined);
  const savedLoop: NamedLoop | undefined = result?.record && result.recordName ? { loop: result.record.loop, displayName: result.recordName } : undefined;
  const knownNames: NamedLoop[] = [...(sentLoop ? [sentLoop] : []), ...(savedLoop ? [savedLoop] : []), ...candidates];
  const shownName = (id: string) => labelOf(knownNames.find(l => l.loop === id) ?? { loop: id }, knownNames);
  const continuityItems = continuityPointersSummary(result?.plan ?? latchedPlan, selectedCandidate, { decisionsOn, carryOver });
  const latchStepState: HandoffStepState = busy && (pending === "create" || pending === "start" || pending === "requestApproval" || pending === "approvalStatus")
    ? {
        status: "running",
        detail: pending === "requestApproval"
          ? "Filing panel handoff approval request…"
          : pending === "approvalStatus"
            ? "Checking Dock/Panel approval status…"
            : "Latching Looptender on this thread…",
      }
    : result?.record
      ? {
          status: "done",
          detail: result.started
            ? `Looptender latched and supervising (${shownName(result.record.loop)}).`
            : `Successor loop ${shownName(result.record.loop)} created on this thread.`,
        }
      : result?.approvalRequest?.status === "approved"
        ? {
            status: "done",
            detail: `Approved in Looptender's panel (${shownName(result.approvalRequest.createdLoop ?? result.approvalRequest.targetLoop ?? slug)}).`,
          }
        : result?.approvalRequest?.status === "pending"
          ? {
              status: "awaiting_approval",
              detail: "Waiting for your approval in Looptender's panel (outside BB). Steps 4 and 5 stay held until approved.",
            }
          : result?.approvalRequest && (result.approvalRequest.status === "rejected" || result.approvalRequest.status === "expired")
            ? {
                status: "blocked",
                detail: `Panel approval request ${result.approvalRequest.status}. Earlier thread was not changed.`,
              }
            : result?.refused?.code === "predecessor_held"
              ? {
                  status: "blocked",
                  detail: "Earlier loop is held. Request approval in Looptender's panel below to continue; earlier thread will not be changed until approved.",
                }
              : result && !result.ok
                ? { status: "blocked", detail: result.message }
                : result?.plan
                  ? { status: "pending", detail: "Preview ready. Click Create setup to latch Looptender." }
                  : { status: "pending" };
  const handoffSteps: HandoffStepsMap = {
    rename_new: renameNewState.status !== "pending"
      ? renameNewState
      : latched && !renameNewChecked
        ? { status: "skipped", detail: "Skipped (unchecked)." }
        : { status: "pending" },
    latch_looptender: latchStepState,
    continuity_summary: { status: latched || result?.plan ? "done" : "pending" },
    rename_old: renameOldState.status !== "pending"
      ? renameOldState
      : !latched
        ? { status: "pending", detail: "Held until Step 2 latches Looptender." }
        : !effectivePredecessor?.threadId
          ? { status: "skipped", detail: "Earlier thread ID is unavailable." }
          : { status: "pending", detail: "Ready to append (retired) to the earlier thread." },
    archive_old: archiveOldState.status !== "pending"
      ? archiveOldState
      : !latched
        ? { status: "pending", detail: "Held until Step 2 latches Looptender." }
        : !effectivePredecessor?.threadId
          ? { status: "skipped", detail: "Earlier thread ID is unavailable." }
          : { status: "pending", detail: "Explicit step: verify child worktrees are clean before archiving the earlier thread." },
  };
  const handoffChecklist = continuing ? (
    <HandoffWorkflowChecklist
      threadId={threadId}
      targetTitle={cleanedName || slug}
      predecessorLabel={effectivePredecessor?.label}
      predecessorThreadId={effectivePredecessor?.threadId}
      continuityItems={continuityItems}
      steps={handoffSteps}
      renameNew={renameNewChecked}
      onToggleRenameNew={checked => { setRenameNewChecked(checked); setRenameNewTouched(true); }}
      renameOld={renameOldChecked}
      onToggleRenameOld={setRenameOldChecked}
      archiveOld={archiveOldChecked}
      onToggleArchiveOld={setArchiveOldChecked}
      worktreeCheck={worktreeCheck}
      latched={latched}
      busy={anyBusy}
      canRunWorkflowRpc={Boolean(handoffCall)}
      onRunRetire={effectivePredecessor?.threadId ? () => { void runRetireStep(effectivePredecessor); } : undefined}
      onRunArchive={effectivePredecessor?.threadId ? () => { void runArchiveStep(effectivePredecessor); } : undefined}
    />
  ) : null;
  const previewedRepoText = result?.plan?.succeeds && result.plan.repositories ? result.plan.repositories.map(x => x.path).join("\n") : undefined;
  const reposChanged = previewedRepoText !== undefined && repoText !== undefined && (repoText ?? "").split("\n").map(l => l.trim()).filter(Boolean).join("\n") !== previewedRepoText;
  const following = followStandard && standardRoutes;
  const threadSummary = formatThreadSetup(result?.threadMeta ?? threadMeta);
  const message = result && <p className="msg" role={result.ok ? "status" : "alert"}>{result.message}</p>;
  const minimizeButton = onClose ? (
    <button type="button" className="kgs-min" aria-label="Minimize Add to Looptender" title="Minimize Add to Looptender" onClick={handleClose}>
      Minimize
    </button>
  ) : null;
  if (result?.record) {
    const started = result.started === true;
    const savedSetup = threadSummary ?? result.record.provider;
    const runningSummary = (startMode === "service" || /user service installed/i.test(result.message))
      ? "user service installed"
      : "background supervisor launched";
    if (started) {
      return <section className="kgs" aria-label="Set up thread supervision">
        <SetupStyles />
        <div className="card done">
          <div className="kgs-head">
            <h3 ref={doneRef} tabIndex={-1}>Supervision started</h3>
            {minimizeButton}
          </div>
          <dl>
            <dt>Loop</dt><dd>{shownName(result.record.loop)}</dd>
            <dt>Setup</dt><dd>{savedSetup}</dd>
            <dt>Running</dt><dd>{runningSummary}</dd>
          </dl>
          {result.warnings && result.warnings.length > 0 && <div className="warn" role="status">
            {result.warnings.map((w, i) => <p key={i}>{w}</p>)}
          </div>}
          {handoffChecklist}
          <div className="actions"><div className="row"><button type="button" className="btn primary" disabled={workflowBusy} onClick={handleClose}>Done</button></div></div>
          <details><summary>Details &amp; diagnostics{result.checks ? ` (${result.checks.length})` : ""}</summary>
            <dl>
              <dt>Goal</dt><dd>{goalLabel(result.goal, result.goalState)}</dd>
              <dt>Loop ID</dt><dd>{result.record.loop}</dd>
              <dt>Configuration</dt><dd>{result.record.configPath}</dd>
              {result.record.followsStandard && <><dt>Routes</dt><dd>Follows your standard route list; hands off to it on a rate limit.</dd></>}
            </dl>
            <p className="help">Next: nothing to do. looptender now checks on its own; use Pause or Stop in the looptender controls on this thread to hold it.</p>
            {message}
            <div className="actions"><div className="row"><button type="button" className="btn" disabled={anyBusy} onClick={() => void act("inspect")}>Refresh diagnostics</button></div></div>
            {result.checks && <ul>{result.checks.map((c, i) => <li key={`${c.id}-${i}`}>{c.status}: {c.message}{c.fix && ` ${c.fix}`}</li>)}</ul>}
          </details>
        </div>
        {anyBusy && <p role="status" className="help">Checking…</p>}
      </section>;
    }
    return <section className="kgs" aria-label="Set up thread supervision">
      <SetupStyles />
      <div className="card done">
        <div className="kgs-head">
          <h3 ref={doneRef} tabIndex={-1}>{created ? "Setup created, switched off" : "Setup saved for this thread"}</h3>
          {minimizeButton}
        </div>
        <dl>
          <dt>Loop</dt><dd>{shownName(result.record.loop)}</dd>
          <dt>Setup</dt><dd>{savedSetup}</dd>
          <dt>Goal</dt><dd>{goalLabel(result.goal, result.goalState)}</dd>
          {created && <><dt>Running</dt><dd>No. The loop is saved switched off and sends nothing until it is started.</dd></>}
          {result.title && <><dt>Thread title</dt><dd>{result.title.outcome === "set" ? result.title.to : result.title.outcome === "unavailable" ? "Left as it is" : "Not changed"}</dd></>}
        </dl>
        {result.title && (result.title.outcome === "changed" || result.title.outcome === "failed") && titleSentRef.current && <div className="actions">
          <p className="help">{result.title.outcome === "changed" ? "The thread was renamed after the review, so its title was left alone." : "The thread's title could not be changed."}</p>
          <div className="row"><button type="button" className="btn" disabled={anyBusy} onClick={() => void retryTitle()}>Try again</button></div>
        </div>}
        {result.warnings && result.warnings.length > 0 && <div className="warn" role="status">
          {result.warnings.map((w, i) => <p key={i}>{w}</p>)}
        </div>}
        {handoffChecklist}
        {result.canStart && !hideStart && <div className="actions">
          <p className="help">Enables the loop and starts a background supervisor on this host.</p>
          <div className="row">
            <button type="button" className="btn primary" disabled={anyBusy} onClick={() => void act("start")}>Start background supervision</button>
            <button type="button" className="btn" disabled={anyBusy} onClick={() => void act("inspect")}>Refresh diagnostics</button>
            {continuing && onClose && <button type="button" className="btn" disabled={workflowBusy} onClick={handleClose}>Done</button>}
          </div>
        </div>}
        {result.canStart && hideStart && <p className="help">Next: start it with the looptender control at the top of this thread.</p>}
        {!(result.canStart && !hideStart) && <div className="actions"><div className="row">
          <button type="button" className="btn" disabled={anyBusy} onClick={() => void act("inspect")}>Refresh diagnostics</button>
          {continuing && onClose && <button type="button" className="btn primary" disabled={workflowBusy} onClick={handleClose}>Done</button>}
        </div></div>}
        <details><summary>Configuration &amp; paths</summary>
          <dl>
            <dt>Loop ID</dt><dd>{result.record.loop}</dd>
            <dt>Configuration</dt><dd>{result.record.configPath}</dd>
            {result.record.followsStandard && <><dt>Routes</dt><dd>Follows your standard route list; hands off to it on a rate limit.</dd></>}
          </dl>
        </details>
        {message}
      </div>
      {result.checks && <details><summary>Diagnostics ({result.checks.length})</summary>
        <ul>{result.checks.map((c, i) => <li key={`${c.id}-${i}`}>{c.status}: {c.message}{c.fix && ` ${c.fix}`}</li>)}</ul>
      </details>}
      {anyBusy && <p role="status" className="help">Checking…</p>}
    </section>;
  }
  const busyText = pending === "preview" ? "Previewing (creates nothing)…" : pending === "create" ? "Creating setup…" : pending === "requestApproval" ? "Filing panel approval request…" : pending === "approvalStatus" ? "Checking approval status…" : pending === "retitle" ? "Setting the thread’s title…" : "Checking setup…";
  const optionSummary = [withGoal ? "goal on" : "goal off", decisionsOn ? "decisions record" : continuing && !carryOver ? "no decisions record" : null, following ? "standard routes" : takeover === "on" && offer ? `takeover: ${offer.provider}` : null].filter(Boolean).join(" · ");
  const previewSetupLabel = formatThreadSetup(result?.threadMeta ?? threadMeta) ?? result?.plan?.provider;
  const handoffSummary = result?.plan?.routes
    ? `Standard route list (${result.plan.routes.apply.length} route${result.plan.routes.apply.length === 1 ? "" : "s"}) on rate limit.`
    : result?.plan?.takeover
      ? `Takeover on ${result.plan.takeover.provider} (${result.plan.takeover.model}) on usage limit.`
      : "No fallbacks; automatic handoff is off.";
  return <section className="kgs" aria-label="Set up thread supervision" aria-busy={anyBusy}>
    <SetupStyles />
    <div className="kgs-head">
      <div>
        <h3>{continuing ? "End-to-End Looptender Handoff" : "Add to Looptender"}</h3>
        <p className="lead">{continuing
          ? "Handles thread rename, Looptender latch, continuity pointers, old-thread retirement, and safe archival."
          : threadSummary ? `Running on ${threadSummary}. Starts switched off.` : "Preview first; new loops start switched off."}</p>
      </div>
      {minimizeButton}
    </div>
    <div className="tabs" role="tablist" aria-label="Setup mode">
      <button ref={newTabRef} id={newTabId} type="button" role="tab" className="tab" tabIndex={intent === "new" ? 0 : -1} aria-selected={intent === "new"} aria-controls={panelId} disabled={busy} onKeyDown={handleTabKeyDown} onClick={() => selectIntent("new")}>
        New loop
      </button>
      <button ref={continueTabRef} id={continueTabId} type="button" role="tab" className="tab" tabIndex={intent === "continue" ? 0 : -1} aria-selected={intent === "continue"} aria-controls={panelId} disabled={busy} onKeyDown={handleTabKeyDown} onClick={() => selectIntent("continue")}>
        Continue existing{candidates.length > 0 ? ` (${candidates.length})` : ""}
      </button>
    </div>
    {continueGone && <p className="help" role="status">{continueGone === "gone" ? "That loop no longer continues here, so none is chosen." : "Could not confirm that loop still continues here, so none is chosen."} Choose a loop to continue, or set up a new one.</p>}
    <div className="kgs-intent-help">
      <p className="help"><strong>New loop:</strong> For a brand-new goal on this thread. (If you&apos;re continuing an existing supervised BB thread directly, it&apos;s already covered.)</p>
      <p className="help"><strong>Continue existing:</strong> You opened a new BB thread to take over an older loop&apos;s goal — runs the End-to-End Looptender Handoff Workflow (rename new thread, latch Looptender, continuity pointers, retire &amp; safely archive old thread).</p>
    </div>
    <div id={panelId} role="tabpanel" aria-labelledby={intent === "new" ? newTabId : continueTabId}>
    {intent === "continue" && <div className="field">
      <label htmlFor={`kgs-succeeds-${threadId}`}>Loop to continue</label>
      {candidates.length > 0 ? <>
        <select id={`kgs-succeeds-${threadId}`} aria-label="Loop to continue" value={succeedsPath} disabled={busy} onChange={e => selectPredecessor(e.target.value)}>
          <option value="">Choose an existing loop</option>
          {candidates.map(c => <option key={c.configPath} value={c.configPath}>
            {labelOf(c, candidates)}
            {!c.sameProject && c.project ? ` · ${c.project}` : ""}
            {` · ${c.archived ? "archived" : c.controlState}`}
          </option>)}
        </select>
        <span className="help">The old loop will be archived automatically once this new loop completes its first check; nothing is deleted.</span>
      </> : <p className="help">No existing loops found on this host.</p>}
    </div>}
    {handoffChecklist}
    {effectiveRole && <fieldset>
      <legend>This thread is</legend>
      <label className="choice" data-checked={effectiveRole === "coordinator"} data-disabled={busy}><input type="radio" name="setup-role" aria-label="A coordinator" checked={effectiveRole === "coordinator"} disabled={busy} onChange={() => { setRole("coordinator"); setNameEdited(false); setKeepMine(false); edit(); }} />
        <span className="t">A coordinator</span>
        <span className="help">Named Project · Coordinator (Provider); the thread's title can follow.</span></label>
      <label className="choice" data-checked={effectiveRole === "task"} data-disabled={busy}><input type="radio" name="setup-role" aria-label="One task" checked={effectiveRole === "task"} disabled={busy} onChange={() => { setRole("task"); setNameEdited(false); setKeepMine(false); edit(); }} />
        <span className="t">One task</span>
        <span className="help">Named Project · its title; the thread's title is left alone.</span></label>
    </fieldset>}
    <div className="field">
      <label htmlFor={`kgs-name-${threadId}`}>Loop name</label>
      <input id={`kgs-name-${threadId}`} type="text" aria-label="Loop name" aria-invalid={!!nameProblem} aria-describedby={`kgs-name-help-${threadId}`} value={name} disabled={busy} maxLength={240} onChange={e => { setNameState({ value: e.target.value.replace(/[\r\n]/g, " "), fromPredecessor: false }); setNameEdited(true); edit(); }} />
      {issues.length > 0 && coordinator && <div className="warn" role="alert" aria-label="Name check">
        <strong>This name does not follow the convention.</strong>
        {issues.map((i, n) => <span key={n}>{issueText(i)}</span>)}
        <div className="row">
          <button type="button" className="btn primary" disabled={busy} onClick={() => { setNameEdited(false); setKeepMine(false); edit(); }}>Use {coordinator.name}</button>
          <button type="button" className="btn" disabled={busy} onClick={() => { setKeepMine(true); edit(); }}>Keep my name</button>
          {issues.some(i => i.kind === "project") && typedProject && <button type="button" className="btn" disabled={busy} onClick={() => { setProjectChoice(typedProject); edit(); }}>Use “{typedProject}” for this project</button>}
        </div>
      </div>}
      {coordinator && !nameEdited && !nameProblem && <span className="help">{coordinator.project.source === "remembered" ? "From the name you confirmed for this project" : coordinator.project.source === "bb" ? `From BB's project “${coordinator.project.bbProject ?? coordinator.project.project}”` : "From the project folder"}, the role and this thread's provider.</span>}
      {coordinator && keepMine && <span className="help">Your name is kept. The loop ID still follows the rule.</span>}
      {nameProblem
        ? <span id={`kgs-name-help-${threadId}`} className="err">{nameProblem}</span>
        : customSlugInvalid
          ? <span id={`kgs-name-help-${threadId}`} className="err">The custom Loop ID (slug) in Options must use lowercase letters, digits and hyphens, starting with a letter or digit, up to 64 characters.</span>
          : cleanedName && cleanedName !== slug && slugOk
            ? <span id={`kgs-name-help-${threadId}`} className="help">Loop ID (slug): <code>{slug}</code></span>
            : null}
    </div>
    {coordinator && <label className="choice" data-checked={titleTicked} data-disabled={busy}><input type="checkbox" aria-label="Set the thread's title to match" checked={titleTicked} disabled={busy} onChange={e => { setTitleTicked(e.target.checked); edit(); }} />
      <span className="t">Set the thread&apos;s title to match</span>
      <span className="help">{cleanedName === (threadTitle ?? "") ? "The title already matches." : <>{threadTitle ? <><s>{threadTitle}</s> → </> : "No title yet → "}{cleanedName}</>}</span></label>}
    <fieldset>
      <legend>What should the loop keep going?</legend>
      <label className="choice" data-checked={mode === "conversation"} data-disabled={busy}><input type="radio" name="setup-mode" aria-label="Keep this conversation going" aria-describedby={`kgs-h-conv-${threadId}`} checked={mode === "conversation"} disabled={busy} onChange={() => { setChosen("conversation"); edit(); }} />
        <span className="t">Keep this conversation going</span>
        <span className="help" id={`kgs-h-conv-${threadId}`}>Continues this thread; never reads conversation text.</span></label>
      <label className="choice" data-checked={mode === "own"} data-disabled={busy}><input type="radio" name="setup-mode" aria-label="Write my own task" aria-describedby={`kgs-h-own-${threadId}`} checked={mode === "own"} disabled={busy} onChange={() => { setChosen("own"); edit(); }} />
        <span className="t">Write my own task</span>
        <span className="help" id={`kgs-h-own-${threadId}`}>Custom task and completion criteria.</span></label>
      {empty && chosen === undefined && <p className="help">This thread may not have started yet, so there may be nothing to continue. Write a task.</p>}
      {mode === "conversation"
        ? <div className="field"><label htmlFor={`kgs-note-${threadId}`}>Anything to add? <span className="help">(optional, one line)</span></label>
          <input id={`kgs-note-${threadId}`} type="text" aria-label="Anything to add?" value={note} disabled={busy} maxLength={300} onChange={e => { setNote(e.target.value.replace(/[\r\n]/g, " ")); edit(); }} /></div>
        : <div className="field"><label htmlFor={`kgs-task-${threadId}`}>Task and completion criteria</label>
          <textarea id={`kgs-task-${threadId}`} aria-label="Task and completion criteria" aria-invalid={!!taskProblem && task.length > 0} aria-describedby={`kgs-task-size-${threadId}${taskProblem && task.length > 0 ? ` kgs-task-error-${threadId}` : ""}`} value={task} disabled={busy} rows={3} onChange={e => { setTask(e.target.value); edit(); }} />
          <span id={`kgs-task-size-${threadId}`} className="help">{taskByteCount} / {TASK_MAX_BYTES} UTF-8 bytes (1 MiB maximum). Text is never cut to fit.</span>
          {taskProblem && task.length > 0 && <span id={`kgs-task-error-${threadId}`} className="err" role="alert">{taskProblem} Your text remains in this field.</span>}</div>}
    </fieldset>
    <details>
      <summary>Options ({optionSummary})</summary>
      <fieldset>
        <legend>Options</legend>
        <div className="field">
          <label htmlFor={`kgs-slug-${threadId}`}>Loop ID (slug) <span className="help">(optional; derived automatically from Loop name)</span></label>
          <input id={`kgs-slug-${threadId}`} type="text" aria-label="Loop ID (slug)" aria-invalid={customSlugInvalid} aria-describedby={`kgs-slug-help-${threadId}`} placeholder={autoSlug || fallbackSlug(threadId)} value={customSlug} disabled={busy} maxLength={64} onChange={e => { setCustomSlug(e.target.value); edit(); }} />
          {customSlugInvalid
            ? <span id={`kgs-slug-help-${threadId}`} className="err">Use lowercase letters, digits and hyphens, starting with a letter or digit, up to 64 characters.</span>
            : <span id={`kgs-slug-help-${threadId}`} className="help">Leave blank to use <code>{autoSlug || fallbackSlug(threadId)}</code>.</span>}
        </div>
        <label className="choice" data-checked={withGoal} data-disabled={busy}><input type="checkbox" aria-label="Record a goal for this task" aria-describedby={`kgs-h-goal-${threadId}`} checked={withGoal} disabled={busy} onChange={e => { setWithGoal(e.target.checked); edit(); }} />
          <span className="t">Record a goal for this task</span>
          <span className="help" id={`kgs-h-goal-${threadId}`}>{withGoal ? "Saves task privately and shares goal revisions." : "Copies task into wake instructions without a goal."}</span></label>
        <label className="choice" data-checked={spaceIdle} data-disabled={busy}><input type="checkbox" aria-label="Space idle wakes when no change is seen" aria-describedby={`kgs-h-idle-${threadId}`} checked={spaceIdle} disabled={busy} onChange={e => { setSpaceIdle(e.target.checked); edit(); }} />
          <span className="t">Space idle wakes when no change is seen</span>
          <span className="help" id={`kgs-h-idle-${threadId}`}>{spaceIdle ? IDLE_SPACING_HELP_ON : IDLE_SPACING_HELP_OFF}</span></label>
        {continuing && <label className="choice" data-checked={carryOver && !decisionsOn} data-disabled={busy || decisionsOn}><input type="checkbox" aria-label="Carry over the decisions record" aria-describedby={`kgs-h-carry-${threadId}`} checked={carryOver && !decisionsOn} disabled={busy || decisionsOn} onChange={e => { setCarryOver(e.target.checked); edit(); }} />
          <span className="t">Carry over the decisions record</span>
          <span className="help" id={`kgs-h-carry-${threadId}`}>{decisionsOn ? "Replaced by the file below." : carryOver ? "The loop this continues keeps naming the same record, if it has one." : "This loop will name no decisions record."}</span></label>}
        <label className="choice" data-checked={decisionsOn} data-disabled={busy}><input type="checkbox" aria-label="Use a decisions record file" aria-describedby={`kgs-h-dec-${threadId}`} checked={decisionsOn} disabled={busy} onChange={e => { setDecisionsOn(e.target.checked); edit(); }} />
          <span className="t">{continuing ? "Use another decisions record file" : "Use a decisions record file"}</span>
          <span className="help" id={`kgs-h-dec-${threadId}`}>A private file where the agent keeps your standing decisions. looptender never opens it.</span></label>
        {decisionsOn && <div className="field"><label htmlFor={`kgs-dec-${threadId}`}>Decisions record file <span className="help">(absolute path, in a private folder outside any repository)</span></label>
          <input id={`kgs-dec-${threadId}`} type="text" aria-label="Decisions record file" aria-invalid={!decisionsOk && decisionsPath.length > 0} value={decisionsPath} disabled={busy} maxLength={1024} onChange={e => { setDecisionsPath(e.target.value.replace(/[\r\n]/g, "")); edit(); }} />
          {!decisionsOk && <span className="err" role="alert">Enter an absolute path.</span>}
          <label className="choice" data-checked={decisionsCreate} data-disabled={busy}><input type="checkbox" aria-label="Create it as a new empty file" checked={decisionsCreate} disabled={busy} onChange={e => { setDecisionsCreate(e.target.checked); edit(); }} />
            <span className="t">Create it as a new empty file</span></label></div>}
        {standardRoutes && <label className="choice" data-checked={followStandard} data-disabled={busy}><input type="checkbox" aria-label="Follow my standard route list for handoffs" aria-describedby={`kgs-h-std-${threadId}`} checked={followStandard} disabled={busy} onChange={e => { setFollowStandard(e.target.checked); edit(); }} />
          <span className="t">Follow my standard route list for handoffs</span>
          <span className="help" id={`kgs-h-std-${threadId}`}>Hands off on a rate limit to matching standard routes.</span></label>}
        {offer && !following && <label className="choice" data-checked={takeover === "on"} data-disabled={busy}><input type="checkbox" aria-label="Take over on a usage limit" aria-describedby={`kgs-h-take-${threadId}`} checked={takeover === "on"} disabled={busy} onChange={e => { setTakeover(e.target.checked ? "on" : "off"); edit(); }} />
          <span className="t">On a usage limit, start a new conversation on {offer.provider} ({offer.model}) that takes over</span>
          <span className="help" id={`kgs-h-take-${threadId}`}>Optional cross-provider takeover when this provider hits a limit.</span></label>}
        {!offer && !following && <div className="actions">
          <div className="row"><button type="button" className="btn" disabled={busy || !!taskProblem || taskNeeded || !nameOk || continueMissing} aria-describedby={`kgs-h-take-check-${threadId}`} onClick={() => void act("preview", "on")}>Check cross-provider takeover</button></div>
          <span id={`kgs-h-take-check-${threadId}`} className="help">{takeoverNone ? "No other usable takeover provider was found on this host." : (taskNeeded || !!taskProblem || continueMissing) ? "Enter a loop name and task or predecessor first to check cross-provider takeover." : "Optional: checks whether another provider can take over on a usage limit."}</span>
        </div>}
      </fieldset>
    </details>
    {!result?.plan && <div className="actions">
      <div className="row"><button type="button" className="btn primary" disabled={busy || !!taskProblem || !nameOk || continueMissing || !decisionsOk} aria-describedby={taskNeeded ? `kgs-why-${threadId}` : continueMissing ? `kgs-why-cont-${threadId}` : undefined} onClick={() => void act("preview")}>Preview setup</button></div>
      {continueMissing && <span id={`kgs-why-cont-${threadId}`} className="help">Choose a loop to continue.</span>}
      {!continueMissing && taskNeeded && <span id={`kgs-why-${threadId}`} className="help">Write the task to preview the setup.</span>}
    </div>}
    {result?.plan && <div ref={previewRef} tabIndex={-1} className="card" role="group" aria-label="Setup preview">
      <h4>Preview: nothing created yet</h4>
      <dl>
        {result.plan.succeeds && <><dt>Continues</dt><dd>{labelOf(result.plan.succeeds, [...candidates, result.plan])} — archived automatically after first completed check</dd><dt>Not carried over</dt><dd>{successionFreshLine}</dd></>}
        <dt>Setup</dt><dd>{previewSetupLabel}</dd>
        <dt>Loop</dt><dd>{labelOf(result.plan, candidates)}</dd>
        {titleChange && <><dt>Thread title</dt><dd>{titleChange.from ? `${titleChange.from} → ` : ""}{titleChange.to}, if it is still “{titleChange.from || "untitled"}” when you create</dd></>}
        <dt>Handoff</dt><dd>{handoffSummary}</dd>
      </dl>
      {result.plan.succeeds && result.plan.repositories && <div className="field" aria-label="Repositories to track">
        <label htmlFor={`kgs-repos-${threadId}`}>Repositories this loop tracks for progress (one per line)</label>
        <textarea id={`kgs-repos-${threadId}`} aria-label="Repositories this loop tracks" rows={Math.min(6, Math.max(2, result.plan.repositories.length + 1))} value={repoText ?? ""} disabled={busy} onChange={e => setRepoText(e.target.value)} />
        <ul className="help" aria-label="Repository notes">{result.plan.repositories.map(r => <li key={r.path}>{r.path}: {r.from === "predecessor" ? "tracked by the loop you continue" : r.from === "flag" ? "as you chose" : "this thread's checkout"}{r.inProject ? "" : ". Not inside this thread's checkout: it is still tracked; remove it here if the work no longer happens there"}.</li>)}</ul>
      </div>}
      {result.ticket && <div className="actions">
        <div className="row"><button type="button" className="btn primary" disabled={busy || reposChanged} aria-describedby={reposChanged ? `kgs-why-repos-${threadId}` : undefined} onClick={() => void act("create")}>Create setup</button>
          {reposChanged && <button type="button" className="btn" disabled={busy} onClick={() => void act("preview")}>Preview again</button>}</div>
        {reposChanged && <span id={`kgs-why-repos-${threadId}`} className="help">You changed the repositories: preview again to use them.</span>}
        <span className="help">{result.plan.succeeds
          ? continueLine(result.plan.succeeds)
          : "Create setup saves the configuration and leaves supervision switched off."}</span>
      </div>}
      <details>
        <summary>Details: paths, task &amp; limits</summary>
        {result.task !== undefined && <div aria-label="Task to send"><span className="label">Task that will be sent</span><pre>{result.task}</pre></div>}
        <dl>
          <dt>Provider</dt><dd>{result.plan.provider}</dd>
          {(result.threadMeta ?? threadMeta)?.model && <><dt>Model</dt><dd>{(result.threadMeta ?? threadMeta)?.modelLabel ? `${(result.threadMeta ?? threadMeta)?.modelLabel} (${(result.threadMeta ?? threadMeta)?.model})` : (result.threadMeta ?? threadMeta)?.model}</dd></>}
          <dt>Project</dt><dd>{result.plan.project}</dd>
          <dt>Loop ID</dt><dd>{result.plan.loop}</dd>
          <dt>Configuration</dt><dd>{result.plan.configPath}</dd>
          {result.plan.decisionsRecord && <><dt>Decisions record</dt><dd>{result.plan.decisionsRecord.path} — {result.plan.decisionsRecord.source === "created" ? "created empty when the setup is created" : result.plan.decisionsRecord.source === "inherited" ? `carried over from ${result.plan.decisionsRecord.from ?? "the loop this continues"}` : "named"}; looptender never opens it</dd></>}
          <dt>Task</dt><dd>{result.plan.withGoal ? "Recorded as goal revision 1 referencing a private task snapshot." : "Copied into the wake instructions; no goal record."}</dd>
          <dt>Checks</dt><dd>Every {result.plan.limits.interval}. Idle threads can wake on a check; stall nudges are spaced at least {result.plan.limits.wakeEvery} apart.</dd>
          <dt>Idle wakes</dt><dd aria-label="Idle wakes">{idleSpacingReview(result.plan.idleSpacing)}</dd>
          <dt>Limits</dt><dd>Stall after {result.plan.limits.stallAfter}; {result.plan.limits.maxNudges} nudges; {result.plan.limits.maxReprompts} error re-prompts with {result.plan.limits.backoff} backoff.</dd>
          {result.plan.routes && <><dt>Routes</dt><dd><div aria-label="Routes">
            <span>Follows your standard route list. Handoff on a rate limit is turned on. On a rate limit the loop hands off to, in order:</span>
            <ul>{result.plan.routes.apply.map(r => <li key={r.id}>{r.id}: {r.model || "model unchanged"}, usage limit {r.group}</li>)}</ul>
          </div></dd></>}
          {result.plan.takeover && <><dt>Takeover</dt><dd><div aria-label="Takeover">
            <span>Takeover: on (uncheck it in Options and preview again to turn it off).</span> <span>{result.plan.takeover.text}</span>
          </div></dd></>}
        </dl>
      </details>
    </div>}
    {busy && <p role="status" className="help">{busyText}</p>}
    {message}
    {result?.refused?.code === "predecessor_held" && result.canRequestPanelApproval && !!succeedsPath && !result.approvalRequest && <div className="card" role="region" aria-label="Panel handoff approval">
      <p className="help">You can request approval in Looptender&apos;s panel (started outside BB) instead of running a terminal command. Filing a request changes nothing until you review and approve it there.</p>
      <div className="actions"><div className="row">
        <button type="button" className="btn primary" disabled={busy || !!taskProblem || !nameOk || !decisionsOk} onClick={() => void act("requestApproval")}>Request approval in Looptender panel</button>
      </div></div>
    </div>}
    {result?.approvalRequest && <div className="card" role="region" aria-label="Handoff approval status">
      <h4>{result.approvalRequest.status === "pending" ? "Waiting for your approval in Looptender's panel" : result.approvalRequest.status === "approved" ? "Approved in Looptender's panel" : "Handoff approval closed"}</h4>
      <dl>
        {result.approvalRequest.predecessorLoop && <><dt>Earlier loop</dt><dd>{shownName(result.approvalRequest.predecessorLoop)}</dd></>}
        {(result.approvalRequest.createdLoop || result.approvalRequest.targetLoop) && <><dt>New loop</dt><dd>{shownName(result.approvalRequest.createdLoop ?? result.approvalRequest.targetLoop!)}</dd></>}
        <dt>Status</dt><dd>{result.approvalRequest.status}</dd>
      </dl>
      {result.approvalRequest.status === "pending" && <p className="help">Run <code>looptender panel</code> from an ordinary terminal outside BB, then review and approve or reject this handoff in Decisions &amp; bounds.</p>}
      <div className="actions"><div className="row">
        {result.approvalRequest.status === "pending" && <button type="button" className="btn primary" disabled={anyBusy} onClick={() => void act("approvalStatus", undefined, result.approvalRequest!.id)}>Check approval status</button>}
        {result.approvalRequest.status === "approved" && onClose && <button type="button" className="btn primary" disabled={workflowBusy} onClick={handleClose}>Done</button>}
        <button type="button" className="btn" disabled={anyBusy} onClick={edit}>Back to setup</button>
      </div></div>
    </div>}
    </div>
  </section>;
}
