"""Permanent fictional correction cases; original author/reviewer oracles unchanged."""
import copy
from datetime import timedelta
import json
import unittest
from unittest.mock import patch
from projection_test_support import projection as shadow
from test_projection import Tests, NOW, w

class Corrections(unittest.TestCase):
    setUp=Tests.setUp
    run_case=Tests.run_case
    row=Tests.row
    finding=Tests.finding
    def accept(self,k):
        r=next(i for i in self.i['items'] if i['id']==k);r['state']='closed'
        r['acceptance']={'accepted':True,'itemRevision':r['revision'],'workSourceRevision':r['workSource']['revision'],'workSourceDigest':r['workSource']['sha256'],'evidenceRefs':['example:artifact']}
    def context(self):
        return {'version':1,'binding':copy.deepcopy(self.i['binding']),'observedAt':NOW.isoformat(),'health':'complete','coordinatorState':'waiting','controls':{k:k=='enabled' for k in w.coverage.CONTROLS},'objectiveAcceptance':None}
    def with_context(self,c,prior=None):
        raw=w.markdown(self.i,'looptender-work','# Fictional correction');self.c['workSha256']=w.sha(raw)
        report=w.reconcile(self.i,w.sha(raw),w.coverage.pin_sources(self.i),context=c,now=NOW)
        return shadow.project(self.i,raw,report,self.c,NOW,'turn_end',prior,context=c)
    def test_unpinned_freshness_override_refused(self):
        raw=w.markdown(self.i,'looptender-work','# Fictional policy')
        report=w.reconcile(self.i,w.sha(raw),w.coverage.pin_sources(self.i),now=NOW)
        with self.assertRaises(shadow.Refused):shadow.project(self.i,raw,report,self.c,NOW,'timer',max_age=3600)
    def test_receipt_rules_do_not_alias_runtime_policy(self):
        a=self.run_case();a['evidence']['rules']['contract']='changed'
        self.assertEqual(self.run_case()['evidence']['rules']['contract'],'continuity-shadow-2')
    def test_transitive_unknown_acceptance(self):
        self.accept('author');self.accept('review');self.i['items'][2]['dependsOn']=[{'id':'review','revision':1}]
        self.i['items'][0]['authorization']['state']='unknown'
        r=self.run_case();self.assertEqual(self.row(r,'independent')['disposition'],'unknown')
    def test_transitive_valid_acceptance(self):
        self.accept('author');self.accept('review');self.i['items'][2]['dependsOn']=[{'id':'review','revision':1}]
        self.assertIn('independent',self.run_case()['ready'])
    def test_closed_unowned_prerequisite_unknown(self):
        self.accept('author');self.i['items'][0]['owner']=None;self.c['tasks']['author']['owner']=None
        self.assertEqual(self.row(self.run_case(),'review')['disposition'],'unknown')
    def test_stale_context_hold_preserves_open_occurrence(self):
        a=self.with_context(self.context());c=self.context();c['observedAt']=(NOW-timedelta(hours=1)).isoformat();c['controls']['paused']=True
        b=self.with_context(c,a);self.assertEqual(self.finding(b,'independent')['status'],'unknown')
        d=self.with_context(self.context(),b);self.assertFalse(self.finding(d,'independent')['notify'])
    def test_foreign_context_hold_cannot_resolve(self):
        a=self.with_context(self.context());c=self.context();c['binding']['generation']=2;c['controls']['stop']=True
        self.assertEqual(self.finding(self.with_context(c,a),'independent')['status'],'unknown')
    def test_fresh_context_hold_resolves(self):
        a=self.with_context(self.context());c=self.context();c['controls']['paused']=True
        self.assertEqual(self.finding(self.with_context(c,a),'independent')['status'],'resolved')
    def test_unknown_hold_controls_do_not_authorize(self):
        self.c['controls']['permission']=None
        self.assertEqual(self.run_case()['ready'],[])
    def test_unknown_occurrence_chain_then_false_then_true(self):
        a=self.run_case();occ=self.finding(a,'independent')['occurrence'];self.c['tasks']['independent']['evidence']='unknown'
        b=self.run_case(prior=a);c=self.run_case(prior=b)
        self.assertEqual(self.finding(c,'independent')['occurrence'],occ)
        self.c['tasks']['independent']['evidence']='present';d=self.run_case(prior=c)
        self.assertFalse(self.finding(d,'independent')['notify'])
        self.c['tasks']['independent']['activity']='active';e=self.run_case(prior=d)
        self.c['tasks']['independent']['activity']='available';f=self.run_case(prior=e)
        self.assertEqual(self.finding(f,'independent')['occurrence'],occ+1)
        self.assertTrue(self.finding(f,'independent')['notify'])
    def test_unknown_then_first_true_notifies(self):
        self.c['tasks']['independent']['evidence']='unknown';a=self.run_case()
        self.c['tasks']['independent']['evidence']='present';b=self.run_case(prior=a)
        self.assertEqual(self.finding(b,'independent')['occurrence'],1);self.assertTrue(self.finding(b,'independent')['notify'])
    def test_unrelated_unknown_does_not_poison_capacity(self):
        self.c['tasks']['author']['evidence']='unknown'
        self.assertEqual(self.run_case()['avoidableCapacityUpperBound'],1)
    def test_missing_compatible_task_capacity_unknown(self):
        self.c['capacity']['compatible'].append('absent');self.assertIsNone(self.run_case()['avoidableCapacityUpperBound'])
    def test_compatible_known_active_capacity_zero(self):
        self.c['tasks']['independent']['activity']='ci_wait';self.assertEqual(self.run_case()['avoidableCapacityUpperBound'],0)
    def test_whole_count_limit_refuses_not_prefix(self):
        self.i['workSources'][0]['itemIds'].extend('missing'+str(n) for n in range(shadow.FINDING_LIMIT))
        with self.assertRaises(shadow.Refused):self.run_case()
    def test_whole_byte_limit_refuses_not_prefix(self):
        with patch.object(shadow,'RECEIPT_LIMIT',1000),self.assertRaises(shadow.Refused):self.run_case()
    def test_prior_rule_migration_refused(self):
        a=self.run_case();a['evidence']['rules']=copy.deepcopy(a['evidence']['rules']);a['evidence']['rules']['contract']='other-rules'
        with self.assertRaises(shadow.Refused):self.run_case(prior=a)
    def test_strict_prior_versions(self):
        for v in (True,1,2.0,3):
            a=self.run_case();a['version']=v
            with self.subTest(v=v),self.assertRaises(shadow.Refused):self.run_case(prior=a)
    def test_strict_prior_finding_invariants(self):
        changes={'value':False,'notify':'yes','lastConclusive':False,'occurrence':True,'extra':0}
        for key,value in changes.items():
            a=self.run_case();self.finding(a,'independent')[key]=value
            with self.subTest(key=key),self.assertRaises(shadow.Refused):self.run_case(prior=a)
    def test_strict_nested_evidence(self):
        a=self.run_case();a['evidence']['inputs']['surprise']='0'*64
        with self.assertRaises(shadow.Refused):self.run_case(prior=a)
    def test_schema_accepts_existing_portable_owner_text(self):
        self.i['binding']['coordinator']='process://example.com/owned-loop'
        self.c['binding']=copy.deepcopy(self.i['binding'])
        for i in self.i['items']:
            i['owner']['id']=self.i['binding']['coordinator'];self.c['tasks'][i['id']]['owner']=copy.deepcopy(i['owner'])
        self.assertIn('independent',self.run_case()['ready'])
    def file_run(self,previous=False):
        raw=w.markdown(self.i,'looptender-work','# Fictional IO');self.c['workSha256']=w.sha(raw)
        report=w.reconcile(self.i,w.sha(raw),w.coverage.pin_sources(self.i),now=NOW)
        values={'WORK.md':raw,'capture.json':json.dumps(self.c).encode(),'context.json':json.dumps(self.context()).encode()}
        if previous:values['previous.md']=w.markdown({'version':1,'registerId':self.i['id'],'revision':self.i['revision'],'workSha256':w.sha(raw),'workMarkdown':raw.decode(),'report':report},'looptender-handoff','# Fictional checkpoint')
        for name,b in values.items():p=self.root/name;p.write_bytes(b);p.chmod(0o600)
        class Clock:
            @staticmethod
            def now(tz=None):return NOW
        with patch.object(shadow,'datetime',Clock),patch.object(w,'datetime',Clock):
            return shadow.run(str(self.root/'WORK.md'),str(self.root/'capture.json'),'timer',previous_path=str(self.root/'previous.md') if previous else None,context_path=str(self.root/'context.json'))
    def test_selected_file_and_checkpoint_provenance(self):
        r=self.file_run(True);ev=r['evidence'];names={'work':'WORK.md','capture':'capture.json','context':'context.json','previous':'previous.md'}
        for k,n in names.items():self.assertEqual(ev['inputs'][k],w.sha((self.root/n).read_bytes()))
        self.assertEqual(ev['captureObservedAt'],NOW.isoformat());self.assertEqual(ev['contextObservedAt'],NOW.isoformat())
        self.assertEqual(ev['rules']['implementationSha256'],w.sha((shadow.HERE/'projection.py').read_bytes()))
        self.assertEqual(set(ev['rules']['helpers']),{'__init__.py', 'inspect_projection.py'} | {'core/'+p.name for p in (shadow.HERE/'core').glob('*.py')})
    def test_context_readback_race_refused(self):
        original=w.read_file;counts={}
        def read(p,n):
            b=original(p,n);key=str(p);counts[key]=counts.get(key,0)+1
            return b+b' ' if key.endswith('context.json') and counts[key]>=4 else b
        with patch.object(w,'read_file',side_effect=read),self.assertRaises(shadow.Refused):self.file_run()
    def test_source_readback_race_refused(self):
        original=w.coverage.pin_sources;count=0
        def pins(i):
            nonlocal count
            count+=1;r=original(i)
            if count>=4:r=dict(r);r[('authoritySources','authority')]='source_drift'
            return r
        with patch.object(w.coverage,'pin_sources',side_effect=pins),self.assertRaises(shadow.Refused):self.file_run()

# Imported fixture class is not a second test suite in this module.
del Tests
if __name__=='__main__':unittest.main(verbosity=2)
