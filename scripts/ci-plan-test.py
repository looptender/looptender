import importlib.util
import json
import os
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch


def load(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(name + '.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


plan, gate = load('ci-plan'), load('ci-gate')
NEVER = lambda: None
RECORDED = json.loads(Path(__file__).with_name('testdata').joinpath('ci-merge-queue-runs.json').read_text())


class PlanTests(unittest.TestCase):
    def test_goal_duplicates_changes_select_native_subset(self):
        for source in ('cmd/looptender/goal.go', 'cmd/looptender/goal_duplicates.go',
                       'cmd/looptender/goal_duplicates_test.go', 'internal/control/goal_record_parse_test.go'):
            with self.subTest(source=source):
                ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                self.assertTrue(ready[4]['run_macos_race'])
                self.assertTrue(ready[4]['run_race'])
                self.assertTrue(ready[4]['run_windows'])
                draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                self.assertFalse(draft[4]['run_macos_race'])
                self.assertFalse(draft[4]['run_race'])
                self.assertFalse(draft[4]['run_windows'])

    def test_full_run_uses_the_macos_image_with_the_admitted_git(self):
        full = plan.plan('push', '', NEVER, lambda: [])
        self.assertEqual(full[3], ['ubuntu-24.04', 'macos-26'])

    def test_shared_paths_portable_sources_select_native_checks(self):
        sources = ('internal/sharedpaths/collect.go', 'internal/sharedpaths/paths_test.go',
                   'cmd/looptender/shared_paths.go', 'cmd/looptender/shared_paths_test.go')
        for source in sources:
            with self.subTest(source=source):
                ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                self.assertTrue(ready[4]['run_macos_race'])
                self.assertTrue(ready[4]['run_race'])
                self.assertTrue(ready[4]['run_windows'])
                draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                self.assertFalse(draft[4]['run_macos_race'])
        without = tuple(p for p in plan.MACOS_SENSITIVE_INTERNAL
                        if p != 'internal/sharedpaths/')
        with patch.object(plan, 'MACOS_SENSITIVE_INTERNAL', without):
            omitted = plan.plan('pull_request', 'false', NEVER,
                                lambda: ['internal/sharedpaths/collect.go'])
            self.assertFalse(omitted[4]['run_macos_race'])

    def test_shared_paths_command_prefix_is_what_selects_macos_race(self):
        without = tuple(p for p in plan.MACOS_RACE_PREFIXES
                        if p != 'cmd/looptender/shared_paths')
        self.assertEqual(len(without), len(plan.MACOS_RACE_PREFIXES) - 1)
        for source in ('cmd/looptender/shared_paths.go', 'cmd/looptender/shared_paths_test.go'):
            with self.subTest(source=source):
                selected = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                self.assertTrue(selected[4]['run_macos_race'])
                with patch.object(plan, 'MACOS_RACE_PREFIXES', without):
                    omitted = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                    self.assertFalse(omitted[4]['run_macos_race'])

    def test_admission_portable_changes_select_native_platform_jobs(self):
        for source in ('internal/lock/admission/admission.go',
                       'internal/lock/admission/admission_test.go',
                       'internal/lock/admission/process_test.go'):
            with self.subTest(source=source):
                ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                self.assertTrue(ready[4]['run_macos_race'])
                self.assertTrue(ready[4]['run_windows'])
                self.assertTrue(ready[4]['run_race'])

    def test_ready_memory_setup_reference_paths_select_native_subset(self):
        for stem in ('memory_setup_inventory', 'memory_setup_references'):
            for suffix in ('.go', '_test.go'):
                source = 'cmd/looptender/' + stem + suffix
                with self.subTest(source=source):
                    ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                    self.assertTrue(ready[4]['run_macos_race'])
                    self.assertTrue(ready[4]['run_race'])
                    self.assertTrue(ready[4]['run_windows'])
                    draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                    self.assertFalse(draft[4]['run_macos_race'])
                    self.assertFalse(draft[4]['run_race'])
                    self.assertFalse(draft[4]['run_windows'])

    def test_ready_memory_reference_paths_select_native_subset(self):
        for stem in ('memory_references', 'memory_references_directory', 'memory_references_service'):
            for suffix in ('.go', '_test.go'):
                source = 'cmd/looptender/' + stem + suffix
                with self.subTest(source=source):
                    ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                    self.assertTrue(ready[4]['run_macos_race'])
                    self.assertTrue(ready[4]['run_race'])
                    self.assertTrue(ready[4]['run_windows'])
                    draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                    self.assertFalse(draft[4]['run_macos_race'])
                    self.assertFalse(draft[4]['run_race'])
                    self.assertFalse(draft[4]['run_windows'])

    def test_ready_memory_init_paths_select_native_subset(self):
        for source in ('cmd/looptender/init.go', 'cmd/looptender/init_sessionpipe.go',
                       'cmd/looptender/init_report.go', 'cmd/looptender/init_memory_create.go',
                       'cmd/looptender/init_memory_create_test.go', 'internal/prompt/policy.go',
                       'internal/prompt/policy_create_test.go', 'internal/control/goal.go',
                       'internal/control/goal_create_test.go', 'internal/snapshot/create_scope.go',
                       'internal/lock/lock.go'):
            with self.subTest(source=source):
                ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                self.assertTrue(ready[4]['run_macos_race'])
                self.assertTrue(ready[4]['run_race'])
                self.assertTrue(ready[4]['run_windows'])
                draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                self.assertFalse(draft[4]['run_macos_race'])
                self.assertFalse(draft[4]['run_race'])
                self.assertFalse(draft[4]['run_windows'])

    def test_ready_memory_reader_paths_select_native_subset(self):
        for source in ('cmd/looptender/memory.go', 'cmd/looptender/memory_test.go',
                       'cmd/looptender/memory_config.go', 'cmd/looptender/memory_config_test.go',
                       'internal/config/memory.go', 'internal/config/memory_test.go'):
            with self.subTest(source=source):
                ready = plan.plan('pull_request', 'false', NEVER, lambda: [source])
                self.assertTrue(ready[4]['run_macos_race'])
                self.assertTrue(ready[4]['run_race'])
                self.assertTrue(ready[4]['run_windows'])
                draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                self.assertFalse(draft[4]['run_macos_race'])
                self.assertFalse(draft[4]['run_race'])
                self.assertFalse(draft[4]['run_windows'])

    def test_draft_pull_request_skips_macos_unless_macos_menu_changed(self):
        for files in (['cmd/looptender/main.go'], ['integrationsmacos/x.swift'], ['notintegrations/macos/x.swift']):
            with self.subTest(files=files):
                got = plan.plan('pull_request', 'true', NEVER, lambda: files)
                self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.UBUNTU_ONLY))
                self.assertEqual(got[4]['run_race'], False)

    def test_docs_only_pr_skips_race_windows_plugin_and_macos_on_draft_and_ready(self):
        for draft in ('true', 'false'):
            for files in (['docs/testing.md', 'README.md'], ['changelog.d/fix.md'], ['LICENSES/MIT.txt']):
                with self.subTest(draft=draft, files=files):
                    got = plan.plan('pull_request', draft, NEVER, lambda: files)
                    self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.UBUNTU_ONLY))
                    self.assertEqual(got[4]['scope'], 'docs')
                    self.assertFalse(got[4]['run_race'])
                    self.assertTrue(got[4]['run_checks'])
                    self.assertFalse(got[4]['run_bb_plugin'])
                    self.assertFalse(got[4]['run_windows'])

    def test_bb_plugin_only_pr_runs_only_bb_plugin_job(self):
        got = plan.plan('pull_request', 'false', NEVER, lambda: ['integrations/bb-plugin-keepgoing/src/index.ts', 'docs/testing.md'])
        self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.UBUNTU_ONLY))
        self.assertEqual(got[4]['scope'], 'bb-plugin')
        self.assertTrue(got[4]['run_bb_plugin'])
        self.assertFalse(got[4]['run_checks'])
        self.assertFalse(got[4]['run_race'])
        self.assertFalse(got[4]['run_windows'])

    def test_dockui_only_pr_skips_race_windows_and_macos(self):
        got = plan.plan('pull_request', 'false', NEVER, lambda: ['cmd/looptender/dockui/dock.js', 'docs/dock.md'])
        self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.UBUNTU_ONLY))
        self.assertEqual(got[4]['scope'], 'dockui')
        self.assertTrue(got[4]['run_bb_plugin'])
        self.assertTrue(got[4]['run_checks'])
        self.assertFalse(got[4]['run_race'])
        self.assertFalse(got[4]['run_windows'])

    def test_the_windows_dock_page_selects_only_the_windows_job_with_the_dock_tests(self):
        off = ('run_race', 'run_windows', 'run_swift', 'run_smoke', 'run_macos_race')
        for draft in ('true', 'false'):
            for name in ('index.html', 'dock.js', 'routes-help.html'):
                for others in ([], ['docs/dock.md'], ['cmd/looptender/dockui/dock.css', 'cmd/looptender/dockui/expired.js']):
                    files = [*others, 'cmd/looptender/dockui/' + name]
                    with self.subTest(draft=draft, files=files):
                        got = plan.plan('pull_request', draft, NEVER, lambda: files)
                        self.assertEqual((got[3], got[4]['scope']), (plan.UBUNTU_ONLY, 'dockui'))
                        self.assertTrue(got[4]['run_windows_dock'])
                        self.assertEqual([flag for flag in off if got[4][flag]], [])
                        self.assertIn('the Windows job with the dock tests', got[2])
                        with patch.object(plan, 'WINDOWS_DOCK_PAGE_FILES', ()):
                            self.assertFalse(plan.plan('pull_request', draft, NEVER, lambda: files)[4]['run_windows_dock'])

    def test_styles_and_the_expired_page_select_no_windows_job(self):
        for draft in ('true', 'false'):
            for files in (['cmd/looptender/dockui/dock.css'], ['cmd/looptender/dockui/expired.js', 'docs/dock.md']):
                with self.subTest(draft=draft, files=files):
                    got = plan.plan('pull_request', draft, NEVER, lambda: files)
                    self.assertEqual((got[3], got[4]['scope']), (plan.UBUNTU_ONLY, 'dockui'))
                    self.assertTrue(got[4]['run_checks'])
                    self.assertFalse(got[4]['run_windows_dock'] or got[4]['run_windows'])

    def test_the_dock_page_beside_other_files_still_selects_its_windows_job(self):
        page = 'cmd/looptender/dockui/dock.js'
        for draft in ('true', 'false'):
            for other in ('cmd/looptender/router_processes_unix.go', 'integrations/macos/Package.swift', 'integrations/bb-plugin-keepgoing/src/index.ts'):
                with self.subTest(draft=draft, other=other):
                    got = plan.plan('pull_request', draft, NEVER, lambda: [page, other])
                    self.assertEqual((got[4]['run_windows'], got[4]['run_windows_dock']), (False, draft == 'false'))
                    self.assertFalse(plan.plan('pull_request', draft, NEVER, lambda: [other])[4]['run_windows_dock'])

    def test_whatever_selects_every_windows_job_selects_the_dock_one(self):
        for event, files in (('merge_group', []), ('workflow_dispatch', []), ('push', []), ('pull_request', ['cmd/looptender/dock.go']), ('pull_request', [])):
            with self.subTest(event=event, files=files):
                got = plan.plan(event, 'false', NEVER, lambda: files)
                self.assertTrue(got[4]['run_windows'] and got[4]['run_windows_dock'])

    def test_the_windows_dock_page_is_what_only_windows_embeds(self):
        command = Path(__file__).parents[1] / 'cmd/looptender'
        def embedded(name):
            lines = [line for line in (command / name).read_text().splitlines() if line.startswith('//go:embed ')]
            return sorted('cmd/looptender/' + path for line in lines for path in line.split()[1:] if path.startswith('dockui/'))
        self.assertEqual(embedded('dock_page_windows.go'), sorted(plan.WINDOWS_DOCK_PAGE_FILES))
        self.assertEqual(embedded('dock.go'), ['cmd/looptender/dockui/dock.css', 'cmd/looptender/dockui/expired.js'])
        self.assertEqual(sorted(p.name for p in (command / 'dockui').iterdir()), ['dock.css', 'dock.js', 'expired.js', 'index.html', 'routes-help.html'])

    def test_macos_only_pr_skips_race_windows_and_plugin_and_runs_swift_on_macos(self):
        for draft in ('true', 'false'):
            got = plan.plan('pull_request', draft, NEVER, lambda: ['integrations/macos/Sources/KeepgoingMenu/App.swift', 'README.md'])
            self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.FULL))
            self.assertEqual(got[4]['scope'], 'macos-only')
            self.assertTrue(got[4]['run_checks'])
            self.assertTrue(got[4]['run_swift'])
            self.assertFalse(got[4]['run_race'])
            self.assertFalse(got[4]['run_windows'])
            self.assertFalse(got[4]['run_bb_plugin'])

    def test_draft_with_macos_menu_and_go_runs_the_menu_checks_without_race(self):
        got = plan.plan('pull_request', 'true', NEVER, lambda: ['cmd/looptender/main.go', 'integrations/macos/Package.swift'])
        self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.FULL))
        self.assertFalse(got[4]['run_race'])
        self.assertTrue(got[4]['run_swift'])

    def test_standalone_continuity_always_selects_ubuntu_other_checks(self):
        paths = ('tools/continuity/core/project_work.py', 'tools/continuity/core/coordinator_coverage.py',
                 'tools/continuity/projection.py', 'tools/continuity/inspect_projection.py',
                 'tools/continuity/tests/test_projection.py')
        for draft in ('true', 'false'):
            for path in paths:
                with self.subTest(draft=draft, path=path):
                    got = plan.plan('pull_request', draft, NEVER, lambda: [path, 'docs/project-work.md'])
                    self.assertFalse(got[1])
                    self.assertIn('ubuntu-24.04', got[3])
                    self.assertTrue(got[4]['run_checks'])
                    self.assertFalse(got[4]['run_bb_plugin'])

    def test_changes_to_tools_the_plugin_job_tests_select_that_job(self):
        skill_script = 'integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/coordinator.py'
        for draft in ('true', 'false'):
            for files, other_checks in (
                (['tools/coordinator-workflow/test_commands.py'], True),
                (['tools/coordinator-workflow/fake_commands.py', 'docs/testing.md'], True),
                (['tools/coordinator-workflow/fixtures/example.md'], True),
                (['tools/coordinator-workflow/test_commands.py', skill_script], True),
                ([skill_script], False),
                (['tools/continuation-handoff/test_roster.py'], True),
                (['tools/cortex-feedback-workflow/test_workflow.py', 'docs/testing.md'], True),
            ):
                with self.subTest(draft=draft, files=files):
                    got = plan.plan('pull_request', draft, NEVER, lambda: files)
                    self.assertFalse(got[1])
                    self.assertTrue(got[4]['run_bb_plugin'])
                    self.assertEqual(got[4]['run_checks'], other_checks)

    def test_ready_portable_internal_pr_skips_macos_until_merge_queue(self):
        got = plan.plan('pull_request', 'false', NEVER, lambda: ['internal/decide/decide.go'])
        self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.UBUNTU_ONLY))
        self.assertEqual(got[4]['scope'], 'go-no-macos')
        self.assertTrue(got[4]['run_race'])
        self.assertTrue(got[4]['run_windows'])
        self.assertFalse(got[4]['run_bb_plugin'])

    def test_ready_unix_only_pr_skips_windows_but_runs_macos(self):
        got = plan.plan('pull_request', 'false', NEVER, lambda: ['cmd/looptender/router_processes_unix.go'])
        self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.FULL))
        self.assertFalse(got[4]['run_windows'])
        self.assertTrue(got[4]['run_macos_race'])

    def test_ready_testexec_or_darwin_cmd_pr_runs_macos_race(self):
        for changed in ('internal/testexec/testexec.go', 'cmd/looptender/legacy_retire.go', 'cmd/looptender/panel_claude_quota_test.go'):
            with self.subTest(changed=changed):
                got = plan.plan('pull_request', 'false', NEVER, lambda: [changed])
                self.assertEqual(got[3], plan.FULL)
                self.assertTrue(got[4]['run_macos_race'])

    def test_a_draft_gets_a_light_run_and_marking_it_ready_gets_everything(self):
        for source in ('internal/decide/decide.go', 'cmd/looptender/main.go', 'internal/lock/lock.go', 'scripts/ci-plan.py'):
            with self.subTest(source=source):
                draft = plan.plan('pull_request', 'true', NEVER, lambda: [source])
                self.assertTrue(draft[4]['light'])
                self.assertIn('LIGHT RUN', draft[2])
                self.assertEqual([flag for flag in ('run_race', 'run_windows', 'run_windows_dock', 'run_swift', 'run_macos_race') if draft[4][flag]], [])
                self.assertTrue(draft[4]['run_checks'] and draft[4]['run_smoke'])
                self.assertEqual(draft[3], plan.UBUNTU_ONLY)
                ready = plan.plan('pull_request', 'false', NEVER, lambda: [source], action='ready_for_review', passed_pull_request=NEVER)
                self.assertFalse(ready[1] or ready[4]['light'])
                self.assertTrue(ready[4]['run_race'] and ready[4]['run_windows'])

    def test_a_draft_that_runs_what_a_ready_one_would_is_not_light(self):
        for source in ('docs/testing.md', 'integrations/bb-plugin-keepgoing/src/index.ts', 'cmd/looptender/dockui/dock.js', 'integrations/macos/Package.swift'):
            with self.subTest(source=source):
                draft, ready = (plan.plan('pull_request', state, NEVER, lambda: [source]) for state in ('true', 'false'))
                self.assertFalse(draft[4]['light'])
                self.assertEqual((draft[0], draft[3], draft[4]), (ready[0], ready[3], ready[4]))

    def test_only_a_known_draft_is_light(self):
        for event, draft, files in (('pull_request', 'false', ['a.go']), ('pull_request', 'unknown', ['a.go']), ('pull_request', 'true', []),
                                    ('merge_group', 'true', ['a.go']), ('push', 'true', ['a.go']), ('workflow_dispatch', 'true', ['a.go'])):
            with self.subTest(event=event, draft=draft):
                got = plan.plan(event, draft, NEVER, lambda: files)
                self.assertFalse(got[4]['light'])
                self.assertTrue(got[4]['run_race'] and got[4]['run_windows'])

    def test_a_light_run_is_never_the_earlier_pass_that_skips_the_ready_run(self):
        sha = 'b' * 40
        run = {'id': 9, 'run_attempt': 1, 'head_sha': sha, 'event': 'pull_request', 'conclusion': 'success'}
        def jobs(prefix):
            return [{'name': plan.GATE.PLAN, 'conclusion': 'success'}] + [{'name': prefix + name, 'conclusion': 'success'} for name in gate.GATES]
        def ready(listed):
            def read_jobs(repo, number, attempt, names):
                self.assertEqual((repo, number, attempt), ('o/r', 9, 1))
                if isinstance(listed, Exception):
                    raise listed
                return listed
            with patch.dict(os.environ, CI_PLAN_PR_RUNS_JSON=json.dumps({'workflow_runs': [run]})):
                return plan.plan('pull_request', 'false', NEVER, lambda: ['internal/decide/decide.go'], action='ready_for_review',
                                 passed_pull_request=lambda: plan.passed_pull_request('o/r', sha, read_jobs))
        self.assertTrue(ready(jobs(''))[1])
        for name, listed in (('light', jobs('Draft light run - ')), ('one gate', jobs('')[:2]), ('none', []), ('unreadable', ValueError('api down'))):
            with self.subTest(name=name):
                got = ready(listed)
                self.assertFalse(got[1])
                self.assertTrue(got[4]['run_race'] and got[4]['run_windows'])

    def test_ready_for_review_skips_duplicate_when_no_macos_needed_and_sha_passed(self):
        got = plan.plan('pull_request', 'false', NEVER, lambda: ['docs/testing.md'],
                        action='ready_for_review', passed_pull_request=lambda: 888)
        self.assertTrue(got[1])
        self.assertIn('888', got[2])

    def test_ready_for_review_runs_when_macos_is_needed(self):
        got = plan.plan('pull_request', 'false', NEVER, lambda: ['cmd/looptender/main.go'],
                        action='ready_for_review', passed_pull_request=lambda: 888)
        self.assertEqual((got[1], got[3]), (False, plan.FULL))

    def test_pr_whose_files_are_unknown_empty_or_too_many_runs_everything(self):
        def broken():
            raise OSError('api down')
        for files in (broken, lambda: [], lambda: ['a.go'] * plan.FILE_LIST_LIMIT, None):
            with self.subTest(files=files):
                got = plan.plan('pull_request', 'true', NEVER, files)
                self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.FULL))
                self.assertEqual(got[4]['scope'], 'full')

    def test_an_error_body_or_odd_shape_is_doubt_never_a_list_of_names(self):
        import json, os
        for body in ({'message': 'Bad credentials', 'filename': 'integrations/macos/x.swift'}, [{'message': 'Not Found'}],
                     [{'filename': 5}], ['x'], 'text', None, [{}], [[{'filename': 'a'}], {'filename': 'b'}]):
            with self.subTest(body=body):
                os.environ['CI_PLAN_FILES_JSON'] = json.dumps(body)
                try:
                    with self.assertRaises(ValueError):
                        plan.pull_request_files('o/r', 1)
                    got = plan.plan('pull_request', 'true', NEVER, lambda: plan.pull_request_files('o/r', 1))
                    self.assertEqual((got[0], got[3]), (plan.UBUNTU_ONLY, plan.FULL))
                finally:
                    del os.environ['CI_PLAN_FILES_JSON']

    def test_file_list_from_the_api_includes_renames_and_pages(self):
        import json, os
        os.environ['CI_PLAN_FILES_JSON'] = json.dumps([[{'filename': 'a.go'}, {'filename': 'integrations/macos/B.swift', 'previous_filename': 'integrations/macos/A.swift'}], [{'filename': 'c.md'}]])
        try:
            self.assertEqual(plan.pull_request_files('o/r', 1), ['a.go', 'integrations/macos/B.swift', 'integrations/macos/A.swift', 'c.md'])
        finally:
            del os.environ['CI_PLAN_FILES_JSON']

    def test_everything_else_runs_everything(self):
        for event, draft in [('pull_request', ''), ('pull_request', 'unknown'), ('merge_group', ''), ('merge_group', 'true'),
                             ('workflow_dispatch', ''), ('push', '')]:
            with self.subTest(event=event, draft=draft):
                got = plan.plan(event, draft, NEVER, lambda: ['README.md'])
                self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.FULL))
                self.assertTrue(got[4]['run_macos_race'])

    def test_merge_queue_never_skips_or_narrows(self):
        got = plan.plan('merge_group', 'true', lambda: 123, lambda: ['README.md'])
        self.assertEqual((got[0], got[1], got[3]), (plan.UBUNTU_ONLY, False, plan.FULL))
        self.assertEqual(got[4]['scope'], 'full')
        self.assertTrue(got[4]['run_macos_race'])
        self.assertTrue(got[4]['run_swift'])

    def test_push_is_a_duplicate_only_when_the_same_commit_passed_the_queue(self):
        self.assertEqual(plan.plan('push', '', lambda: 77)[:2], (plan.UBUNTU_ONLY, True))
        self.assertEqual(plan.plan('push', '', lambda: None)[:2], (plan.UBUNTU_ONLY, False))

    def test_any_error_on_a_push_runs_everything(self):
        def broken():
            raise OSError('api down')
        self.assertEqual(plan.plan('push', '', broken)[:2], (plan.UBUNTU_ONLY, False))


