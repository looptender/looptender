import {test, mock} from 'node:test';
import assert from 'node:assert/strict';
import {JSDOM} from 'jsdom';
const dom=new JSDOM('<html><body></body></html>',{url:'https://example.com',pretendToBeVisual:true});
Object.assign(globalThis,{window:dom.window,document:dom.window.document,HTMLElement:dom.window.HTMLElement,IS_REACT_ACT_ENVIRONMENT:true});Object.defineProperty(globalThis,'navigator',{value:dom.window.navigator,configurable:true});
const {cleanup,waitFor,act,within}=await import('@testing-library/react');
const {loadPluginApp,renderSlot}=await import('@get-bb/plugin-sdk/testing/app');
const {outOfDateNote}=await import('./status-cache.ts');
const app=await loadPluginApp(()=>import('./app.tsx'));
const row=(loop='example',host='host_a')=>({loop,configPath:'/private/example/looptender.yaml',managedId:'setup_example',managedHostId:host,managedThreadId:'thr_freshness',controlState:'enabled',note:null,target:'primary',supervising:true,lastState:null,lastSendAttemptAt:null,checkedAt:null,handoffs:0,fallbacks:null,details:{readAt:'2026-01-01T00:00:00Z',completed:false,targetThread:'thr_freshness',targetAdapter:'bb',targetConfigured:true,runtime:null,daemon:null,lastCheck:null,disk:{level:'low',message:'Earlier low report'}}});
test('actual card refreshes on return bursts and changed events, retains exact remote rows on partial failure with controls refused',async()=>{
 let phase=0,calls=0;const ui=renderSlot(app.threadContextCardRows[0]!,{threadId:'thr_freshness',projectId:'proj_example',environment:null},{rpc:{forThread:()=>{calls++;return phase===0?{loops:[row()],errors:[]}:{loops:[row('replacement','host_b')],errors:['PRIVATE MISSING']};}}});
 try{
 await ui.findByText('looptender: enabled');assert.ok(ui.getByText(/last complete read/).closest('details'));assert.ok(ui.getByText(/State-volume disk: unverified; previously reported low/));
 phase=1;await act(async()=>{for(let i=0;i<10;i++){window.dispatchEvent(new dom.window.Event('focus'));window.dispatchEvent(new dom.window.Event('pageshow'));}});
 await ui.findByRole('alert');assert.equal(calls,2);assert.equal(ui.getAllByText(/previous snapshot/).length,2);assert.equal(ui.queryByRole('button',{name:/Pause/}),null);assert.ok(!ui.container.textContent!.includes('PRIVATE'));assert.equal(ui.getAllByText(/Loop snapshot read:/).length,2);
 await ui.behavior.emitRealtime('changed',{});await waitFor(()=>assert.equal(calls,3));
 }finally{ui.lifecycle.unmount();cleanup();}
 const before=calls;await act(async()=>{window.dispatchEvent(new dom.window.Event('focus'));await new Promise(r=>setTimeout(r,300));});assert.equal(calls,before);
});
test('actual cache shares card and banner fetch and disposes/remounts without a stale write',async()=>{
 let release!:(v:unknown)=>void,calls=0;
 const rpc={forThread:()=>{calls++;return calls===1?new Promise(resolve=>release=resolve):{loops:[row('fresh')],errors:[]};}};
 const props={threadId:'thr_dispose_freshness',projectId:'proj_example',environment:null};let ui=renderSlot(app.threadContextCardRows[0]!,props,{rpc});
 const banner=renderSlot({component:app.threadContextSegments[0]!.summary},{...props,segments:[],isExpanded:false,onToggle(){}},{rpc});
 await waitFor(()=>assert.equal(calls,1));await act(async()=>{await Promise.resolve();});assert.equal(calls,1);banner.lifecycle.unmount();ui.lifecycle.unmount();cleanup();ui=renderSlot(app.threadContextCardRows[0]!,props,{rpc});
 try{await act(async()=>{release({loops:[row('old')],errors:[]});});await ui.findByText('looptender: enabled');assert.equal(calls,2);assert.ok(!ui.container.textContent?.includes('Loop old'));}finally{ui.lifecycle.unmount();cleanup();}
});

