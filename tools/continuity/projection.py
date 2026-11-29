#!/usr/bin/env python3
"""Offline Looptender continuity projection. No BB, network, subprocess or dispatch API."""
import argparse
from datetime import datetime, timezone
from datetime import datetime as Timestamp
import json
from pathlib import Path
import sys
sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
from .core import project_work as work
from .core.validation import Refused, decode, digest, require

TRIGGERS = {'turn_end', 'handoff', 'context_recovery', 'startup', 'timer'}
GATES = {'stop', 'pause', 'budget', 'permission', 'person', 'disabled', 'completed', 'superseded', 'transfer'}

def validate_capture(c):
    require(work.coverage.keys(c, 'version workId workSha256 binding observedAt adapter controls execution tasks capacity'), 'capture_schema')
    require(type(c['version']) is int and c['version'] == 1 and c['adapter'] in {'process', 'runner', 'sessionpipe', 'bb'}, 'capture_version')
    require(work.valid_id(c['workId']) and isinstance(c['workSha256'], str) and work.coverage.HASH.fullmatch(c['workSha256']), 'capture_identity')
    require(c['binding'] is None or work.coverage.binding(c['binding']), 'capture_binding')
    require(isinstance(c['controls'], dict) and set(c['controls']) == GATES and all(v is None or type(v) is bool for v in c['controls'].values()), 'capture_controls')
    require(c['execution'] in {'active', 'idle', 'pending', 'unknown'}, 'capture_execution')
    require(isinstance(c['tasks'], dict) and len(c['tasks']) <= 512, 'capture_task_bound')
    for k,t in c['tasks'].items():
        require(work.valid_id(k) and work.coverage.keys(t, 'itemRevision assignment owner activity outcome evidence'), 'task_schema')
        require(work.coverage.positive(t['itemRevision']) and (t['owner'] is None or isinstance(t['owner'], dict)), 'task_identity')
        require(t['activity'] in {'available', 'active', 'ci_wait', 'external_wait', 'unknown'}, 'task_activity')
        require(t['outcome'] in {'settled', 'unknown'} and t['evidence'] in {'present', 'missing', 'unknown'}, 'task_outcome')
    cap=c['capacity']
    require(cap is None or work.coverage.keys(cap, 'free compatible') and type(cap['free']) is int and 0 <= cap['free'] <= 64 and isinstance(cap['compatible'], list) and len(cap['compatible']) <= 512 and all(work.valid_id(i) for i in cap['compatible']), 'capacity_schema')

RECEIPT_LIMIT=4*1024*1024
FINDING_LIMIT=8192
INPUT_LIMIT=12*1024*1024
INPUT_NAMES={'work','capture','context','assignments','previous','prior'}
RULES={'contract':'continuity-shadow-2','captureMaxAgeSeconds':300,'implementationSha256':work.sha(Path(__file__).read_bytes()),
       'helpers':{str(p.relative_to(HERE)):work.sha(p.read_bytes())
                  for p in [HERE/'__init__.py', HERE/'inspect_projection.py',
                            *sorted((HERE/'core').glob('*.py'))]}}
RESULT_KEYS='version workId workSha256 workRevision trigger observedAt captureSha256 autoAction objectiveComplete captureCurrent evidenceClass runtimeHeld items findings ready avoidableCapacityUpperBound wouldReviewStop digestDelivery semanticProgress limitations evidence'
DISPOSITIONS={'runtime_held','unknown','unknown_outcome_fenced','person_gated','existing_obligation','declared_closed','dependency_waiting','active','ci_wait','external_wait','declared_wait','independent_ready'}

def aware_timestamp(value):
    try:
        at=Timestamp.fromisoformat(value.replace('Z','+00:00'))
        return at.tzinfo is not None and at.utcoffset() is not None
    except (ValueError,TypeError,AttributeError):
        return False