class MergedCommitTests(unittest.TestCase):
    SHA = 'a' * 40
    RUN = {'id': 5, 'run_attempt': 2, 'head_sha': SHA, 'event': 'merge_group', 'path': '.github/workflows/checks.yml', 'conclusion': 'failure'}

    def push(self, jobs, *runs):
        def read_jobs(repo, run, attempt, names):
            self.assertEqual((repo, attempt, names), ('o/r', 2, gate.GATES))
            if isinstance(jobs, Exception):
                raise jobs
            return jobs
        with patch.dict(os.environ, CI_PLAN_RUNS_JSON=json.dumps({'workflow_runs': list(runs or [self.RUN])})):
            return plan.plan('push', '', lambda: plan.passed_merge_group('o/r', self.SHA, read_jobs))

    def assert_runs_everything(self, got):
        self.assertEqual((got[0], got[1], got[3], got[4]), (plan.UBUNTU_ONLY, False, plan.FULL, plan._flags()))

    def changed(self, name, /, **change):
        jobs = [dict(job) for job in RECORDED['first try passed']['jobs']]
        found = [job for job in jobs if job['name'] == name]
        self.assertEqual(len(found), 1)
        found[0].update(change)
        return jobs

    def test_recorded_queue_runs_with_both_gates_green_are_not_repeated(self):
        for name in ('first try passed', 'second try passed', 'third try passed'):
            for conclusion in ('success', 'failure', None):
                with self.subTest(name=name, conclusion=conclusion):
                    got = self.push(RECORDED[name]['jobs'], {**self.RUN, 'conclusion': conclusion})
                    self.assertTrue(got[1])
                    self.assertIn('run 5', got[2])

    def test_recorded_queue_runs_that_did_not_pass_run_everything(self):
        for name in ('three tries without a runner', 'a job failed', 'second try cancelled part way'):
            for conclusion in ('success', 'failure', 'cancelled'):
                with self.subTest(name=name, conclusion=conclusion):
                    self.assert_runs_everything(self.push(RECORDED[name]['jobs'], {**self.RUN, 'conclusion': conclusion}))

    def test_both_gates_must_be_listed_once_and_green(self):
        jobs = RECORDED['first try passed']['jobs']
        for name in gate.GATES:
            for conclusion in ('failure', 'cancelled', 'skipped', None):
                with self.subTest(name=name, conclusion=conclusion):
                    self.assert_runs_everything(self.push(self.changed(name, conclusion=conclusion)))
            with self.subTest(name=name, listed='never'):
                self.assert_runs_everything(self.push([job for job in jobs if job['name'] != name]))
            with self.subTest(name=name, listed='twice'):
                self.assert_runs_everything(self.push(jobs + [listed(name, 'failure')]))
            with self.subTest(name=name, listed='as a preview'):
                self.assert_runs_everything(self.push(self.changed(name, name='Scope preview - ' + name)))
        self.assert_runs_everything(self.push([]))

    def test_no_unrun_or_failed_job_counts_even_if_the_gates_were_green(self):
        stopped = listed(FIRST, steps=[{'name': 'Set up job'}], runner_id=1)
        passed = {name: listed(name, 'success', steps=[{'name': 'Set up job'}], runner_id=1) for name in (FIRST, SECOND, THIRD)}
        others = [job for job in RECORDED['first try passed']['jobs'] if 'macos-26' not in job['name'] and 'matrix.os' not in job['name']]
        self.assertTrue(self.push(others + [passed[FIRST]])[1])
        self.assertTrue(self.push(others + [listed(FIRST), passed[SECOND]])[1])
        for name, tried in {
                'real failure': [{**passed[FIRST], 'conclusion': 'failure'}],
                'real failure and a later pass': [{**passed[FIRST], 'conclusion': 'failure'}, passed[SECOND]],
                'stopped at its time limit': [stopped],
                'stopped at its time limit and a later pass': [stopped, passed[SECOND]],
                'reported as timed out': [{**stopped, 'conclusion': 'timed_out'}],
                'second try stopped at its time limit': [listed(FIRST), {**stopped, 'name': SECOND}],
                'no runner and no later try': [listed(FIRST)],
                'no runner three times': [listed(FIRST), listed(SECOND), listed(THIRD)],
                'unfinished': [{**stopped, 'status': 'in_progress', 'conclusion': None}],
                'listed twice': [{**passed[FIRST], 'conclusion': 'failure'}, passed[FIRST]]}.items():
            with self.subTest(name=name):
                self.assert_runs_everything(self.push(others + tried))
        for name in ('Plan the run', 'Race partition 1 (ubuntu-24.04)', UBUNTU):
            for change in ({'conclusion': 'failure'}, {'conclusion': 'cancelled'}, {'conclusion': 'cancelled', 'steps': [], 'runner_id': 0}):
                with self.subTest(name=name, change=change):
                    self.assert_runs_everything(self.push(self.changed(name, **change)))
        self.assert_runs_everything(self.push([job for job in others + [passed[FIRST]] if job['name'] != 'Plan the run']))

    def test_a_narrowed_run_runs_everything(self):
        for name in ('BB plugin typecheck', 'Race partition 0 (ubuntu-24.04)', 'Other checks (macos-26)',
                     'Windows access diagnostics (processes)'):
            with self.subTest(name=name):
                self.assert_runs_everything(self.push(self.changed(name, conclusion='skipped')))

    def test_only_a_queue_run_of_checks_on_the_same_commit_counts(self):
        jobs = RECORDED['first try passed']['jobs']
        for change in ({'head_sha': 'b' * 40}, {'event': 'pull_request'}, {'event': 'push'}, {'event': 'workflow_dispatch'},
                       {'path': '.github/workflows/contributions.yml'}, {'path': None}):
            with self.subTest(change=change):
                self.assert_runs_everything(self.push(jobs, {**self.RUN, **change}))
        self.assertTrue(self.push(jobs, {**self.RUN, 'head_sha': 'b' * 40}, self.RUN)[1])

    def test_an_unreadable_answer_runs_everything(self):
        for error in (subprocess.CalledProcessError(1, 'gh'), ValueError('x'), KeyError('jobs'), TypeError('x')):
            with self.subTest(error=error):
                self.assert_runs_everything(self.push(error))
        self.assert_runs_everything(self.push([], {'message': 'Not Found'}))
        without_attempt = {key: value for key, value in self.RUN.items() if key != 'run_attempt'}
        self.assert_runs_everything(self.push(RECORDED['first try passed']['jobs'], without_attempt))

    def test_the_run_is_asked_about_by_commit_and_event_and_never_by_conclusion(self):
        asked = []
        def answer(command, text):
            asked.append(command[-1])
            return json.dumps({'workflow_runs': [self.RUN]} if len(asked) == 1 else [{'jobs': RECORDED['second try passed']['jobs']}])
        with patch.object(plan.subprocess, 'check_output', side_effect=answer):
            self.assertEqual(plan.passed_merge_group('o/r', self.SHA), 5)
        self.assertEqual(asked, [f'repos/o/r/actions/workflows/checks.yml/runs?event=merge_group&head_sha={self.SHA}&per_page=3',
                                 'repos/o/r/actions/runs/5/attempts/2/jobs?per_page=100'])