test('actual focus return requests status again without waiting for polling',async()=>{
 let calls=0;const ui=renderSlot(app.threadContextCardRows[0]!,{threadId:'thr_example_focus',projectId:'proj_example',environment:null},{rpc:{forThread:()=>{calls++;return {loops:[row()],errors:[]};}}});
 try{await ui.findByText('looptender: enabled');assert.equal(calls,1);await act(async()=>{window.dispatchEvent(new dom.window.Event('focus'));});await waitFor(()=>assert.equal(calls,2));}finally{ui.lifecycle.unmount();cleanup();}
});
test('actual card unmount before queued read cannot begin RPC',async()=>{
 let calls=0;const ui=renderSlot(app.threadContextCardRows[0]!,{threadId:'thr_unmount_before_read',projectId:'proj_example',environment:null},{rpc:{forThread:()=>{calls++;return {loops:[],errors:[]};}}});
 ui.lifecycle.unmount();cleanup();await act(async()=>{for(let n=0;n<40;n++)await Promise.resolve();});assert.equal(calls,0);
});

test('composer bar hides inline freshness when fresh, separates disk chip cleanly, and preserves full tooltips and stale/failed indicators', async () => {
 let now = Date.parse('2026-01-02T00:00:00Z');
 const clock = mock.method(Date, 'now', () => now);
 let fail = false;
 const measured = { ...row(), details: { ...row().details, disk: { level: 'low', message: 'Volume filling', source: 'filesystem', measuredAt: '2026-01-01T23:59:55Z' } } };
 const props = { threadId: 'thr_composer_streamline', projectId: 'proj_example', environment: null, segments: [], isExpanded: false, onToggle() {} };
 const rpc = { forThread: () => { if (fail) throw new Error('offline'); return { loops: [measured], errors: [] }; } };
 const summary = renderSlot({ component: app.threadContextSegments[0]!.summary }, props, { rpc });
 const details = renderSlot({ component: app.threadContextSegments[0]!.details! }, { ...props, isExpanded: true }, { rpc });
 try {
  const chip = await summary.findByRole('button', { name: 'looptender: enabled' });
  const disk = summary.getByRole('status', { name: 'State-volume disk: low (recent)' });
  assert.equal(disk.textContent, 'Disk low');
  assert.equal((disk as HTMLElement).style.marginLeft, '8px');
  assert.equal((disk as HTMLElement).style.display, 'inline-flex');
  assert.equal((disk as HTMLElement).style.alignItems, 'center');
  assert.equal(summary.container.textContent?.includes('Status: cached snapshot'), false, 'fresh snapshot hides inline freshness text');
  assert.match(chip.getAttribute('title') ?? '', /Status: cached snapshot · last complete read/);
  assert.match(disk.getAttribute('title') ?? '', /Volume filling/);
  assert.ok(details.getByText(/Status: cached snapshot · last complete read/).closest('details'));

  now += 30_000;
  await act(async () => { await new Promise(r => setTimeout(r, 1_100)); });
  const staleFreshness = summary.getByRole('status', { name: /^Status freshness: Status: stale snapshot/ });
  assert.match(staleFreshness.textContent ?? '', /^Stale \(\d+s\)$/);

  fail = true;
  await summary.behavior.emitRealtime('changed', {});
  await summary.findByRole('button', { name: 'looptender: status unavailable' });
  const failedFreshness = summary.getByRole('status', { name: /^Status freshness: Status: refresh failed or incomplete/ });
  assert.match(failedFreshness.textContent ?? '', /^Refresh failed/);
 } finally { summary.lifecycle.unmount(); details.lifecycle.unmount(); cleanup(); clock.mock.restore(); }
});

