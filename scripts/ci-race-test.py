"""Provider-free regressions for selection, execution evidence and failure paths."""
import importlib.util
import contextlib
import io
import json
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('ci_race', Path(__file__).with_name('ci-race.py'))
race = importlib.util.module_from_spec(spec)
spec.loader.exec_module(race)


class PartitionTests(unittest.TestCase):
    def test_new_tests_examples_and_fuzz_seeds_exactly_once(self):
        names = ['TestNew', 'TestNewest', 'Example', 'ExampleOutput', 'FuzzSeeds', 'TestDockHiddenTabReadsNothingG1']
        listed = race.inventory('\n'.join(names + ['BenchmarkCost']))
        groups = race.partition(listed)
        self.assertEqual(len(groups), race.PARTITIONS)
        self.assertCountEqual([n for g in groups for n in g], names)
        for name in names:
            self.assertEqual(sum(name in g for g in groups), 1)

    def test_every_count_and_weight_covers_each_test_exactly_once(self):
        names = [f'Test{i}' for i in range(200)]
        for count in (1, 2, 3, 5, 8):
            for weights in [(0.25, {}), (0.25, {'Test3': 99.0, 'Test4': 0.0, 'Gone': 5.0}), (1.0, {n: 1.0 for n in names})]:
                with self.subTest(count=count):
                    groups = race.partition(names, count, weights)
                    self.assertEqual(len(groups), count)
                    self.assertEqual(sorted(n for g in groups for n in g), sorted(names))
                    self.assertEqual(groups, race.partition(list(reversed(names)), count, weights))

    def test_real_weights_balance_the_partitions(self):
        default, known = race.load_weights()
        self.assertGreater(len(known), 50)
        names = list(known) + [f'TestOther{i}' for i in range(1000)]
        groups = race.partition(names)
        loads = [sum(known.get(n, default) for n in g) for g in groups]
        self.assertLess(max(loads) - min(loads), max(known.values()))

    def test_every_package_but_the_command_package_runs_in_exactly_one_leg(self):
        packages = [race.MODULE + n for n in ['internal/incident', 'internal/supervise', 'internal/new', 'internal/other']]
        for loads in ([0] * race.PARTITIONS, [500, 0, 10] + [20] * (race.PARTITIONS - 3)):
            groups = race.package_groups(packages, loads)
            self.assertEqual(sorted(p for g in groups for p in g), sorted(packages))
        self.assertTrue(all(len(g) <= 2 for g in race.package_groups(packages, [0] * race.PARTITIONS)))
        real = race.package_groups([race.MODULE + n for n in json.loads(race.WEIGHTS_FILE.read_text())['packages']], [330] * race.PARTITIONS)
        self.assertTrue(all(real), 'each leg should get a heavy package')

    def test_the_split_packages_run_test_by_test_and_in_no_package_leg(self):
        scenario, supervise = (race.MODULE + n for n in ('internal/scenario', 'internal/supervise'))
        self.assertEqual(race.SPLIT, (scenario, supervise))
        for package in race.SPLIT:
            with self.subTest(package=package):
                source = Path(__file__).resolve().parents[1] / package.removeprefix(race.MODULE)
                names = sorted({m for f in source.glob('*_test.go')
                                for m in re.findall(r'^func (Test\w+)\(\w+ \*testing\.T\)', f.read_text(), re.M)})
                self.assertGreater(len(names), 30)
                default, known = race.load_split_weights(package)
                self.assertGreater(len(known), 10)
                groups = race.partition(names, weights=(default, known))
                self.assertEqual(sorted(n for g in groups for n in g), names)
                loads = [sum(known.get(n, default) for n in g) for g in groups]
                self.assertLess(max(loads) - min(loads), max(known.values()))
        packages = [race.COMMAND, *race.SPLIT, race.MODULE + 'internal/other']
        with mock.patch.object(race.subprocess, 'check_output', return_value='\n'.join(packages)), \
                mock.patch.object(race, 'Job') as job, mock.patch.object(race, 'run_guarded'), \
                mock.patch.object(race, 'summary'), tempfile.TemporaryDirectory() as temp:
            for index in range(race.PARTITIONS):
                race.run_packages(Path(temp), Path(temp), index, [0] * race.PARTITIONS)
            ran = [p for call in job.call_args_list for p in call.args[0][3:]]
        self.assertEqual(ran, [race.MODULE + 'internal/other'])
        with mock.patch.object(race.subprocess, 'check_output', return_value=race.COMMAND), \
                tempfile.TemporaryDirectory() as temp, self.assertRaisesRegex(ValueError, 'internal/scenario'):
            race.run_packages(Path(temp), Path(temp), 0, [0] * race.PARTITIONS)

    def test_weights_reads_command_and_scenario_logs_apart(self):
        def log(path, tests):
            path.write_text(''.join(json.dumps({'Action': 'pass', 'Test': n, 'Elapsed': e}) + '\n'
                                    for n, e in tests.items()))
        with tempfile.TemporaryDirectory() as temp:
            command, scenario = Path(temp) / 'command-0.jsonl', Path(temp) / 'internal-scenario-2.jsonl'
            log(command, {'TestCommandSlow': 9.0, 'TestQuick': 0.1})
            log(scenario, {'TestScenarioSlow': 30.0, 'TestQuick': 3.0})
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                race.weights([str(command), str(scenario)])
            data = json.loads(out.getvalue())
            self.assertEqual(data['tests'], {'TestCommandSlow': 9.0})
            self.assertEqual(data['split']['internal/scenario'], {'TestQuick': 3.0, 'TestScenarioSlow': 30.0})
            other = Path(temp) / 'packages-0.log'
            other.write_text('')
            with self.assertRaises(ValueError):
                race.weights([str(other)])

    def test_time_spent_in_parallel_subtests_counts_toward_their_test(self):
        events = [('run', 'TestCases', None), ('run', 'TestCases/setup', None), ('pass', 'TestCases/setup', 1.0),
                  ('run', 'TestCases/a', None), ('pause', 'TestCases/a', None),
                  ('run', 'TestCases/b', None), ('pause', 'TestCases/b', None),
                  ('cont', 'TestCases/a', None), ('run', 'TestCases/a/deep', None), ('pause', 'TestCases/a/deep', None),
                  ('cont', 'TestCases/b', None), ('pass', 'TestCases/a/deep', 4.0),
                  ('pass', 'TestCases/a', 20.0), ('pass', 'TestCases/b', 30.0), ('pass', 'TestCases', 1.5)]
        with tempfile.TemporaryDirectory() as temp:
            log = Path(temp) / 'internal-scenario-0.jsonl'
            log.write_text(''.join(json.dumps({'Action': a, 'Test': n, **({} if e is None else {'Elapsed': e})}) + '\n'
                                   for a, n, e in events))
            self.assertEqual(race.timings(log)[0], {'TestCases': 55.5})
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                race.weights([str(log)])
            self.assertEqual(json.loads(out.getvalue())['split']['internal/scenario'], {'TestCases': 55.5})
            self.assertIn('slowest finished: TestCases 55.5s', race.describe(log, 0, 4, 300, 60))

    def test_weights_refuses_a_log_that_failed_or_was_cut_short(self):
        passed = [{'Time': '2026-12-23T00:00:00Z', 'Action': 'run', 'Test': 'TestA'},
                  {'Time': '2026-12-23T00:00:09Z', 'Action': 'pass', 'Test': 'TestA', 'Elapsed': 9.0}]
        cases = {'failed': passed + [{'Time': '2026-12-23T00:00:10Z', 'Action': 'fail', 'Test': 'TestB', 'Elapsed': 1.0}],
                 'cut short': passed + [{'Time': '2026-12-23T00:00:09Z', 'Action': 'run', 'Test': 'TestB'}],
                 'empty': []}
        with tempfile.TemporaryDirectory() as temp:
            log = Path(temp) / 'command-0.jsonl'
            log.write_text('\n'.join(map(json.dumps, passed)))
            with contextlib.redirect_stdout(io.StringIO()):
                race.weights([str(log)])
            for name, events in cases.items():
                log.write_text('\n'.join(map(json.dumps, events)))
                with self.subTest(name), contextlib.redirect_stdout(io.StringIO()), \
                        self.assertRaisesRegex(ValueError, 'not a complete passing log'):
                    race.weights([str(log)])

    def test_the_command_is_compiled_without_race_before_the_budget_starts(self):
        steps, clock = [], [1000.0]

        def run(argv, **kwargs):
            steps.append(argv)
            clock[0] += 50

        def job(argv, cwd, log, names=None):
            steps.append('tests')
            log.write_text('')
            return mock.Mock(names=names)

        deadlines = []
        with tempfile.TemporaryDirectory() as temp, \
                mock.patch.object(race, 'output_dir', return_value=Path(temp)), \
                mock.patch.object(race.subprocess, 'run', side_effect=run), \
                mock.patch.object(race.subprocess, 'check_output', return_value='\n'.join(f'Test{i}' for i in range(race.PARTITIONS))), \
                mock.patch.object(race, 'Job', side_effect=job), mock.patch.object(race, 'summary'), \
                mock.patch.object(race, 'run_guarded', side_effect=lambda jobs, wait: wait()), \
                mock.patch.object(race, 'wait_jobs', side_effect=lambda jobs, deadline, overrun: deadlines.append(deadline)), \
                mock.patch.object(race, 'run_split_partition', return_value=[0] * race.PARTITIONS), \
                mock.patch.object(race, 'run_packages'), \
                mock.patch.object(race.time, 'monotonic', side_effect=lambda: clock[0]), \
                contextlib.redirect_stdout(io.StringIO()):
            race.run_command_partition(0)
        self.assertEqual(steps[-1], 'tests')
        builds = [argv for argv in steps[:-1] if argv[:2] == ['go', 'build']]
        self.assertEqual([tuple(argv[2:argv.index('-o')]) for argv in builds], list(race.COMMAND_BUILDS))
        self.assertTrue(all('-race' not in argv for argv in builds))
        self.assertEqual(deadlines, [1000.0 + 50 * len(steps[:-1]) + race.BUDGET])

    def test_every_way_the_command_tests_build_the_command_is_compiled_beforehand(self):
        source = Path(__file__).resolve().parents[1] / 'cmd/looptender'
        found = set()
        for path in source.glob('*_test.go'):
            for call in re.findall(r'exec\.Command(?:Context)?\([^\n]*"build", ([^\n]*)"-o"', path.read_text()):
                found.add(tuple(re.findall(r'"(-(?!ldflags)[a-z]+(?:=\w+)?)"', call)))
        self.assertEqual(found, set(race.COMMAND_BUILDS))

    def test_a_split_share_stops_at_the_budget_its_message_names(self):
        seen = {}

        def wait(jobs, deadline, overrun):
            seen['deadline'] = deadline
            seen['argv'] = race.Job.call_args.args[0]
            race.Job.call_args.args[2].write_text('')
            seen['message'] = overrun()

        names = [f'TestScenario{i}' for i in range(race.PARTITIONS)]
        with tempfile.TemporaryDirectory() as temp, \
                mock.patch.object(race.subprocess, 'run'), \
                mock.patch.object(race.subprocess, 'check_output', return_value='\n'.join(names)), \
                mock.patch.object(race, 'Job'), mock.patch.object(race, 'summary'), \
                mock.patch.object(race, 'run_guarded', side_effect=lambda jobs, w: w()), \
                mock.patch.object(race, 'wait_jobs', side_effect=wait), \
                mock.patch.object(race.time, 'monotonic', return_value=1000.0):
            race.run_split_partition(Path(temp), Path(temp), 0, race.SPLIT[0], temp)
        self.assertEqual(seen['deadline'], 1000.0 + race.SPLIT_BUDGET)
        self.assertIn(f'of its {race.SPLIT_BUDGET}s budget', seen['message'])
        self.assertIn(f'-test.timeout={race.SPLIT_BUDGET + 30}s', seen['argv'])

    def test_a_split_overrun_names_the_package(self):
        with tempfile.TemporaryDirectory() as temp:
            log = Path(temp) / 'internal-scenario-0.jsonl'
            log.write_text(json.dumps({'Time': '2026-11-22T10:00:00Z', 'Action': 'run', 'Test': 'TestScenarioStuck'}) + '\n')
            text = race.describe(log, 0, 3, 600, 601, '2026-11-22T10:10:01Z', 'internal/scenario')
        self.assertTrue(text.startswith('internal/scenario partition 1 of 3: 601s of its 600s budget'))
        self.assertIn('still running: TestScenarioStuck (601s so far)', text)
        self.assertLessEqual(race.BUDGET + race.SPLIT_BUDGET, 15 * 60)

    def test_the_early_guard_tests_are_not_all_in_one_partition(self):
        guards = ['TestDockHiddenTabReadsNothingG1', 'TestDockReadsTimeOutG2', 'TestDockQuotaOnlyReadsAfterExplicitReview']
        default, known = race.load_weights()
        source = Path(__file__).resolve().parents[1] / 'cmd/looptender'
        names = sorted({m for f in source.glob('*_test.go')
                        for m in re.findall(r'^func (Test\w+)\(\w+ \*testing\.T\)', f.read_text(), re.M)})
        self.assertTrue(set(guards) <= set(names))
        groups = race.partition(names)
        self.assertGreater(len({i for i, g in enumerate(groups) for n in guards if n in g}), 1)

    def test_workflow_matrix_runs_every_partition(self):
        text = (Path(__file__).resolve().parents[1] / '.github/workflows/checks.yml').read_text()
        job = re.search(r'^  race:\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)[1]
        listed = re.search(r'^        part: \[([0-9, ]+)\]$', job, re.M)[1]
        self.assertEqual([int(i) for i in listed.split(',')], list(range(race.PARTITIONS)))

    def test_overrun_names_the_partition_its_slowest_and_its_unfinished_tests(self):
        events = [
            {'Time': '2026-11-22T10:00:00.1Z', 'Action': 'run', 'Test': 'TestFast'},
            {'Time': '2026-11-22T10:00:01.1Z', 'Action': 'pass', 'Test': 'TestFast', 'Elapsed': 1.0},
            {'Time': '2026-11-22T10:00:01.2Z', 'Action': 'run', 'Test': 'TestSlow'},
            {'Time': '2026-11-22T10:00:21.2Z', 'Action': 'pass', 'Test': 'TestSlow', 'Elapsed': 20.0},
            {'Time': '2026-11-22T10:00:21.3Z', 'Action': 'run', 'Test': 'TestStuck'},
            {'Time': '2026-11-22T10:00:51.3Z', 'Action': 'output', 'Test': 'TestStuck'},
        ]
        with tempfile.TemporaryDirectory() as temp:
            log = Path(temp) / 'command-1.jsonl'
            log.write_text(''.join(json.dumps(e) + '\n' for e in events) + '{"Time": cut off')
            text = race.describe(log, 1, 3, 600, 630)
            later = race.describe(log, 1, 3, 600, 630, '2026-11-22T10:10:21.3Z')
        self.assertIn('partition 2 of 3', text)
        self.assertIn('630s of its 600s budget', text)
        self.assertIn('still running: TestStuck (30s so far)', text)
        self.assertIn('slowest finished: TestSlow 20.0s, TestFast 1.0s', text)
        self.assertIn('still running: TestStuck (600s so far)', later)

    def test_deadline_message_comes_from_the_partition_not_a_generic_string(self):
        with tempfile.TemporaryDirectory() as temp:
            job = race.Job([sys.executable, '-u', '-c', 'import time; time.sleep(30)'],
                           temp, Path(temp) / 'slow.log', ['TestSlow'])
            try:
                with self.assertRaisesRegex(TimeoutError, 'partition 9 of 9'):
                    race.wait_jobs([job], time.monotonic() + 0.3, lambda: 'command partition 9 of 9 over')
            finally:
                job.stop()

    def test_missing_duplicate_empty_and_unrecognized_inventory_refused(self):
        for output in ['', 'TestA\nTestA', 'TestA\nFAIL', 'TestA\nwarning: partial list']:
            with self.subTest(output=output), self.assertRaises(ValueError):
                race.inventory(output)
        with self.assertRaises(ValueError):
            race.partition([])
        for groups in [[['TestA']], [['TestA'], ['TestA', 'TestB']], [['TestA', 'TestB'], []]]:
            with self.subTest(groups=groups), self.assertRaises(ValueError):
                race.validate_partition(['TestA', 'TestB'], groups)

    def test_execution_checks_both_start_and_completion_with_no_extra_tests(self):
        with tempfile.TemporaryDirectory() as temp:
            log = Path(temp) / 'execution.jsonl'
            valid = [{'Action': a, 'Test': n} for n in ['TestA', 'Example', 'FuzzSeed']
                     for a in ['run', 'pass']]
            valid += [{'Action': 'run', 'Test': 'FuzzSeed/seed#0'}]
            def write(events):
                log.write_text(''.join(json.dumps(e) + '\n' for e in events))
            write(valid)
            race.verify_execution(log, ['TestA', 'Example', 'FuzzSeed'])
            for events in [valid[1:], valid[:-2], valid + valid[:2],
                           valid + [{'Action': 'run', 'Test': 'TestExtra'}]]:
                write(events)
                with self.assertRaises(ValueError):
                    race.verify_execution(log, ['TestA', 'Example', 'FuzzSeed'])

    def test_failure_and_signal_are_not_hidden_by_successful_sibling(self):
        for program in ['import sys; print("fixture failure", flush=True); sys.exit(7)',
                        'import os, signal; os.kill(os.getpid(), signal.SIGTERM)']:
            with self.subTest(program=program), tempfile.TemporaryDirectory() as temp:
                jobs = [race.Job([sys.executable, '-c', code], temp, Path(temp) / str(i))
                        for i, code in enumerate([program, 'print("sibling passed")'])]
                try:
                    with self.assertRaises(RuntimeError):
                        race.wait_jobs(jobs, time.monotonic() + 5)
                    self.assertIn('sibling passed', jobs[1].log.read_text())
                finally:
                    for job in jobs:
                        job.stop()

    def test_shared_deadline_stops_owned_process_and_keeps_log(self):
        with tempfile.TemporaryDirectory() as temp:
            job = race.Job([sys.executable, '-u', '-c',
                            'import time; print("fixture started"); time.sleep(30)'],
                           temp, Path(temp) / 'slow.log', ['TestSlow'])
            try:
                with self.assertRaises(TimeoutError):
                    race.wait_jobs([job], time.monotonic() + 0.3)
            finally:
                job.stop()
            self.assertIsNotNone(job.process.poll())
            self.assertIn('fixture started', job.log.read_text())

    def test_cleanup_escalates_for_descendant_even_after_leader_exit(self):
        for parent_waits in [True, False]:
            with self.subTest(parent_waits=parent_waits), tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                child = ("import signal,time; from pathlib import Path; "
                         "signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                         "Path('ready').touch(); time.sleep(1); Path('survived').touch()")
                parent = ("import subprocess,sys,time; from pathlib import Path; "
                          f"subprocess.Popen([sys.executable, '-c', {child!r}]); "
                          "\nwhile not Path('ready').exists(): time.sleep(.01)\n" +
                          ("time.sleep(30)" if parent_waits else "sys.exit(0)"))
                job = race.Job([sys.executable, '-c', parent], root, root / 'tree.log')
                try:
                    deadline = time.monotonic() + 5
                    while not (root / 'ready').exists() and time.monotonic() < deadline:
                        time.sleep(.01)
                    self.assertTrue((root / 'ready').exists())
                    if not parent_waits:
                        self.assertEqual(job.process.wait(timeout=5), 0)
                    job.stop(grace=.1)
                    time.sleep(1.1)
                    self.assertFalse((root / 'survived').exists())
                    self.assertIsNotNone(job.process.poll())
                    job.stop()
                finally:
                    job.stop(grace=.1)

    def test_repeated_cancellation_is_deferred_until_group_cleanup(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            code = ("import signal,time; from pathlib import Path; "
                    "signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                    "Path('ready').touch(); time.sleep(1); Path('survived').touch()")
            job = race.Job([sys.executable, '-c', code], root, root / 'signal.log')
            def interrupted(signum, frame):
                raise InterruptedError('second cancellation')
            previous = signal.signal(signal.SIGTERM, interrupted)
            sleep = time.sleep
            injected = False
            def cancel_during_grace(seconds):
                nonlocal injected
                if not injected:
                    injected = True
                    signal.raise_signal(signal.SIGTERM)
                sleep(seconds)
            try:
                deadline = time.monotonic() + 5
                while not (root / 'ready').exists() and time.monotonic() < deadline:
                    sleep(.01)
                self.assertTrue((root / 'ready').exists())
                with mock.patch.object(race.time, 'sleep', cancel_during_grace):
                    with self.assertRaises(InterruptedError):
                        job.stop(grace=.1)
                self.assertTrue(job.stopped)
                self.assertIsNotNone(job.process.poll())
                sleep(1.1)
                self.assertFalse((root / 'survived').exists())
                job.stop(grace=.1)
            finally:
                signal.signal(signal.SIGTERM, previous)
                job.stop(grace=.1)

    def test_cleanup_failure_and_repeat_signal_do_not_hide_siblings_or_logs(self):
        with tempfile.TemporaryDirectory() as temp:
            jobs = []
            for i in range(2):
                log = Path(temp) / f'{i}.log'
                log.write_text(f'fictional log {i}')
                jobs.append(mock.Mock(log=log))
            def interrupted(signum, frame):
                raise InterruptedError('repeat cancellation')
            previous = signal.signal(signal.SIGTERM, interrupted)
            def failing_stop():
                signal.raise_signal(signal.SIGTERM)
                raise OSError('fictional cleanup failure')
            jobs[0].stop.side_effect = failing_stop
            output = io.StringIO()
            try:
                with contextlib.redirect_stdout(output), self.assertRaisesRegex(RuntimeError, 'cleanup failure'):
                    race.cleanup_jobs(jobs)
                jobs[1].stop.assert_called_once()
                self.assertIn('fictional log 0', output.getvalue())
                self.assertIn('fictional log 1', output.getvalue())
                self.assertIs(signal.getsignal(signal.SIGTERM), interrupted)
            finally:
                signal.signal(signal.SIGTERM, previous)

    def test_native_go_examples_fuzz_and_test2json_failure(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / 'go.mod').write_text('module example.com/partitionfixture\n\ngo 1.24\n')
            (root / 'fixture_test.go').write_text('''package fixture
import ("fmt"; "os"; "testing")
func TestNew(t *testing.T) { if os.Getenv("CI_FIXTURE_FAIL") == "1" { t.Fatal("fictional failure") } }
func Example() { fmt.Println("fictional"); // Output: fictional
}
func FuzzSeed(f *testing.F) { f.Add("fictional"); f.Fuzz(func(t *testing.T, s string) {}) }
func BenchmarkCost(b *testing.B) { b.Fatal("benchmarks must not run") }
''')
            binary = str(root / 'fixture.test')
            subprocess.run(['go', 'test', '-race', '-c', '-o', binary], cwd=root, check=True)
            names = race.inventory(subprocess.check_output([binary, '-test.list=.'], text=True))
            self.assertCountEqual(names, ['TestNew', 'Example', 'FuzzSeed'])
            for i, group in enumerate([names[:1], names[1:]]):
                job = race.Job(['go', 'tool', 'test2json', '-t', binary, '-test.v=test2json',
                                '-test.run=' + race.expression(group)], root, root / f'{i}.jsonl', group)
                try:
                    race.wait_jobs([job], time.monotonic() + 30)
                finally:
                    job.stop()
            events = [json.loads(line) for line in (root / '1.jsonl').read_text().splitlines()]
            self.assertTrue(any(e.get('Test') == 'FuzzSeed/seed#0' and e['Action'] == 'pass'
                                for e in events), 'fuzz seeds must execute, not merely list')
            result = subprocess.run(['go', 'tool', 'test2json', binary, '-test.run=^TestNew$'],
                                    env={**race.os.environ, 'CI_FIXTURE_FAIL': '1'}, capture_output=True)
            self.assertNotEqual(result.returncode, 0)


if __name__ == '__main__':
    unittest.main()