class OutputTests(unittest.TestCase):
    def test_outputs_go_to_the_github_output_file_and_only_the_reason_to_stdout(self):
        import contextlib, io, os, tempfile
        with tempfile.TemporaryDirectory() as temp:
            out = Path(temp) / 'output'
            env = {'EVENT': 'pull_request', 'DRAFT': 'true', 'GITHUB_OUTPUT': str(out), 'REPO': 'o/r', 'PR': '1',
                   'CI_PLAN_FILES_JSON': '[["main.go"]]'}
            captured = io.StringIO()
            old = dict(os.environ)
            os.environ.update(env)
            try:
                with contextlib.redirect_stdout(captured):
                    plan.main()
            finally:
                os.environ.clear(); os.environ.update(old)
            lines = out.read_text().splitlines()
            self.assertEqual(lines, [
                'os=["ubuntu-24.04"]',
                'checks_os=["ubuntu-24.04"]',
                'duplicate=false',
                'scope=go-no-macos',
                'run_race=false',
                'run_checks=true',
                'run_bb_plugin=false',
                'run_windows=false',
                'run_windows_dock=false',
                'run_swift=false',
                'run_smoke=true',
                'run_macos_race=false',
                'light=true',
            ])
            self.assertNotIn('=', captured.getvalue().split(':')[0])
            self.assertTrue(all('=' in l for l in lines))


