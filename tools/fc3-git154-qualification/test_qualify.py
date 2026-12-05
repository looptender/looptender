import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('qualify', Path(__file__).with_name('qualify.py'))
q = importlib.util.module_from_spec(spec)
spec.loader.exec_module(q)

PACKAGE = 'github.com/looptender/looptender/internal/sharedpaths'

def events(names=('TestOne',), outcome='pass'):
    rows=[]
    for name in names:
        rows += [{'Action':'run','Test':name}, {'Action':outcome,'Test':name}]
    rows.append({'Action':outcome,'Package':'fiction'})
    return '\n'.join(json.dumps(dict(r, Package=PACKAGE)) for r in rows).encode()

class Harness(unittest.TestCase):
    def test_exact_three_locations(self):
        a='internal/sharedpaths/collect_darwin.go';b='internal/sharedpaths/scratch_ownership_darwin_test.go'
        raw={a:b'prefix '+q.OLD+b' suffix',b:q.OLD+b' and '+q.OLD}
        changed=q.replacements(raw)
        self.assertEqual(sum(v.count(q.NEW) for v in changed.values()),3)
        self.assertEqual(changed[a].replace(q.NEW,q.OLD),raw[a])
        for bad in [{a:q.OLD}, {**raw,a:q.OLD*2}, {**raw,b:q.NEW+q.OLD}, {**raw,'other':q.OLD}]:
            with self.assertRaises(ValueError):q.replacements(bad)
    def test_named_execution(self):
        q.check_go_events(events(),['TestOne'])
        for raw,names,required in [(events(),['TestAbsent'],()),(events(),['TestOne'],['TestOne/case']), (events(outcome='skip'),['TestOne'],()),(events(outcome='fail'),['TestOne'],()),(events(('TestOne','TestOne')),['TestOne'],()),(b'',[],()),(b'not JSON', ['TestOne'],())]:
            with self.assertRaises((ValueError,json.JSONDecodeError)):q.check_go_events(raw,names,required)
    def test_control_needs_actual_assertion(self):
        raw=events(outcome='fail')+b'\n'+json.dumps({'Action':'output','Test':'TestOne','Package':PACKAGE,'Output':'specific assertion'}).encode()
        q.check_go_events(raw,['TestOne'],failure='TestOne',marker='specific assertion')
        for data in [events(outcome='fail'),events(),b'build failed']:
            with self.assertRaises(ValueError):q.check_go_events(data,['TestOne'],failure='TestOne',marker='specific assertion')
    def test_assertion_is_bound_to_exact_failed_test_and_package(self):
        def receipt(marker_test='TestOne/intended', marker_package=PACKAGE, text='specific assertion', terminal=True):
            rows=[{'Action':'run','Test':'TestOne'},
                  {'Action':'run','Test':'TestOne/intended'},
                  {'Action':'output','Test':'TestOne/intended','Output':'unrelated acquisition failure'},
                  {'Action':'fail','Test':'TestOne/intended'},
                  {'Action':'run','Test':'TestOne/sibling'},
                  {'Action':'fail','Test':'TestOne/sibling'},
                  {'Action':'output','Test':marker_test,'Package':marker_package,'Output':text},
                  {'Action':'fail','Test':'TestOne'}]
            if terminal: rows.append({'Action':'fail'})
            return '\n'.join(json.dumps({'Package':PACKAGE,**r}) for r in rows).encode()
        def check(raw):
            return q.check_go_events(raw,['TestOne'],failure='TestOne/intended',marker='specific assertion')
        result=check(receipt())
        self.assertEqual(result['other_failures'],['TestOne','TestOne/sibling'])
        for raw in [receipt(marker_test='TestOne/sibling'),receipt(marker_test=None),
                    receipt(marker_package='fiction/other'),receipt(text='unrelated failure'),
                    receipt(terminal=False)]:
            with self.assertRaises(ValueError):check(raw)
    def test_incomplete_and_duplicate_terminal(self):
        for raw in [json.dumps({'Action':'run','Test':'TestOne','Package':PACKAGE}).encode(),events()+b'\n'+json.dumps({'Action':'pass','Test':'TestOne','Package':PACKAGE}).encode()]:
            with self.assertRaisesRegex(ValueError,'named execution inventory'):q.check_go_events(raw,['TestOne'])
    def test_platform_refuses_before_commands(self):
        with tempfile.TemporaryDirectory() as d, patch.object(q.platform,'system',return_value='Linux'),patch.object(q.subprocess,'run') as run:
            with self.assertRaises(ValueError):q.identity({},Path(d)/'identity.json')
            run.assert_not_called()
    def test_controls_are_unique_in_pinned_sources(self):
        for name,path,old,new,*_ in q.CONTROLS:
            text=(q.ROOT/path).read_text()
            self.assertEqual(text.count(old),1,name)
            self.assertNotEqual(old,new)
    def test_js_skip_is_not_success(self):
        with self.assertRaises(ValueError):q.check_js(b'{"type":"test:pass","name":"fixture","skip":true}')
    def test_stage_failure_stops_before_later_groups(self):
        with tempfile.TemporaryDirectory() as d:
            dest=Path(d)
            calls=[]
            def command(args, log, *a, **kw):
                calls.append(args)
                if len(calls)==1:
                    log.write_bytes(events(('TestQualificationProductionFence',)))
                    return 0
                return 1
            with patch.object(q,'identity',return_value={}), patch.object(q.subprocess,'check_output',return_value=b'go version go1.26.11 darwin/arm64\n'), patch.object(q,'run_command',side_effect=command):
                with self.assertRaisesRegex(ValueError,'stage failure: admission'):
                    q.execute(q.ROOT,dest,dest/'overlay.json')
            self.assertEqual(len(calls),2)
            self.assertFalse((dest/'execution.json').exists())
    def test_unknown_timeout_stops_before_later_groups(self):
        with tempfile.TemporaryDirectory() as d, patch.object(q,'identity',return_value={}), patch.object(q.subprocess,'check_output',return_value=b'go version go1.26.11 darwin/arm64\n'), patch.object(q,'run_command',side_effect=q.subprocess.TimeoutExpired('fiction',1)) as run:
            with self.assertRaises(q.subprocess.TimeoutExpired):q.execute(q.ROOT,Path(d),Path(d)/'overlay.json')
            self.assertEqual(run.call_count,1)
    def test_delivery_is_exact_single_branch_creation(self):
        template=Path(__file__).with_name('qualification.workflow.yml').read_text()
        active=(q.ROOT/q.WORKFLOW).read_text()
        self.assertEqual(active,q.delivery_workflow(template))
        self.assertIn('branches: [cb/fc3-git154-hosted-once]',active)
        self.assertIn('github.event.created == true && github.run_attempt == 1',active)
        self.assertIn('ref: ${{ github.sha }}',active)
        self.assertIn('module.verify_source(path.parents[2])',active)
        self.assertNotIn('workflow_dispatch:',active)
        self.assertNotIn('secrets.',active)
        self.assertNotIn('self-hosted',active)
        self.assertIn('timeout-minutes: 20',active)
    def test_workflow_is_inert_and_separate(self):
        path=Path(__file__).with_name('qualification.workflow.yml')
        self.assertNotIn('.github/workflows',str(path))
        raw=path.read_text()
        self.assertIn('workflow_dispatch:',raw)
        self.assertNotIn('pull_request:',raw)
        self.assertNotIn('continue-on-error',raw)

if __name__=='__main__':unittest.main()
