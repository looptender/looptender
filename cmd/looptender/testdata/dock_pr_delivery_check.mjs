// Finite endpoint-schema and asynchronous privacy checks against actual dock.js.
// No production exports, network, real cache or hidden test-only UI path.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const { JSDOM } = require(process.env.DOCK_JSDOM_DIR);
const clone = x => JSON.parse(JSON.stringify(x));
const keyA = 'l000000000001', keyB = 'l000000000002';
const wait = () => new Promise(r => setTimeout(r, 20));
export function savedPRFixture(key = keyA) {
  const results = Object.fromEntries(['running','success','failure','cancelled','skipped','neutral','timed_out','action_required','stale','unknown'].map(k => [k,0]));
  const checks = {endpoint:'admitted',queriedCommit:'a'.repeat(40),completeness:'complete',summary:'none_observed',observedCount:0,results};
  const statuses = {endpoint:'admitted',queriedCommit:null,completeness:'complete',observedCount:0,result:'none_observed'};
  const capture = {
    finishedAt:'2030-01-01T12:00:00Z',freshnessAtRead:'fresh',attribution:'local_binding_matches_remote_uncompared',callerKind:'manual',consistency:'single_read',remoteRevision:'uncompared',testedTree:'not_collected',queueMembership:'not_collected',
    pr:{endpoint:'admitted',state:'OPEN',draft:false,head:'a'.repeat(40),base:'b'.repeat(40),baseTarget:'b'.repeat(40),potentialMerge:null,identity:'base_observed',mergeable:'UNKNOWN',mergeState:'UNKNOWN',mergePresence:'null',reviewDecision:'unknown',reviewDecisionPresence:'absent',generalComments:null,reviews:{completeness:'incomplete',observedCount:0,currentApprovals:0,staleApprovals:0,changesRequested:0,unstructured:0,unknown:0},threads:{completeness:'unknown',observedCount:0,unresolved:0}},
    headChecks:clone(checks),mergeChecks:clone(checks),headStatuses:clone(statuses),mergeStatuses:clone(statuses),policy:{endpoint:'admitted',completeness:'incomplete',queueRequirement:'unknown'}
  };
  return {schemaVersion:1,loopKey:key,readAt:'2030-01-01T12:05:00Z',view:{state:'cached',attribution:'local_binding_matches_remote_uncompared',binding:{repo:'example-org/example-app',pr:'9007199254740993',revision:'18446744073709551615',attempt:'9007199254740993'},latest:capture,historical:[]}};
}
export async function checkSavedPR({html, js, fixture}) {
  let assertions = 0;
  function ok(v, msg) { assertions++; assert.ok(v, msg); }
  const dom = new JSDOM(html, {url:'http://127.0.0.1/#/loop/'+keyA,runScripts:'outside-only',pretendToBeVisual:true});
  const w = dom.window;
  const readTimers = new Map();
  const nativeSetTimeout = w.setTimeout.bind(w), nativeClearTimeout = w.clearTimeout.bind(w);
  let nextReadTimer = -1;
  w.setTimeout = (fn, ms, ...args) => {
    if (String(fn).includes('prDelivery.message = "Saved PR observation read timed out.')) {
      ok(ms >= 4000 && ms <= 30000, 'saved read uses bounded incumbent deadline');
      const id = nextReadTimer--; readTimers.set(id, fn); return id;
    }
    return nativeSetTimeout(fn, ms, ...args);
  };
  w.clearTimeout = id => {readTimers.delete(id);nativeClearTimeout(id);};

  const dock = clone(fixture.dock);
  dock.loops = [clone(dock.loops[0]),clone(dock.loops[0])];
  dock.loops.forEach((l,i) => {l.key=i?keyB:keyA;l.evidence='available';l.name=i?'Example B':'Example A';});
  dock.needsYou=[];dock.complete=true;dock.identifiers=true;
  let reads=0, pending=[], response = savedPRFixture(), responseStatus=200, raw=null, aggregateFail=0;
  w.matchMedia=()=>({matches:false,addEventListener(){},removeEventListener(){}});
  w.TextEncoder=TextEncoder;
  w.scrollTo=()=>{};w.scrollBy=()=>{};w.Element.prototype.scrollIntoView=()=>{};
  w.fetch=async (url, options) => {
    const path=String(url).split('?')[0];
    if(path==='api/v1/pr-delivery') {
      reads++;
      ok(String(url).includes('identifiers=1'),'request explicitly requires identifiers');
      ok(options.credentials==='same-origin' && options.cache==='no-store','request transport constraints');
      if(response==='deferred') return new Promise(resolve=>pending.push({resolve,signal:options.signal}));
      return {ok:responseStatus===200,status:responseStatus,text:async()=>raw===null?JSON.stringify(response):raw};
    }
    if(path==='api/v1/dock' && aggregateFail) return {ok:false,status:aggregateFail,text:async()=>''};
    const value=path==='api/v1/dock'?dock:path==='api/v1/server'?fixture.server:path==='api/v1/usage'?fixture.usage:{};
    return {ok:true,status:200,text:async()=>JSON.stringify(value),json:async()=>clone(value)};
  };
  const settle=async()=>{await wait();await wait();};
  const section=()=>w.document.getElementById('saved-pr-observation');
  const text=()=>section()?.textContent||'';
  const button=()=>w.document.getElementById('read-saved-pr');
  const navigate=async key=>{w.location.hash=key?'#/loop/'+key:'#/';await settle();};
  const read=async()=>{ok(button()&&!button().disabled,'explicit read enabled');button().click();await settle();};
  const reset=()=>{response=savedPRFixture();responseStatus=200;raw=null;};
  try {
    w.eval(js);await settle();
    ok(reads===0 && text().includes('Show identifiers'),'hidden mode never fetches: '+String(w.__renderError && w.__renderError.stack));
    w.document.getElementById('identifiers').click();await settle();
    ok(reads===0,'enabling identifiers does not fetch');
    await read();
    ok(text().includes('9007199254740993')&&text().includes('18446744073709551615'),'exact identity strings render');
    ok(text().includes('Freshness when files were read')&&text().includes('2030-01-01T12:05:00Z'),'freshness belongs to source read');
    ok(!text().includes('PR #0'),'no zero identity');
    const first=reads;
    w.document.getElementById('refresh').click();await settle();
    w.document.dispatchEvent(new w.Event('visibilitychange'));await settle();
    ok(reads===first && text().includes('Read earlier; freshness shown at read'),'refresh/visibility never rereads');
    await navigate(keyB);await navigate(keyA);ok(reads===first&&!text().includes('example-org'),'navigation clears cached identity without fetch');

    for(const pr of ['1','42','99','999','9007199254740993','9223372036854775806','9223372036854775807']) {
      reset();response.view.binding.pr=pr;await read();ok(text().includes('example-org/example-app#'+pr),'canonical PR '+pr);
    }
    // Derived through CaptureObservation, owned-cache validation and the Go panel
    // endpoint at e1a0309e; one failed row plus a malformed sibling. Only the
    // fixture-generated registry key was normalized to this DOM fixture key.
    const retainedInvalid = JSON.parse(readFileSync(new URL('./dock_pr_delivery_retained_invalid.json', import.meta.url), 'utf8'));
    reset();response=clone(retainedInvalid);await read();
    ok(text().includes('invalid; unknown; observed') && text().includes('failure 1') && !text().includes('Nothing was adopted'),'projected invalid collection retains failure and independent qualifiers');
    ok(text().includes('example-org/example-app#42') && text().includes('present') && text().includes('uncompared'),'projected response retains independent identity/policy/revision');
    for(const [label,mutate] of [
      ['invalid complete',d=>d.view.latest.headChecks.completeness='complete'],
      ['invalid bad sum',d=>d.view.latest.headChecks.results.failure=0],
      ['error retained rows',d=>d.view.latest.headChecks.endpoint='error'],
      ['not attempted retained rows',d=>d.view.latest.headChecks.endpoint='not_attempted']
    ]) {reset();response=clone(retainedInvalid);mutate(response);await read();ok(text().includes('Nothing was adopted'),label+' refuses');}
    reset();response.view.latest.headChecks.endpoint='invalid';response.view.latest.headChecks.completeness='unknown';response.view.latest.headChecks.summary='unknown';await read();
    ok(text().includes('invalid; unknown; unknown')&&!text().includes('Nothing was adopted'),'zero invalid remains unknown');

    const bad = [
      ['PR zero',d=>d.view.binding.pr='0'],['PR leading zero',d=>d.view.binding.pr='01'],['PR sign',d=>d.view.binding.pr='+42'],['PR whitespace',d=>d.view.binding.pr='42 '],['PR decimal',d=>d.view.binding.pr='4.2'],['PR exponent',d=>d.view.binding.pr='1e3'],['PR unicode',d=>d.view.binding.pr='４２'],['PR overflow',d=>d.view.binding.pr='9223372036854775808'],['PR too long',d=>d.view.binding.pr='10000000000000000000'],['numeric PR',d=>d.view.binding.pr=9007199254740992],['missing PR',d=>delete d.view.binding.pr],['null PR',d=>d.view.binding.pr=null],['revision zero',d=>d.view.binding.revision='0'],['attempt overflow',d=>d.view.binding.attempt='18446744073709551616'],['schema',d=>d.schemaVersion=2],['extra field',d=>d.view.ready=true],['wrong key',d=>d.loopKey=keyB],['missing result',d=>delete d.view.latest.headChecks.results.success],['fraction',d=>d.view.latest.headChecks.results.success=0.5],['negative',d=>d.view.latest.headChecks.observedCount=-1],['sum',d=>d.view.latest.headChecks.results.success=1],['count bound',d=>d.view.latest.pr.generalComments=1000001],['invalid calendar',d=>d.readAt='2030-02-30T00:00:00Z'],['invalid hour',d=>d.readAt='2030-01-01T24:00:00Z'],['noncanonical fraction',d=>d.readAt='2030-01-01T00:00:00.100Z'],['HTML repo',d=>d.view.binding.repo='<img src=x onerror=alert(1)>/example'],['null list',d=>d.view.historical=null],['missing field',d=>delete d.view.latest.policy],['review sum',d=>d.view.latest.pr.reviews.unknown=1],['thread sum',d=>d.view.latest.pr.threads.unresolved=1],['complete zero statuses unsupported',d=>d.view.latest.headStatuses.result='present_unsupported'],['bad attribution',d=>d.view.latest.attribution='historical_only'],['bad failed completeness',d=>d.view.latest.headChecks.endpoint='error']
    ];
    for(const [label,mutate] of bad) {reset();mutate(response);await read();ok(text().includes('Nothing was adopted')&&!text().includes('example-org'),label+' refuses whole summary');}
    reset();raw=JSON.stringify(response);raw+=' '.repeat(262144-raw.length);await read();ok(text().includes('example-org'),'text limit equality admitted');
    reset();raw=' '.repeat(262145);await read();ok(text().includes('Nothing was adopted'),'oversize refuses');
    reset();raw='{';await read();ok(text().includes('Nothing was adopted'),'malformed JSON refuses');
    reset();responseStatus=404;await read();ok(text().includes('unsupported'),'old endpoint unavailable, not absent');
    reset();responseStatus=429;await read();ok(text().includes('busy'),'busy fixed message');
    reset();responseStatus=500;await read();ok(text().includes('Nothing was adopted'),'failed read fixed message');
    for(const state of ['not_recorded','unavailable','cleared','tracked','pending','historical']) {
      reset();const v=response.view;v.state=state;
      if(state==='historical'){v.historical=[v.latest];v.historical[0].attribution='historical_only';v.historical[0].freshnessAtRead='stale';response.readAt='2030-01-01T12:05:00.000000001Z';}
      v.latest=null;v.attribution=state==='unavailable'?'unknown':['historical','pending'].includes(state)?'historical_only':'not_captured';
      if(['not_recorded','unavailable'].includes(state))v.binding=null;
      if(state==='cleared'){v.binding.repo=null;v.binding.pr=null;}
      await read();ok(text().includes(state)&&!text().includes('Nothing was adopted'),state+' admitted');
      if(state==='historical')ok(text().includes('stale')&&text().includes('.000000001Z'),'nanosecond stale classification preserved');
    }
    reset();response.view.historical=[clone(response.view.latest),clone(response.view.latest)];response.view.latest=null;response.view.state='historical';response.view.attribution='historical_only';response.view.historical.forEach(c=>{c.attribution='historical_only';c.freshnessAtRead='unknown';c.finishedAt='2099-01-01T00:00:00Z';});await read();ok(text().includes('2099-01-01T00:00:00Z')&&text().includes('unknown'),'two historical future captures retain unknown');
    reset();response.view.latest.headStatuses.completeness='incomplete';response.view.latest.headStatuses.result='present_unsupported';await read();ok(!text().includes('Nothing was adopted'),'actual partial empty status form retained');
    reset();response.view.latest.headChecks={endpoint:'error',queriedCommit:null,completeness:'unknown',summary:'unknown',observedCount:0,results:response.view.latest.headChecks.results};await read();ok(text().includes('error; unknown; unknown'),'failed zero collection stays unknown');

    // Focus continuity through replacement of the native disabled read button.
    for(const status of [200,500]) {
      reset();responseStatus=status;button().focus();await read();
      ok(w.document.activeElement===button(),'initiated focus restored after '+status);
    }
    for(const move of ['focus','Tab','pointer','blur']) {
      reset();response='deferred';button().focus();await read();
      ok(button().disabled,'pending read retains native disabled guard');
      if(move==='focus') {w.document.getElementById('refresh').focus();w.document.activeElement.blur();}
      if(move==='Tab') w.document.dispatchEvent(new w.KeyboardEvent('keydown',{key:'Tab',bubbles:true}));
      if(move==='pointer') w.document.dispatchEvent(new w.Event('pointerdown',{bubbles:true}));
      if(move==='blur') w.dispatchEvent(new w.Event('blur'));
      pending.shift().resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();
      ok(w.document.activeElement!==button(),'completion does not steal focus after '+move);
    }
    for(const invalidate of ['route','mode']) {
      reset();response='deferred';button().focus();await read();const stale=pending.shift();
      if(invalidate==='route') {await navigate(keyB);await navigate(keyA);}
      else {w.document.getElementById('identifiers').click();await settle();w.document.getElementById('identifiers').click();await settle();}
      stale.resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();
      ok(w.document.activeElement!==button(),'stale completion cannot focus after '+invalidate);
    }
    reset();response='deferred';button().focus();await read();const staleFocus=pending.shift();
    await navigate(keyB);await navigate(keyA);
    button().focus();await read();const currentFocus=pending.shift();
    staleFocus.resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();
    ok(button().disabled && w.document.activeElement!==button(),'older serial cannot focus newer pending read');
    currentFocus.resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();
    ok(w.document.activeElement===button(),'older completion does not cancel newer focus continuity');

    ok(readTimers.size===0,'settled and invalidated reads clear deadline timers');
    for(const stage of ['headers','body']) {
      reset();response='deferred';button().focus();await read();const late=pending.shift();
      let deliverBody;
      if(stage==='body') {
        late.resolve({ok:true,status:200,text:()=>new Promise(resolve=>{deliverBody=resolve;})});await settle();
      }
      ok(readTimers.size===1,'one deadline covers '+stage);
      const deadline=[...readTimers.values()][0];deadline();await settle();
      ok(late.signal.aborted && !button().disabled && text().includes('timed out'),'deadline releases busy and requests abort during '+stage);
      ok(w.document.activeElement===button() && readTimers.size===0,'timeout cleans timer and restores initiated focus');
      const beforeLate=reads;
      if(stage==='body')deliverBody(JSON.stringify(savedPRFixture()));
      else late.resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});
      await settle();
      ok(text().includes('timed out')&&!text().includes('example-org')&&reads===beforeLate,'late '+stage+' cannot adopt or automatically replay');
    }

    // Ignore AbortSignal deliberately: serial/privacy guard must drop late replies.
    reset();response='deferred';button().click();button().click();await settle();ok(pending.length===1,'double click only one request');
    await navigate(keyB);await navigate(keyA);ok(pending[0].signal.aborted,'route-away abort requested');
    pending.shift().resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();ok(!text().includes('example-org'),'A→B→A cannot adopt old A');
    button().click();await settle();const old=pending.shift();
    w.document.getElementById('identifiers').click();ok(!text().includes('example-org'),'privacy immediately clears DOM');await settle();
    w.document.getElementById('identifiers').click();await settle();
    button().click();await settle();const newer=pending.shift();old.resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();
    ok(button().disabled&&button().getAttribute('aria-busy')==='true'&&!text().includes('example-org'),'old completion cannot clear new busy or disclose');
    newer.resolve({ok:true,status:200,text:async()=>JSON.stringify(savedPRFixture())});await settle();ok(text().includes('example-org'),'new explicit click adopts');
    dock.loops=[];w.document.getElementById('refresh').click();await settle();ok(!w.document.body.textContent.includes('example-org'),'removed selection clears');
    dock.loops=[{...clone(fixture.dock.loops[0]),key:keyA,evidence:'available'}];w.document.getElementById('refresh').click();await settle();
    reset();await read();aggregateFail=401;w.document.getElementById('refresh').click();await settle();ok(!text().includes('example-org'),'aggregate auth expiry clears');
    ok(!w.__renderError,'actual dock.js has no render exception');
    console.log(`Saved PR observation: ${assertions} assertions; finite schema, exact identities, privacy and async controls executed`);
  } finally { w.close(); }
}