def needs(**results):
    plan_out = results.pop('_duplicate', 'false')
    outputs = {'duplicate': plan_out}
    for key in list(results):
        if key.startswith('_run_'):
            outputs[key[1:]] = results.pop(key)
    base = {'plan': {'result': 'success', 'outputs': outputs}}
    base.update({k: {'result': v} for k, v in results.items()})
    return base


class GateTests(unittest.TestCase):
    def test_all_success_passes(self):
        self.assertTrue(gate.verdict(needs(race='success', checks='success'))[0])

    def test_any_failure_cancelled_or_unplanned_skip_fails(self):
        for bad in ('failure', 'cancelled', 'skipped'):
            with self.subTest(bad=bad):
                self.assertFalse(gate.verdict(needs(race='success', checks=bad))[0])

    def test_skipped_is_accepted_for_a_duplicate_or_explicit_plan_skip(self):
        self.assertTrue(gate.verdict(needs(race='skipped', checks='skipped', _duplicate='true'))[0])
        self.assertTrue(gate.verdict(needs(race='skipped', checks='success', _run_race='false'))[0])
        self.assertTrue(gate.verdict(needs(**{'race': 'skipped', 'bb-plugin': 'skipped', 'windows-acl': 'skipped', 'windows-runs': 'skipped', 'windows-processes': 'skipped', 'checks': 'success',
                                              '_run_race': 'false', '_run_bb_plugin': 'false', '_run_windows': 'false', '_run_windows_dock': 'false'}))[0])
        self.assertFalse(gate.verdict(needs(race='skipped', checks='skipped', _run_race='false'))[0])
        self.assertFalse(gate.verdict(needs(race='failure', checks='skipped', _duplicate='true'))[0])

    def test_the_gate_accepts_the_dock_page_plan_and_still_needs_its_windows_job(self):
        def case(dock):
            return needs(**{'windows-acl': dock, 'windows-tasks': 'skipped', 'windows-runs': 'skipped', 'windows-processes': 'skipped',
                            'checks': 'success', '_run_windows': 'false', '_run_windows_dock': 'true'})
        self.assertTrue(gate.verdict(case('success'))[0])
        for bad in ('skipped', 'failure', 'cancelled'):
            with self.subTest(bad=bad):
                self.assertFalse(gate.verdict(case(bad))[0])

    def test_a_failed_or_missing_plan_fails(self):
        self.assertFalse(gate.verdict({'plan': {'result': 'failure'}, 'race': {'result': 'success'}})[0])
        self.assertFalse(gate.verdict({'race': {'result': 'success'}, 'checks': {'result': 'success'}})[0])

    def test_a_gate_that_waits_for_nothing_but_the_plan_fails(self):
        self.assertFalse(gate.verdict(needs())[0])