def validate_prior(p, work_id):
    """Exact versioned receipt, never a permissive cache of caller claims."""
    require(work.coverage.keys(p,RESULT_KEYS),'prior_schema')
    require(type(p['version']) is int and p['version']==2 and p['workId']==work_id,'prior_version_or_identity')
    hash_value=lambda v:isinstance(v,str) and bool(work.coverage.HASH.fullmatch(v))
    require(all(hash_value(p[k]) for k in ('workSha256','captureSha256')) and work.coverage.positive(p['workRevision']),'prior_binding')
    require(p['trigger'] in TRIGGERS and aware_timestamp(p['observedAt']),'prior_trigger')
    require(p['autoAction']=='none' and p['objectiveComplete'] is False and p['semanticProgress'] is False and p['digestDelivery']=='not_attempted' and p['evidenceClass']=='supplied_unattested_capture','prior_authority')
    require(all(type(p[k]) is bool for k in ('captureCurrent','runtimeHeld','wouldReviewStop')),'prior_flags')
    require(p['limitations']==['declared_evidence_only','no_dispatch','no_context_injection','no_causal_claim'],'prior_limitations')
    ev=p['evidence']
    require(work.coverage.keys(ev,'canonical inputs captureObservedAt contextObservedAt rules') and json.dumps(ev['rules'],sort_keys=True,separators=(',',':'))==json.dumps(RULES,sort_keys=True,separators=(',',':')),'prior_rule_migration_required')
    require(work.coverage.keys(ev['canonical'],'workSha256 registerRevision context assignments pins') and ev['canonical']['workSha256']==p['workSha256'] and type(ev['canonical']['registerRevision']) is int and ev['canonical']['registerRevision']==p['workRevision'] and all(hash_value(ev['canonical'][k]) for k in ('workSha256','context','assignments','pins')),'prior_canonical_evidence')
    require(isinstance(ev['inputs'],dict) and set(ev['inputs'])==INPUT_NAMES and all(v is None or hash_value(v) for v in ev['inputs'].values()),'prior_input_evidence')
    require(ev['inputs']['work'] is None or ev['inputs']['work']==p['workSha256'],'prior_raw_work_binding')
    require(isinstance(ev['captureObservedAt'],str) and (ev['contextObservedAt'] is None or isinstance(ev['contextObservedAt'],str)),'prior_observation')
    require(isinstance(p['items'],list) and len(p['items'])<=512,'prior_items')
    ids=set(); ready=set()
    for r in p['items']:
        require(work.coverage.keys(r,'id owner disposition reasons') and work.valid_id(r['id']) and r['id'] not in ids and r['disposition'] in DISPOSITIONS,'prior_item')
        require(r['owner'] is None or work.coverage.keys(r['owner'],'kind id') and r['owner']['kind'] in {'coordinator','assignment'} and work.coverage.workflow.text(r['owner']['id'],256),'prior_owner')
        require(isinstance(r['reasons'],list) and len(r['reasons'])<=1 and all(v in {'capture_or_controls_unknown','task_evidence_unknown'} for v in r['reasons']),'prior_reasons')
        ids.add(r['id'])
        if r['disposition']=='independent_ready':ready.add(r['id'])
    require(p['ready']==sorted(ready) and (not p['runtimeHeld'] or not ready),'prior_ready')
    cap=p['avoidableCapacityUpperBound']
    require(cap is None or type(cap) is int and 0<=cap<=min(64,len(ready)),'prior_capacity')
    require(isinstance(p['findings'],dict) and len(p['findings'])<=FINDING_LIMIT,'prior_finding_bound')
    for key,f in p['findings'].items():
        require(work.coverage.keys(f,'rule subject value status fingerprint notify lastConclusive occurrence'),'prior_finding_schema')
        require(f['rule'] in {'ready_unserved','acceptance_gap','unknown_outcome','scope_omission'} and work.valid_id(f['subject']),'prior_finding_identity')
        require(f['value'] is None or type(f['value']) is bool,'prior_value')
        state='unknown' if f['value'] is None else 'open' if f['value'] else 'resolved'
        require(f['status']==state and key==digest([work_id,f['rule'],f['subject']])[:24] and f['fingerprint']==digest([f['rule'],f['subject'],state]),'prior_finding')
        require(f['lastConclusive'] is None or type(f['lastConclusive']) is bool,'prior_last_conclusive')
        require(f['value'] is None or f['lastConclusive'] is f['value'],'prior_last_value')
        require(type(f['occurrence']) is int and 0<=f['occurrence']<2**63 and (f['lastConclusive'] is not True or f['occurrence']>0),'prior_occurrence')
        require(f['lastConclusive'] is not None or f['occurrence']==0,'prior_unreachable_history')
        require(type(f['notify']) is bool and (not f['notify'] or f['value'] is True and f['occurrence']>0),'prior_notify')
    # Enforce the same complete serialization bound on producer and consumer.
    require(len(json.dumps(p,sort_keys=True).encode())<RECEIPT_LIMIT,'receipt_bound')

