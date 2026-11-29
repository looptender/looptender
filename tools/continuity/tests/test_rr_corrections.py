"""Focused RR1/RR2 cases; all inputs fictional, no producer/runtime actions."""
import copy
from datetime import timedelta
import unittest
from projection_test_support import projection as shadow
from test_corrections import Corrections, NOW, w

class Focused(unittest.TestCase):
    setUp=Corrections.setUp
    run_case=Corrections.run_case
    row=Corrections.row
    finding=Corrections.finding
    context=Corrections.context
    with_context=Corrections.with_context
    def outcome(self,r):return self.finding(r,'independent','unknown_outcome')
    def open_outcome(self):
        self.c['tasks']['independent']['outcome']='unknown'
        return self.with_context(self.context())
    def test_stale_context_settlement_preserves_occurrence(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled';c=self.context();c['observedAt']=(NOW-timedelta(hours=1)).isoformat()
        b=self.with_context(c,a);self.assertEqual(self.outcome(b)['status'],'unknown');self.assertIs(self.outcome(b)['lastConclusive'],True)
        self.assertEqual(self.outcome(b)['occurrence'],self.outcome(a)['occurrence'])
    def test_foreign_context_settlement_unknown(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled';c=self.context();c['binding']['generation']=2
        self.assertEqual(self.outcome(self.with_context(c,a))['status'],'unknown')
    def test_selected_context_missing_in_pure_api_unknown(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled'
        raw=w.markdown(self.i,'looptender-work','# Fictional context gap');self.c['workSha256']=w.sha(raw)
        report=w.reconcile(self.i,w.sha(raw),w.coverage.pin_sources(self.i),context=self.context(),now=NOW)
        b=shadow.project(self.i,raw,report,self.c,NOW,'timer',a)
        self.assertEqual(self.outcome(b)['status'],'unknown')
    def assigned(self,outcome='complete'):
        self.i['assignmentRecord']='example_record';self.i['assignmentRevision']=1
        i=self.i['items'][2];i['assignment']={'id':'example_assignment','revision':1,'handoffRevision':1};i['owner']={'kind':'assignment','id':'example_assignment'}
        self.c['tasks']['independent'].update(assignment=copy.deepcopy(i['assignment']),owner=copy.deepcopy(i['owner']))
        return {'version':1,'id':'example_record','revisions':[{'revision':1,'binding':copy.deepcopy(self.i['binding']),'inventory':{'coverage':'observed_direct_children','observedAt':NOW.isoformat(),'lanes':[{'thread':'thr_example','execution':'idle','archived':False}]},'rows':[{'spec':{'id':'example_assignment','lane':'thr_example'},'revision':1,'handoffRevision':1,'acknowledged':1,'handoff':{'assignment':'example_assignment','assignmentRevision':1,'outcome':outcome,'remainingRefs':[]}}]}]}
    def mapped(self,record,prior=None):
        raw=w.markdown(self.i,'looptender-work','# Fictional mapped outcome');self.c['workSha256']=w.sha(raw);context=self.context()
        report=w.reconcile(self.i,w.sha(raw),w.coverage.pin_sources(self.i),context=context,assignments=record,now=NOW)
        return shadow.project(self.i,raw,report,self.c,NOW,'timer',prior,context=context)
    def test_stale_assignment_cannot_settle(self):
        record=self.assigned();self.c['tasks']['independent']['outcome']='unknown';a=self.mapped(record)
        record['revisions'][-1]['revision']=2;self.c['tasks']['independent']['outcome']='settled'
        self.assertEqual(self.outcome(self.mapped(record,a))['status'],'unknown')
    def test_existing_assignment_obligation_can_have_settled_outcome(self):
        record=self.assigned('unfinished');self.c['tasks']['independent']['outcome']='unknown';a=self.mapped(record)
        self.c['tasks']['independent']['outcome']='settled';b=self.mapped(record,a)
        self.assertEqual(self.outcome(b)['status'],'resolved');self.assertEqual(self.row(b,'independent')['disposition'],'existing_obligation')
    def test_unrelated_unknown_does_not_block_mapped_settlement(self):
        record=self.assigned();self.c['tasks']['independent']['outcome']='unknown';a=self.mapped(record)
        self.i['items'][0]['authorization']['state']='unknown';self.c['tasks']['independent']['outcome']='settled'
        self.assertEqual(self.outcome(self.mapped(record,a))['status'],'resolved')
    def test_missing_owner_does_not_prove_settlement(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled';self.i['items'][2]['owner']=None;self.c['tasks']['independent']['owner']=None
        self.assertEqual(self.outcome(self.with_context(self.context(),a))['status'],'unknown')
    def test_hold_allows_observing_settlement_without_work_permission(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled';c=self.context();c['controls']['stop']=True
        b=self.with_context(c,a);self.assertEqual(self.outcome(b)['status'],'resolved');self.assertEqual(b['ready'],[]);self.assertEqual(b['autoAction'],'none')
    def test_settlement_is_not_readiness(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled';self.c['tasks']['independent']['evidence']='unknown'
        self.i['items'][2]['authorization']['state']='unknown';self.i['items'][2]['dependsOn']=None
        b=self.with_context(self.context(),a);self.assertEqual(self.outcome(b)['status'],'resolved');self.assertEqual(self.row(b,'independent')['disposition'],'unknown')
    def test_invalid_capture_time_remains_unavailable_receipt(self):
        a=self.open_outcome();self.c['tasks']['independent']['outcome']='settled'
        for invalid in ('invalid','2026-11-29T12:00:00'):
            self.c['observedAt']=invalid;b=self.with_context(self.context(),a)
            self.assertEqual(self.outcome(b)['status'],'unknown');self.assertFalse(b['captureCurrent']);self.assertEqual(b['evidence']['captureObservedAt'],invalid)
            shadow.validate_prior(b,self.i['id'])
    def test_no_conclusive_history_cannot_have_occurrences(self):
        self.c['tasks']['independent']['evidence']='unknown';a=self.run_case();self.finding(a,'independent')['occurrence']=1
        with self.assertRaisesRegex(shadow.Refused,'prior_unreachable_history'):self.run_case(prior=a)
    def test_reachable_false_history_with_zero_or_prior_occurrence(self):
        self.c['tasks']['independent']['activity']='active';a=self.run_case();self.assertEqual(self.finding(a,'independent')['occurrence'],0)
        self.c['tasks']['independent']['activity']='available';b=self.run_case(prior=a)
        self.c['tasks']['independent']['activity']='active';c=self.run_case(prior=b);self.assertEqual(self.finding(c,'independent')['occurrence'],1)
        for r in (a,b,c):shadow.validate_prior(r,self.i['id'])
    def test_present_raw_work_digest_must_match(self):
        a=self.run_case();a['evidence']['inputs']['work']='0'*64
        with self.assertRaisesRegex(shadow.Refused,'prior_raw_work_binding'):shadow.validate_prior(a,self.i['id'])
    def test_absent_raw_hash_is_valid_pure_api(self):
        a=self.run_case();self.assertTrue(all(v is None for v in a['evidence']['inputs'].values()));shadow.validate_prior(a,self.i['id'])
        a['evidence']['inputs']['work']=a['workSha256'];shadow.validate_prior(a,self.i['id'])
    def test_generated_time_must_be_aware_capture_time_need_not_parse(self):
        for invalid in ('bad','2026-11-29T12:00:00','2026-11-29'):
            a=self.run_case();a['observedAt']=invalid
            with self.subTest(invalid=invalid),self.assertRaises(shadow.Refused):shadow.validate_prior(a,self.i['id'])
        for valid in ('2026-11-29T12:00:00Z','2026-11-29T12:00:00+07:00'):
            a=self.run_case();a['observedAt']=valid;shadow.validate_prior(a,self.i['id'])
    def test_policy_identity_retains_json_types(self):
        for value in (300.0,'300',True):
            a=self.run_case();a['evidence']['rules']['captureMaxAgeSeconds']=value
            with self.subTest(value=value),self.assertRaisesRegex(shadow.Refused,'prior_rule_migration_required'):shadow.validate_prior(a,self.i['id'])

del Corrections
if __name__=='__main__':unittest.main(verbosity=2)