FIRST, SECOND, THIRD, UBUNTU = (*gate.TRIES.values(), gate.UBUNTU)


def tries(checks, second='skipped', third='skipped', **others):
    return needs(**{'race': 'success', 'checks': checks, 'checks-second': second, 'checks-third': third, **others})


def listed(name, conclusion='cancelled', status='completed', steps=(), runner_id=0):
    return {'name': name, 'status': status, 'conclusion': conclusion, 'steps': list(steps), 'runner_id': runner_id}


ubuntu = listed(UBUNTU, 'success', steps=[{'name': 'x'}], runner_id=7)
NO_RUNNER = [ubuntu, listed(FIRST), listed(SECOND), listed(THIRD)]


class LaterTryGateTests(unittest.TestCase):
    def passes(self, case, jobs=NO_RUNNER, **options):
        return gate.verdict(case, lambda names: jobs, **options)[0]

    def test_no_later_try_and_no_question_when_the_first_passed_or_was_planned_away(self):
        def ask(names):
            raise AssertionError('GitHub must not be asked')
        for case in (tries('success'), tries('skipped', _run_checks='false'), tries('skipped', race='skipped', _duplicate='true')):
            self.assertTrue(gate.verdict(case, ask)[0])

    def test_a_later_try_that_passed_replaces_one_that_got_no_runner(self):
        self.assertTrue(self.passes(tries('abandoned', 'success')))
        self.assertTrue(self.passes(tries('abandoned', 'abandoned', 'success')))

    def test_no_unrun_or_failed_check_ever_passes(self):
        for name, case in {
                'no runner and no other try': tries('abandoned'),
                'real failure first': tries('failure'),
                'real failure first and a later try passed': tries('failure', 'success'),
                'stopped at its time limit': tries('cancelled'),
                'stopped at its time limit and a later try passed': tries('cancelled', 'success'),
                'real failure on the second try': tries('abandoned', 'failure'),
                'real failure on the second try and a third passed': tries('abandoned', 'failure', 'success'),
                'second try stopped at its time limit': tries('abandoned', 'cancelled'),
                'real failure on the third try': tries('abandoned', 'abandoned', 'failure'),
                'third try skipped': tries('abandoned', 'abandoned', 'skipped'),
                'no runner three times': tries('abandoned', 'abandoned', 'abandoned'),
                'another job failed': tries('abandoned', 'success', race='failure'),
                'another job got no runner': tries('success', race='abandoned')}.items():
            with self.subTest(name=name):
                self.assertFalse(self.passes(case))

    def test_the_job_list_must_show_that_the_abandoned_job_never_started(self):
        case = tries('abandoned', 'success')
        for name, jobs in {
                'it had steps': [ubuntu, listed(FIRST, steps=[{'name': 'Set up job'}])],
                'it had a runner': [ubuntu, listed(FIRST, runner_id=9)],
                'its runner is not stated': [ubuntu, listed(FIRST, runner_id=None)],
                'it failed': [ubuntu, listed(FIRST, 'failure')],
                'it is unfinished': [ubuntu, listed(FIRST, None, 'queued')],
                'it is missing': [ubuntu],
                'it is listed twice': [ubuntu, listed(FIRST), listed(FIRST)],
                'Ubuntu failed': [listed(UBUNTU, 'failure', steps=[{}], runner_id=7), listed(FIRST)],
                'Ubuntu is missing': [listed(FIRST)]}.items():
            with self.subTest(name=name):
                self.assertFalse(self.passes(case, jobs))
        self.assertFalse(self.passes(tries('abandoned', 'abandoned', 'success'),
                                     [ubuntu, listed(FIRST), listed(SECOND, steps=[{}], runner_id=9)]))

    def test_an_unreadable_job_list_fails_and_says_so(self):
        def broken(names):
            raise ValueError('x')
        ok, lines = gate.verdict(tries('abandoned', 'success'), broken)
        self.assertFalse(ok)
        self.assertIn('could not be read', lines[-1])

    def test_a_preview_asks_about_its_own_names(self):
        jobs = [{**job, 'name': 'Scope preview - ' + job['name']} for job in NO_RUNNER]
        self.assertTrue(self.passes(tries('abandoned', 'success'), jobs, prefix='Scope preview - '))
        self.assertFalse(self.passes(tries('abandoned', 'success'), jobs))

    def test_a_lagging_or_failing_answer_is_read_again(self):
        import json, os
        from unittest import mock
        env = {'GITHUB_RUN_ID': '1', 'GITHUB_RUN_ATTEMPT': '1', 'GITHUB_REPOSITORY': 'o/r'}
        answers = ['not json', json.dumps([{'jobs': [listed(FIRST, None, 'queued')]}]), json.dumps([{'jobs': [listed(FIRST)]}])]
        pauses = []
        with mock.patch.dict(os.environ, env), mock.patch.object(gate.subprocess, 'check_output', side_effect=answers):
            self.assertEqual(gate.read_run_jobs([FIRST], pauses.append), [listed(FIRST)])
        self.assertEqual(len(pauses), 2)
        with mock.patch.dict(os.environ, env), mock.patch.object(gate.subprocess, 'check_output', return_value='[1]'), self.assertRaises(TypeError):
            gate.read_run_jobs([FIRST], pauses.append)


if __name__ == '__main__':
    unittest.main()