def project(w, raw, report, capture, now, trigger, prior=None, max_age=300, context=None, inputs=None):
    """Readiness is conditional on declared captures, never live authority or dispatch permission."""
    require(trigger in TRIGGERS, 'trigger_unknown')
    require(type(max_age) is int and max_age==RULES['captureMaxAgeSeconds'],'unsupported_freshness_policy')
    validate_capture(capture)
    if context is not None:
        work.coverage.validate_context(context)
        require(work.coverage.digest(context)==report['evidence']['context'],'context_report_mismatch')
    if prior is not None: validate_prior(prior, w['id'])
    valid=(capture['workId']==w['id'] and capture['workSha256']==work.sha(raw)
           and capture['binding']==w['binding'] and w['binding'] is not None
           and work.coverage.fresh(capture['observedAt'], now, max_age))
    context_current=(context is None and report['evidence']['context']==work.coverage.digest(None)) or (context is not None and context['binding']==w['binding'] and context['health']=='complete' and work.coverage.fresh(context['observedAt'],now,max_age))
    context_hold=context is not None and (not context['controls']['enabled'] or any(context['controls'][k] for k in work.coverage.CONTROLS-{'enabled'}))
    # A stale/foreign hold suppresses assessment, but is not proof of resolution.
    global_hold=(valid and any(v is True for v in capture['controls'].values())) or (context_current and context_hold)
    controls_known=all(type(v) is bool for v in capture['controls'].values()) and context_current
    # Direct pure callers must supply the canonical context when the report selected it.
    if context is None and report['evidence']['context'] != work.coverage.digest(None): controls_known=False
    coverage_rows={r['id']:r for r in (report['coverage'] or {}).get('items',[])}
    coverage_current=context is not None and context_current and not any(m['subject'] in {'context','assignments'} for m in report['missingInputs'])
    per={i['id']:[] for i in w['items']}
    for f in report['findings']:
        if f['subject'] in per: per[f['subject']].append(f['class'])
    rows=[]; predicates={}; ready=[]
    by_id={i['id']:i for i in w['items']}
    local_usable={}; outcome_bound={}
    for key,i in by_id.items():
        t=capture['tasks'].get(key); out=coverage_rows.get(key)
        current=bool(valid and t and t['itemRevision']==i['revision'] and t['owner']==i['owner'] and t['assignment']==i['assignment'])
        missing=any(f['subject']==key for f in report['missingInputs'])
        mapped=i['assignment'] is None or (coverage_current and out is not None and out['reason'] is None and out['disposition']!='unknown')
        # Outcome evidence needs identity/assignment binding, not work readiness.
        outcome_bound[key]=bool(current and context_current and i['owner'] is not None and mapped)
        local_usable[key]=bool(current and not missing and mapped and i['owner'] is not None and i['authorization']['state']=='authorized' and i['dependsOn'] is not None and t['evidence']=='present' and t['outcome']=='settled')
    # Reuse the same full evaluability predicate throughout the dependency graph.
    # Three-valued acceptance: unavailable is None; known unfinished/gated is False.
    acceptance={}
    def usable_acceptance(key, visiting=frozenset()):
        if key in acceptance:return acceptance[key]
        if key in visiting or not local_usable.get(key,False):return None
        i=by_id[key];out=coverage_rows.get(key)
        children=[usable_acceptance(d['id'],visiting|{key}) for d in i['dependsOn']]
        value=None if any(v is None for v in children) else bool(i['state']=='closed' and i['personGate']['state']=='none' and 'item_acceptance_unavailable' not in per[key] and all(children) and (i['assignment'] is None or out['disposition']=='declared_closed'))
        acceptance[key]=value;return value
    for key in by_id:usable_acceptance(key)
    def predicate(rule, subject, value):
        # Identity excludes revision, timestamps and unrelated findings.
        key=digest([w['id'],rule,subject])[:24]
        predicates[key]={'rule':rule,'subject':subject,'value':value}
    for i in w['items']:
        key=i['id']; t=capture['tasks'].get(key); reasons=[]
        current=bool(valid and t and t['itemRevision']==i['revision'] and t['owner']==i['owner'] and t['assignment']==i['assignment'])
        out=coverage_rows.get(key)
        deps=[usable_acceptance(d['id']) for d in i['dependsOn'] or []]
        missing=not local_usable[key]
        # Unknown operation outcomes are named explicitly, with no retry authority.
        outcome_only=current and t['outcome']=='unknown'
        if global_hold and valid and context_current: disposition='runtime_held'
        elif not valid or not controls_known: disposition='unknown'; reasons.append('capture_or_controls_unknown')
        elif outcome_only: disposition='unknown_outcome_fenced'
        elif missing or any(v is None for v in deps): disposition='unknown'; reasons.append('task_evidence_unknown')
        elif i['personGate']['state']=='held': disposition='person_gated'
        elif i['assignment'] is not None and out['disposition']=='existing_obligation': disposition='existing_obligation'
        elif i['state']=='closed': disposition='declared_closed' if 'item_acceptance_unavailable' not in per[key] and t['evidence']=='present' else 'unknown'
        elif not all(deps) or 'dependency_unmet' in per[key]: disposition='dependency_waiting'
        elif t['activity'] in {'active','ci_wait','external_wait'}: disposition=t['activity']
        elif i['state']=='waiting': disposition='declared_wait'
        elif i['state']=='open' and t['activity']=='available' and i['owner'] is not None and i['dependsOn'] is not None and t['evidence']=='present':
            disposition='independent_ready'; ready.append(key)
        else: disposition='unknown'
        rows.append({'id':key,'owner':i['owner'],'disposition':disposition,'reasons':reasons})
        evaluable=disposition not in {'unknown','unknown_outcome_fenced'}
        predicate('ready_unserved',key,True if disposition=='independent_ready' and capture['execution']=='idle' else False if evaluable and capture['execution']!='unknown' else None)
        predicate('acceptance_gap',key,True if 'item_acceptance_unavailable' in per[key] else False if i['state']=='closed' and disposition=='declared_closed' else None)
        predicate('unknown_outcome',key,t['outcome']=='unknown' if outcome_bound[key] else None)
    # Existing pinned work-source inventory is the independent omission denominator.
    # This adds a join over the same declarations, never a new task ledger.
    declared={k for s in w['workSources'] for k in s['itemIds']}; ids=set(per)
    source_unknown=any(f['class'] in {'source_drift','source_unavailable','work_source_missing'} for f in report['findings'])
    for k in sorted(declared|ids): predicate('scope_omission',k,None if source_unknown or not w['workSources'] else k in declared-ids)
    for f in report['findings']:
        if f['class']=='unfinished_item_removed': predicate('ready_unserved',f['subject'],None)
    # Preserve evidence loss: disappearance from current predicates is unknown, not resolved.
    old=(prior or {}).get('findings',{})
    for k,v in old.items():
        if k not in predicates: predicates[k]={'rule':v['rule'],'subject':v['subject'],'value':None}
    findings={}
    for key,p in predicates.items():
        before=old.get(key); value=p['value']
        state='open' if value is True else 'resolved' if value is False else 'unknown'
        fingerprint=digest([p['rule'],p['subject'],state])
        last=before['lastConclusive'] if before else None
        occurrence=before['occurrence'] if before else 0
        notify=value is True and last is not True
        if notify: occurrence+=1
        findings[key]={**p,'status':state,'fingerprint':fingerprint,'notify':notify,
                       'lastConclusive':last if value is None else value,'occurrence':occurrence}
    cap=capture['capacity'] if valid and controls_known and not global_hold else None
    unknown_ids={r['id'] for r in rows if r['disposition'] in {'unknown','unknown_outcome_fenced'}}
    if cap is not None and any(k not in by_id or k in unknown_ids for k in cap['compatible']):cap=None
    capacity=None if cap is None else min(cap['free'], len(set(ready)&set(cap['compatible'])))
    result={'version':2,'workId':w['id'],'workSha256':work.sha(raw),'workRevision':w['revision'],
            'trigger':trigger,'observedAt':now.isoformat(),'captureSha256':digest(capture),
            'autoAction':'none','objectiveComplete':False,'captureCurrent':valid,'evidenceClass':'supplied_unattested_capture',
            'runtimeHeld':global_hold,'items':rows,'findings':findings,
            'ready':sorted(ready),'avoidableCapacityUpperBound':capacity,
            'wouldReviewStop':bool(ready) and capture['execution']=='idle' and trigger=='turn_end',
            'digestDelivery':'not_attempted','semanticProgress':False,
            'evidence':{'canonical':dict(report['evidence']),'inputs':inputs or {k:None for k in INPUT_NAMES},'captureObservedAt':capture['observedAt'],'contextObservedAt':None if context is None else context['observedAt'],'rules':{**RULES,'helpers':dict(RULES['helpers'])}},
            'limitations':['declared_evidence_only','no_dispatch','no_context_injection','no_causal_claim']}
    validate_prior(result,w['id'])
    return result