test('composer bar retains full freshness in chip title even when multi-reason summaryTitle exceeds 500 chars', async () => {
 const base = row();
 const longReasons = {
  ...base,
  details: {
   ...base.details,
   deadline: { at: '2026-01-01T00:00:00Z', reached: true },
   sends: { max: 40, used: 40, remaining: 0, reached: true },
   noProgress: { text: 'No Git progress across the last three checks '.repeat(6) },
   disk: { level: 'low', message: 'Volume filling rapidly across state storage '.repeat(8), source: 'filesystem', measuredAt: '2026-01-01T23:59:55Z' },
  },
 };
 const ui = renderSlot({ component: app.threadContextSegments[0]!.summary }, { threadId: 'thr_long_title', projectId: 'proj_example', environment: null, segments: [], isExpanded: false, onToggle() {} }, { rpc: { forThread: () => ({ loops: [longReasons], errors: [] }) } });
 try {
  const chip = await ui.findByRole('button', { name: 'looptender: enabled · send limit reached' });
  assert.match(chip.getAttribute('title') ?? '', /Status: cached snapshot · last complete read/);
 } finally { ui.lifecycle.unmount(); cleanup(); }
});

test('composer bar surfaces warning pill for check_failed/failedChecks on enabled loops with reason in tooltip and expanded details', async () => {
 let fail = false;
 const warnings = ['1 path in the Loop configs setting no longer exists on disk and was skipped. Remove stale entries with: bb plugin config keepgoing get configs'];
 const failing = {
  ...row(),
  details: {
   ...row().details,
   failedChecks: 22,
   failedSince: '2026-01-01T00:04:00Z',
   runtime: { state: 'check_failed', source: 'last_check', freshness: 'recent' },
   lastCheck: { at: '2026-01-01T01:00:00Z', target: 'primary', action: 'none', outcome: 'failed' },
   gitProgress: {
    code: 'worktree_prunable_but_present',
    text: 'worktree 2 of `git worktree list` in the repository is marked prunable by Git but its directory still exists',
    fix: 'Run `git worktree prune` in the repository.',
   },
  },
 };
 const props = { threadId: 'thr_check_failed_pill', projectId: 'proj_example', environment: null, segments: [], isExpanded: false, onToggle() {} };
 const rpc = { forThread: () => { if (fail) throw new Error('offline'); return { loops: [failing], errors: [], warnings }; } };
 const summary = renderSlot({ component: app.threadContextSegments[0]!.summary }, props, { rpc });
 const details = renderSlot({ component: app.threadContextSegments[0]!.details! }, { ...props, isExpanded: true }, { rpc });
 const card = renderSlot(app.threadContextCardRows[0]!, props, { rpc });
 const summaryView = within(summary.container), detailsView = within(details.container), cardView = within(card.container);
 try {
  const chip = await summaryView.findByRole('button', { name: 'looptender: enabled' });
  const pill = summaryView.getByRole('status', { name: 'Checks failing: 22 in a row' });
  assert.equal(pill.textContent, 'Checks failing (22)');
  assert.equal(chip.contains(pill), false);
  assert.equal((pill as HTMLElement).style.display, 'inline-flex');
  assert.equal((pill as HTMLElement).style.alignItems, 'center');
  assert.match(pill.getAttribute('title') ?? '', /Checks failing \(22 in a row.*worktree 2 of `git worktree list`.*git worktree prune/);
  assert.match(chip.getAttribute('title') ?? '', /Checks failing \(22 in a row/);
  assert.match(chip.getAttribute('title') ?? '', /Status: cached snapshot/);

  await detailsView.findByText(/1 path in the Loop configs setting no longer exists on disk/);
  assert.ok(detailsView.getByText(/Checks failing \(22 in a row.*worktree 2 of `git worktree list`/));

  await cardView.findByText(/Checks failing \(22 in a row.*worktree 2 of `git worktree list`/);
  assert.equal(cardView.queryByText(/^Git progress:/), null, 'Git progress is shown in Reasons without duplicating in Details');

  fail = true;
  await summary.behavior.emitRealtime('changed', {});
  await summaryView.findByRole('button', { name: 'looptender: status unavailable' });
  const stalePill = summaryView.getByRole('status', { name: 'Checks failing: 22 in a row (stale; refresh failed)' });
  assert.equal(stalePill.textContent, 'Checks failing (22) (stale; refresh failed)');
  await cardView.findByText(/Checks failing \(22 in a row.*worktree 2 of `git worktree list`.*snapshot may be stale; refresh failed/);
  assert.equal(cardView.queryByText(/^Git progress:/), null, 'Git progress stays deduplicated after refresh failure');
 } finally { summary.lifecycle.unmount(); details.lifecycle.unmount(); card.lifecycle.unmount(); cleanup(); }

 const { disk: _d1, ...baseSingle } = row('single').details;
 const { disk: _d2, ...baseHeld } = row('paused-loop').details;
 void _d1; void _d2;
 const singleFail = { ...row('single'), configPath: '/private/single/looptender.yaml', managedId: 'setup_single', details: { ...baseSingle, failedChecks: 0, runtime: { state: 'check_failed', source: 'last_check', freshness: 'recent' } } };
 const held = { ...row('paused-loop'), configPath: '/private/paused/looptender.yaml', managedId: 'setup_paused', controlState: 'paused', supervising: false, details: { ...baseHeld, failedChecks: 22, runtime: { state: 'paused', source: 'control', freshness: 'recent' } } };
 const uiSingle = renderSlot({ component: app.threadContextSegments[0]!.summary }, { threadId: 'thr_check_failed_single', projectId: 'proj_example', environment: null, segments: [], isExpanded: false, onToggle() {} }, { rpc: { forThread: () => ({ loops: [singleFail, held], errors: [] }) } });
 try {
  await uiSingle.findByRole('button', { name: 'looptender: 2 matching loops' });
  const singlePill = uiSingle.getByRole('status', { name: 'single · Check failed' });
  assert.equal(singlePill.textContent, 'single · Check failed');
  assert.match(singlePill.getAttribute('title') ?? '', /single · Check failed:.*looptender status/);
  assert.equal(uiSingle.queryByText(/paused-loop/), null);
 } finally { uiSingle.lifecycle.unmount(); cleanup(); }
});

for (const surface of ['card', 'banner'] as const) test(`${surface}: Details start closed, keep a person's choice through a refresh and a remount, and hold the read times`, async () => {
 let state = 'enabled';
 const view = () => renderSlot((surface === 'card' ? app.threadContextCardRows[0]! : { component: app.threadContextSegments[0]!.details! }) as (typeof app.threadContextCardRows)[0], { threadId: `thr_details_${surface}`, projectId: 'proj_example', environment: null, segments: [], isExpanded: true, onToggle() {} } as never, { rpc: { forThread: () => ({ loops: [{ ...row(), controlState: state, details: { ...row().details, readAt: new Date().toISOString() } }], errors: [] }) } });
 const details = (ui: ReturnType<typeof view>) => ui.getByText('Details').closest('details')!;
 let ui = view();
 try {
  await ui.findByText('Details');
  assert.equal(details(ui).open, false);
  assert.equal(ui.getByText(/^Status: cached snapshot/).closest('details')!.parentElement, details(ui));
  assert.equal(ui.getByText(/^Loop snapshot read: \d+s ago/).closest('details')!.parentElement, details(ui));
  assert.equal(ui.queryByRole('status', { name: 'Status freshness' }), null);
  const set = async (open: boolean) => act(async () => { details(ui).open = open; await new Promise(r => setTimeout(r, 20)); });
  await set(true);
  state = 'paused';
  await ui.behavior.emitRealtime('changed', {});
  await ui.findByText(/^looptender resume -c/);
  assert.equal(details(ui).open, true, 'open through a refresh');
  ui.lifecycle.unmount(); cleanup(); ui = view();
  await ui.findByText('Details');
  assert.equal(details(ui).open, true, 'open after a remount');
  await set(false);
  ui.lifecycle.unmount(); cleanup(); ui = view();
  await ui.findByText('Details');
  assert.equal(details(ui).open, false, 'closed after a remount');
 } finally { ui.lifecycle.unmount(); cleanup(); }
});

test('what needs a person stays outside the closed Details on the card and the banner', async () => {
 const cases: [object, object, RegExp][] = [
  [{ controlState: 'paused' }, {}, /^To resume: .*looptender resume -c/],
  [{}, { failedChecks: 3 }, /^Checks failing/],
  [{}, { schedule: { overdue: true, message: 'no check for 3 h' } }, /^Needs you: no check for 3 h/],
  [{}, { daemon: { state: 'unavailable' } }, /^Daemon: unavailable; running supervisor not confirmed/],
  [{}, { targetConfigured: false }, /^Current target: .*missing or disabled in config/],
  [{}, { unreadable: [{ file: 'state.json', problem: 'not_json', remedy: 'Restore it.' }] }, /^state\.json could not be read/],
  [{ controlState: 'paused' }, { archived: { unreadable: true } }, /^The archive record could not be read/],
 ];
 let n = 0;
 for (const [over, detail, text] of cases) for (const slot of [app.threadContextCardRows[0]!, { component: app.threadContextSegments[0]!.details! }]) {
  const ui = renderSlot(slot as (typeof app.threadContextCardRows)[0], { threadId: `thr_needs_${++n}`, projectId: 'proj_example', environment: null, segments: [], isExpanded: true, onToggle() {} } as never, { rpc: { forThread: () => ({ loops: [{ ...row(), ...over, details: { ...row().details, ...detail } }], errors: [] }) } });
  try {
   await ui.findByText('Details');
   const found = ui.getAllByText((_, el) => el?.tagName === 'LI' && text.test(el.textContent ?? ''));
   assert.ok(found.some(el => !el.closest('details')), String(text));
  } finally { ui.lifecycle.unmount(); cleanup(); }
 }
});

test('the out-of-date note is absent through ordinary refreshes and plain once a reading is really old, failed or undated', () => {
 const now = Date.parse('2026-01-02T00:00:00Z');
 for (const age of [0, 26_000, 60_000, 90_000]) assert.equal(outOfDateNote(now - age, false, now), '');
 assert.equal(outOfDateNote(now - 91_000, false, now), 'This may be out of date: last updated 1 min ago.');
 assert.equal(outOfDateNote(now - 3 * 3_600_000, false, now), 'This may be out of date: last updated 3 h ago.');
 assert.equal(outOfDateNote(now - 12_000, true, now), 'This may be out of date: last updated 12 s ago.');
 assert.equal(outOfDateNote(0, true, now), '', 'the refresh warning already says nothing was read');
 for (const at of [0, NaN, now + 5_000]) assert.match(outOfDateNote(at, false, now), /time of the last update is unknown/);
});

test('a loop reading that is old shows the note even when the status read is recent', async () => {
 const ui = renderSlot(app.threadContextCardRows[0]!, { threadId: 'thr_old_reading', projectId: 'proj_example', environment: null }, { rpc: { forThread: () => ({ loops: [{ ...row(), details: { ...row().details, readAt: new Date(Date.now() - 600_000).toISOString() } }], errors: [] }) } });
 try { assert.equal((await ui.findByRole('status', { name: 'Status freshness' })).textContent, 'This may be out of date: last updated 10 min ago.'); } finally { ui.lifecycle.unmount(); cleanup(); }
});