def run(work_path, capture_path, trigger, prior_path=None, previous_path=None, context_path=None, assignments_path=None):
    # Selected files and source pins are bracketed; this is cooperative consistency,
    # not an atomic multi-file snapshot and not immunity to ABA/hostile replacement.
    paths={'work':(work_path,work.WORK_LIMIT),'capture':(capture_path,128*1024),
           'context':(context_path,work.coverage.LIMIT),'assignments':(assignments_path,work.coverage.LIMIT),
           'previous':(previous_path,work.CHECKPOINT_LIMIT),'prior':(prior_path,RECEIPT_LIMIT)}
    selected={k:work.read_file(p,n) for k,(p,n) in paths.items() if p is not None}
    require(sum(map(len,selected.values()))<=INPUT_LIMIT,'aggregate_input_bound')
    c=decode(selected['capture'],128*1024)
    w,raw,report=work.inspect(work_path,context_path,assignments_path,previous_path)
    require(raw==selected['work'],'work_changed_during_read')
    context=None if context_path is None else decode(selected['context'],work.coverage.LIMIT)
    require(work.coverage.digest(context)==report['evidence']['context'],'context_changed_during_read')
    assignments=None if assignments_path is None else decode(selected['assignments'],work.coverage.LIMIT)
    require(work.coverage.digest(assignments)==report['evidence']['assignments'],'assignments_changed_during_read')
    prior=None if prior_path is None else decode(selected['prior'],RECEIPT_LIMIT)
    result=project(w,raw,report,c,datetime.now(timezone.utc),trigger,prior,context=context,
                   inputs={k:work.sha(selected[k]) if k in selected else None for k in INPUT_NAMES})
    for k,b in selected.items():
        p,n=paths[k];require(b==work.read_file(p,n),'snapshot_changed')
    pins=work.coverage.pin_sources(w)
    require(work.coverage.digest(sorted((k[0],k[1],v) for k,v in pins.items()))==report['evidence']['pins'],'source_changed_during_read')
    return result

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--work',required=True);p.add_argument('--capture',required=True)
    p.add_argument('--trigger',choices=sorted(TRIGGERS),default='timer')
    p.add_argument('--prior');p.add_argument('--previous');p.add_argument('--context');p.add_argument('--assignments')
    a=p.parse_args()
    try:
        r=run(a.work,a.capture,a.trigger,a.prior,a.previous,a.context,a.assignments)
        print(json.dumps(r,sort_keys=True));return 0
    except (Refused,OSError,ValueError,TypeError,KeyError):
        print(json.dumps({'version':1,'autoAction':'none','verdict':'cannot_assess','reason':'invalid_or_unavailable_input'}));return 2
if __name__=='__main__':sys.exit(main())
