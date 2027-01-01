#!/usr/bin/env python3
"""Run macOS-specific Go tests under the race detector on darwin runners.

Ubuntu already runs the full 3-partition race suite for cmd/looptender and all
packages. On macOS (10x billable rate), merge-queue and macOS-touching runs
exercise native darwin/unix platform behavior under -race without duplicating
every platform-independent unit and scenario test across three macOS runners.

Usage:
  ci-macos-race.py           Run platform packages, unix/darwin package subsets, and cmd macOS tests under -race
  ci-macos-race.py --check   Verify every darwin-targeted/guarded source and test file is covered (runs on any OS)
"""
import collections
import glob
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

ROOT = Path(os.environ.get('CI_MACOS_RACE_ROOT') or Path(__file__).resolve().parents[1])

ALL_OS = ('linux', 'darwin', 'freebsd', 'netbsd', 'openbsd', 'solaris', 'aix',
          'js', 'plan9', 'ios', 'android', 'illumos', 'dragonfly', 'windows', 'unix')
KNOWN_ARCH = ('amd64', 'arm64', '386', 'arm', 'ppc64', 'ppc64le', 's390x',
              'riscv64', 'wasm', 'mips', 'mipsle', 'mips64', 'mips64le', 'loong64')
SKIP_PARTS = ('/testdata/', 'node_modules/', '.git/', 'vendor/', '.bb/', '.agents/')
PACKAGE_LINE = re.compile(r'^\s*package\s+\w+', re.M)
GO_BUILD_LINE = re.compile(r'^\s*//go:build\s+(.+?)\s*$', re.M)
DARWIN_WORD = re.compile(r'\bdarwin\b')
DARWIN_GOOS_LINE = re.compile(r'^[^\n]*\bruntime\.GOOS\b[^\n]*"darwin"')

PLATFORM_PACKAGES = (
    './internal/codexreach',
    './internal/hostcheck',
    './internal/servicebudget',
    './internal/sharedpaths',
    './internal/lock',
    './internal/lock/admission',
    './internal/session',
    './internal/userdir',
    './internal/diskspace',
    './internal/snapshot',
    './internal/legacyretire',
    './internal/testexec',
    './internal/router/channel',
    './internal/router/core',
    './internal/router/heldport',
    './internal/router/login',
    './internal/telegram',
    './internal/adapter/sessionpipe',
    './internal/recordsign',
    './tools/networkcut/cut',
)

UNIX_TEST_GLOBS = {
    './internal/prompt': ('internal/prompt/policy_create_test.go',),
    './internal/control': ('internal/control/goal_create_test.go', 'internal/control/goal_record_parse_test.go'),
    './internal/adapter/runner': (
        'internal/adapter/runner/cursor_version_capture_test.go',
        'internal/adapter/runner/cursor_admission_test.go',
        'internal/adapter/runner/cursor_operation_test.go',
        'internal/adapter/runner/*_darwin*_test.go', 'internal/adapter/runner/*_unix*_test.go'),
    './internal/adapter/bb': ('internal/adapter/bb/*_darwin*_test.go', 'internal/adapter/bb/*_unix*_test.go'),
    './internal/config': ('internal/config/*_darwin*_test.go', 'internal/config/*_unix*_test.go',
                          'internal/config/edit_capture_test.go', 'internal/config/memory_test.go', 'internal/config/load_captured_test.go', 'internal/config/load_captured_private_test.go'),
    './internal/textfile': ('internal/textfile/read_private_test.go',),
    './internal/registry': ('internal/registry/*_darwin*_test.go', 'internal/registry/*_unix*_test.go'),
    './internal/report': ('internal/report/sessionpipe_pending_test.go', 'internal/report/*_darwin*_test.go', 'internal/report/*_unix*_test.go'),
    './internal/probe': ('internal/probe/*_darwin*_test.go', 'internal/probe/*_unix*_test.go'),
    './internal/netretry': ('internal/netretry/*_darwin*_test.go', 'internal/netretry/*_unix*_test.go'),
    './internal/state': ('internal/state/*_darwin*_test.go', 'internal/state/*_unix*_test.go'),
    './internal/supervise': (
        'internal/supervise/cursor_test.go',
        'internal/supervise/cursor_cleanup_test.go',
        'internal/supervise/*_darwin*_test.go', 'internal/supervise/*_unix*_test.go'),
}

CMD_TEST_GLOBS = (
    'cmd/looptender/agent_reach_test.go',
    'cmd/looptender/shared_paths*_test.go',
    'cmd/looptender/goal_duplicates_test.go',
    'cmd/looptender/dock_delivery_read_test.go',
    'cmd/looptender/dock_pr_delivery_test.go',
    'cmd/looptender/pr_delivery*test.go',
    'cmd/looptender/sessionpipe_pending_test.go',
    'cmd/looptender/accounts_quota_provenance_test.go',
    'cmd/looptender/accounts_claude_quota_test.go',
    'cmd/looptender/accounts_connect_signed_test.go',
    'cmd/looptender/panel_quota_consumer_test.go',
    'cmd/looptender/quota_consumer_diagnostics_controls_test.go',
    'cmd/looptender/ownership_report_test.go',
    'cmd/looptender/migrate_admission_test.go',
    'cmd/looptender/migrate_admission_unix_test.go',
    'cmd/looptender/cortex_records_test.go',
    'cmd/looptender/cortex_recall_test.go',
    'cmd/looptender/cortex_startup_test.go',
    'cmd/looptender/cortex_check_turn_config_test.go',
    'cmd/looptender/cortex_lesson_test.go',
    'cmd/looptender/cortex_obligations_test.go',
    'cmd/looptender/cortex_import_provenance_test.go',
    'cmd/looptender/cortex_import_test.go',
    'cmd/looptender/cortex_import_untrusted_test.go',
    'cmd/looptender/cortex_import_cost_test.go',
    'cmd/looptender/cortex_skills_test.go',
    'cmd/looptender/memory_upgrade_test.go',
    'cmd/looptender/memory_upgrade_file_test.go',
    'cmd/looptender/memory_upgrade_scope_test.go',
    'cmd/looptender/init_memory_create_test.go',
    'cmd/looptender/telegram_refresh_test.go',
    'cmd/looptender/metered_check_version_test.go',
    'cmd/looptender/*_darwin*_test.go',
    'cmd/looptender/*_unix*_test.go',
    'cmd/looptender/service*_test.go',
    'cmd/looptender/router_service*_test.go',
    'cmd/looptender/control_freeze*_test.go',
    'cmd/looptender/legacy_retire*_test.go',
    'cmd/looptender/panel_claude_quota_test.go',
    'cmd/looptender/panel_account_selection_test.go',
    'cmd/looptender/replace_build_security_test.go',
    'cmd/looptender/memory_inventory_test.go',
    'cmd/looptender/memory_references_test.go',
    'cmd/looptender/memory_references_directory_test.go',
    'cmd/looptender/memory_references_service_test.go',
    'cmd/looptender/memory_inventory_admission_test.go',
    'cmd/looptender/memory_setup_inventory_test.go',
    'cmd/looptender/memory_setup_references_test.go',
    'cmd/looptender/memory_config_test.go',
    'cmd/looptender/config_changed*_test.go',
    'cmd/looptender/config_location_test.go',
    'cmd/looptender/config_move_link_test.go',
    'cmd/looptender/config_unloaded*_test.go',
    'cmd/looptender/linked_config_test.go',
    'cmd/looptender/state_folder_test.go',
)

LINUX_RACE_ONLY = {
    'cmd/looptender/away_scope_changed_unix_test.go': (
        'TestAChangedConfigurationGivesNoAwayStanding',
        'TestADigestCountsALoopWhoseConfigurationChanged',
        'TestALoopScopeLeavesOutAnotherLoopWhoseConfigurationChanged',
        'TestAProjectScopeReportsALoopWhoseConfigurationChanged',
    ),
    'cmd/looptender/away_scope_strict_unix_test.go': (
        'TestAChangedConfigurationGetsNoPermissionNotice',
        'TestAChangedLoopCountsForChannelsAndApprovals',
        'TestADigestDueInTheTurnThatChangedTheConfigurationGoesOut',
        'TestANoticeOfALoopOfAnotherProjectGoesOutAtOnceAfterItsConfigurationChanged',
        'TestAReplacedStateFolderDoesNotMakeTheProjectUncertain',
        'TestDecisionsOfARepositoryAChangedConfigurationNamesAreNotRead',
        'TestOnlyLoopsCertainlyInScopeCountForEveryLoopHeld',
        'TestTheNoticeOfALostStateFolderReachesTelegramUnderAProjectScope',
    ),
    'cmd/looptender/config_changed_running_turn_test.go': (
        'TestAHoldIsNotSavedInTheFolderAnotherLoopKeepsItsStateIn',
        'TestAStopLeavesATurnItCannotTraceToTheRecordedFolder',
        'TestAStopLeavesTheTurnOfAnotherLoopOrAnEarlierRoute',
        'TestAStopSaysWhenTheTurnWasAskedButNotSeenToEnd',
        'TestAStopWithLanesEndsTheTurnAndSaysTheLanesKeepRunning',
        'TestRetargetingForgetsTheTurnOfTheEarlierRoute',
        'TestStoppingEveryLoopAsksEveryTurnBeforeItWaits',
        'TestStoppingEveryLoopKeepsToItsTime',
        'TestTelegramSaysTheTurnEnded',
    ),
    'cmd/looptender/config_not_a_file_unix_test.go': (
        'TestAFileFarOverTheLimitIsTreatedAsUnloadable',
        'TestARecordThatIsNotAFileDoesNotKeepACommandWaiting',
        'TestAnImmediateStopEndsTheTurnWhenTheControlFileIsNotAFile',
    ),
    'cmd/looptender/config_unloaded_registered_test.go': (
        'TestAConfigurationThatNamesAnotherThreadOffersPauseAndStop',
        'TestAHoldForAnUnloadedConfigurationNobodyRegisteredIsSavedOutside',
        'TestAnUnloadedConfigurationTakesOnlyHolds',
        'TestAnUnloadedConfigurationWithoutARecordUsesTheRegisteredStateFolder',
    ),
    'cmd/looptender/held_again_unix_test.go': (
        'TestACheckThatReadAHoldBeforeItsResumeDoesNotPutItBack',
        'TestAHoldThatCannotBeReadSaysWhichLoopThePrintedCommandStops',
        'TestAResumeSaysWhichLoopStaysStoppedAndHowToResumeIt',
        'TestAStopHoldsAgainWhenAnEarlierCopyOfTheControlsIsPutBack',
        'TestAStopOfAPlaceThatIsGoneLeavesOutNoLoop',
        'TestAStopWithLanesSavedOutsideReachesControlsThatHoldAStop',
        'TestAnEarlierLaneStopLeavesALaterOneInTheControls',
        'TestStatusNamesTheNewestHoldAndHowManyAreEarlier',
        'TestTheNotesKeepOnlyStopsThatAreStillThere',
    ),
    'cmd/looptender/held_apart_unix_test.go': (
        'TestAMovedLoopThatWasResumedIsNotHeldBackAtItsFirstPath',
        'TestANewSetupIsNotHeldByEarlierStopsOfThatName',
        'TestAPlaceOfTheStoppedLoopIsNeverLeftOut',
        'TestAResumeThatCannotBeWrittenDownLeavesTheLoopHeld',
        'TestAStopAfterAnUnreadableOneLeavesNoLoopOut',
        'TestAStopForTheLoopAFileNamedSaysWhatHappensToItsRegisteredLoop',
        'TestAStopOfANewProjectAtAnOldPathLeavesTheFirstLoopAlone',
        'TestEachStopKeepsItsOwnRecord',
        'TestOnlyAResumeOfTheStoppedLoopEndsTheStopForItsCopies',
        'TestStudioAndTelegramSayHowToGoOnWhileTheFileNamesAnotherLoop',
        'TestStudioTelegramAndStatusNameTheStopThatHoldsALoop',
        'TestTelegramNamesTheFolderWhenSavedHoldsCannotBeRead',
    ),
    'cmd/looptender/held_loop_unix_test.go': (
        'TestALoopMovedAndResumedThereIsNotHeldAgain',
        'TestAReplySaysWhereTheStopIsAlsoWhenTheTurnWasEnded',
        'TestAResumeEndsAStopAlsoAfterItsFolderWasRestored',
        'TestAResumeOfTheLoopAFileNamesNowKeepsTheStopOfTheFirst',
        'TestAStopAtOnceReachesTheLoopAHeldFileNames',
        'TestAStopFromStudioLeavesTheLoopTheFileNamesAlone',
        'TestAStopHoldsExactlyTheLoopThatWasStoppedUntilItIsResumed',
        'TestAStopStaysWithItsLoopWhenTheFileIsHeldForAnotherToo',
        'TestStudioAndTelegramShowALoopHeldByAFileThatCannotBeRead',
        'TestStudioResumesALoopWhoseStopIsNotYetInItsControls',
    ),
    'cmd/looptender/linked_config_test.go': (
        'TestAHoldReachesTheFolderTheRepairedConfigurationNames',
        'TestAHoldStaysWithTheLoopWhenAnUnloadedFileNamesAnotherLoopsFolder',
        'TestAHoldThatCannotBeSavedOutsideTooIsNotReportedAsSaved',
        'TestAStopOfALoopWhoseFileNamesAnotherConversationSaysTheTurnGoesOn',
        'TestAStopSavedOutsideTheControlsIsNotSavedTwice',
        'TestAStopSavedOutsideTheControlsSaysTheTurnGoesOnWhenTheFileNamesAnotherConversation',
    ),
    'cmd/looptender/saved_hold_outside_unix_test.go': (
        'TestACheckReadsAHoldSavedAfterItsControls',
        'TestAClientStopIsKeptUnderTheNameTheConfigurationHasNow',
        'TestALoopMovedAfterItsResumeIsNotHeldAgain',
        'TestASavedStopHoldsACopyThatChecksAfterTheFirstPathWasResumed',
        'TestASavedStopHoldsALaterCopyAtAnotherPathUntilOneResume',
        'TestASavedStopHoldsALoopThatWasMovedAndRenamed',
        'TestASavedStopLeavesALoopOfAnotherNameAlone',
        'TestASavedStopThatCannotBeReadHoldsTheLoopsItMayBeFor',
        'TestAStopOfAConfigurationThatCannotBeReadIsSaved',
        'TestAStopOfAFileThatIsNoLoopSavesNothing',
        'TestAStopSavedOutsideTheControlsEndsTheRunningTurn',
        'TestStudioAndTelegramSaveAHoldTheControlsCannotTake',
    ),
    'cmd/looptender/state_files_unix_test.go': (
        'TestARecordFarOverTheLimitIsNotRead',
        'TestAStopIsReportedAsSavedWhenTheHistoryCannotBeWritten',
        'TestAnImmediateStopEndsTheTurnWhenOneOfItsFilesIsAPipe',
        'TestStoppingEveryLoopGoesOnPastALoopThatDoesNotAnswer',
    ),
    'cmd/looptender/state_folder_saved_unix_test.go': (
        'TestAClientStopOfALoopWhoseFolderIsNotKnownIsSaved',
        'TestAMovedConfigurationKeepsItsSavedStop',
        'TestASavedStopHoldsOnceTheFolderIsPutBack',
        'TestAStopAndAPauseSavedWhileTheFolderIsNotKnownBothReachTheControls',
        'TestAStopOverASavedFileThatCannotBeReadIsAStop',
        'TestNothingStartsWhileTheSavedStopCannotBeRead',
        'TestStopAllStopsALoopWhoseFolderIsNotKnown',
        'TestStudioSavesAHoldWhenTheFolderIsNotKnown',
    ),
    'cmd/looptender/state_folder_test.go': (
        'TestACheckRunsNothingWhenTheStateFolderWasReplaced',
        'TestADaemonRunsNothingOnceTheStateFolderIsReplaced',
        'TestAHoldWithoutARecordIsSavedOutsideAFolderReachedThroughALink',
    ),
}

TEST_FUNC = re.compile(r'^func ((?:Test|Example|Fuzz)\w*)\(', re.M)

COMMAND_PACKAGE = 'github.com/looptender/looptender/cmd/looptender'
COMMAND_SHARES = 3
COMMAND_SHARE_LIMIT = 480
SLOWEST_SHOWN = 5
SLOW_COMMAND_TESTS = (
    'TestPanelSuspendedServerIsRunningButNotAnswering',
    'TestBuildSecuritySwapsAndRunsRealBinary',
    'TestDemoRunPlaysLimitWaitWakeAndRecovery',
)


def _eval_build_expr(expr, goos, *, cgo=True):
    """Evaluate a //go:build expression for one GOOS under -race (cgo enabled)."""
    def tag(m):
        name = m[0]
        if name == goos or (name == 'unix' and goos != 'windows'):
            return 'True'
        if name == 'cgo':
            return str(cgo)
        return str(bool(re.fullmatch(r'go1\.\d+', name)))

    py = re.sub(r'[A-Za-z_][\w.]*', tag, expr).replace('&&', ' and ').replace('||', ' or ').replace('!', ' not ')
    return bool(eval(py, {'__builtins__': {}}, {'True': True, 'False': False}))


def _header_before_package(text):
    m = PACKAGE_LINE.search(text)
    return text[:m.start()] if m else text


def _filename_os_tag(path):
    name = path.name
    if name.endswith('_test.go'):
        stem = name[:-len('_test.go')]
    elif name.endswith('.go'):
        stem = name[:-len('.go')]
    else:
        return ''
    parts = stem.split('_')
    if len(parts) >= 2 and parts[-1] in KNOWN_ARCH:
        parts = parts[:-1]
    if len(parts) >= 2 and parts[-1] in ALL_OS:
        return parts[-1]
    return ''


def builds_on_darwin(path, text, *, cgo=True):
    return builds_on(path, text, 'darwin', cgo=cgo)


def builds_on(path, text, goos, *, cgo=True):
    os_tag = _filename_os_tag(path)
    if os_tag and not _eval_build_expr(os_tag, goos, cgo=cgo):
        return False
    header = _header_before_package(text)
    for expr in GO_BUILD_LINE.findall(header):
        if not _eval_build_expr(expr, goos, cgo=cgo):
            return False
    return True


def _is_darwin_guarded(path, text):
    """Return True if a darwin-building file uses *_darwin* naming, a darwin build tag, or a darwin runtime.GOOS guard."""
    if '_darwin' in path.name:
        return True
    header = _header_before_package(text)
    if any(DARWIN_WORD.search(expr) for expr in GO_BUILD_LINE.findall(header)):
        return True
    for raw in text.splitlines():
        code = raw.split('//', 1)[0]
        if '"linux"' in code:
            continue
        if DARWIN_GOOS_LINE.search(code):
            return True
    return False


def collect_tests(root, patterns):
    names = set()
    for pat in patterns:
        for match in sorted(glob.glob(str(root / pat))):
            path = Path(match)
            text = path.read_text(errors='replace')
            if not builds_on_darwin(path, text):
                continue
            names.update(TEST_FUNC.findall(text))
    return sorted(names)


def verify_linux_race_only(root=ROOT, linux_only=LINUX_RACE_ONLY):
    selected = set(collect_tests(root, CMD_TEST_GLOBS))
    for source, names in linux_only.items():
        path = root / source
        text = path.read_text(errors='replace') if path.is_file() else ''
        missing = sorted(set(names) - set(TEST_FUNC.findall(text)))
        if missing:
            raise ValueError(f'{source} has no test named {", ".join(missing)}: remove it from LINUX_RACE_ONLY')
        if not builds_on(path, text, 'linux'):
            raise ValueError(f'{source} does not build on Linux, so its tests must run on macOS: remove it from LINUX_RACE_ONLY')
        unselected = sorted(set(names) - selected)
        if unselected:
            raise ValueError(f'{source}: {", ".join(unselected)} would not run on macOS anyway: remove it from LINUX_RACE_ONLY')


def command_tests(root=ROOT, linux_only=LINUX_RACE_ONLY):
    elsewhere = {name for names in linux_only.values() for name in names}
    return [name for name in collect_tests(root, CMD_TEST_GLOBS) if name not in elsewhere]


def darwin_files(root=ROOT):
    out = []
    for path in sorted(root.rglob('*.go')):
        rel = path.relative_to(root).as_posix()
        padded = '/' + rel
        if any(seg in padded for seg in SKIP_PARTS):
            continue
        text = path.read_text(errors='replace')
        if not builds_on_darwin(path, text):
            continue
        if _is_darwin_guarded(path, text):
            out.append(rel)
    return out


def verify_coverage(root=ROOT):
    """Fail if any darwin-targeted/guarded file sits outside our macOS platform test coverage."""
    covered_pkgs = set(PLATFORM_PACKAGES) | set(UNIX_TEST_GLOBS) | {'./cmd/looptender'}
    cmd_matched = {
        Path(m).relative_to(root).as_posix()
        for pat in CMD_TEST_GLOBS
        for m in glob.glob(str(root / pat))
    }
    uncovered = []
    for rel in darwin_files(root):
        pkg = './' + Path(rel).parent.as_posix()
        if pkg == './cmd/looptender':
            if rel.endswith('_test.go') and rel not in cmd_matched:
                uncovered.append((rel, pkg))
        elif pkg not in covered_pkgs:
            uncovered.append((rel, pkg))
        elif pkg in UNIX_TEST_GLOBS and rel.endswith('_test.go'):
            matched = {
                Path(m).relative_to(root).as_posix()
                for pat in UNIX_TEST_GLOBS[pkg]
                for m in glob.glob(str(root / pat))
            }
            if rel not in matched:
                uncovered.append((rel, pkg))
    cmd_tests = collect_tests(root, CMD_TEST_GLOBS)
    if not cmd_tests:
        raise ValueError('no cmd/looptender macOS tests discovered')
    if uncovered:
        lines = [f'{rel} ({pkg}) is not covered by scripts/ci-macos-race.py' for rel, pkg in uncovered]
        raise ValueError('; '.join(lines))
    return len(cmd_tests)


def verify_test2json_execution(log_path, expected_names):
    started, ended = [], []
    for line in log_path.read_text(errors='replace').splitlines():
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        name = ev.get('Test', '')
        if not name or '/' in name:
            continue
        if ev.get('Action') == 'run':
            started.append(name)
        elif ev.get('Action') in ('pass', 'skip', 'fail'):
            ended.append(name)
    want = collections.Counter(expected_names)
    if collections.Counter(started) != want or collections.Counter(ended) != want:
        raise ValueError(f'{log_path}: executed tests differ from expected macOS test inventory')


def split_command_tests(names, shares=COMMAND_SHARES, slow=SLOW_COMMAND_TESTS):
    known = set(names)
    first = [name for name in slow if name in known]
    ordered = first + sorted(known - set(first))
    return [ordered[i::shares] for i in range(shares)]


def verify_command_shares(names, shares):
    dealt = collections.Counter(name for share in shares for name in share)
    wrong = sorted(name for name in dealt.keys() | set(names) if dealt[name] != 1 or name not in names)
    if wrong:
        raise ValueError(f'not in exactly one cmd/looptender share: {", ".join(wrong)}')


def verify_slow_command_tests(names, shares, slow=SLOW_COMMAND_TESTS):
    missing = [name for name in slow if name not in names]
    if missing:
        raise ValueError(f'no selected cmd/looptender test is named {", ".join(missing)}: remove it from SLOW_COMMAND_TESTS')
    if any(sum(name in share for name in slow) > 1 for share in shares):
        raise ValueError('two tests of SLOW_COMMAND_TESTS are in one share: list at most one for each share')


def slowest_tests(log_path, count=SLOWEST_SHOWN):
    elapsed = {}
    for line in log_path.read_text(errors='replace').splitlines():
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        name = ev.get('Test', '')
        if name and '/' not in name and ev.get('Action') in ('pass', 'skip', 'fail'):
            elapsed[name] = ev.get('Elapsed', 0)
    return sorted(elapsed.items(), key=lambda item: (-item[1], item[0]))[:count]


def describe_share(index, shares, tests, seconds, slowest, limit=COMMAND_SHARE_LIMIT):
    names = ', '.join(f'{name} {took:.0f}s' for name, took in slowest)
    return (f'cmd/looptender share {index + 1} of {shares}: {tests} tests in {seconds:.0f}s '
            f'of its {limit}s limit ({100 * seconds / limit:.0f}%); slowest: {names}')


def run_command_shares(root, binary, build, names, run=subprocess.run):
    shares = split_command_tests(names)
    verify_command_shares(names, shares)
    for index, share in enumerate(shares):
        if not share:
            raise ValueError(f'cmd/looptender share {index + 1} of {len(shares)} has no tests')
    lines = []
    for index, share in enumerate(shares):
        pattern = '^(' + '|'.join(re.escape(n) for n in share) + ')$'
        log = build / f'command-macos-{index + 1}.jsonl'
        print(f'::group::macOS cmd/looptender OS/service tests under -race, share {index + 1} of {len(shares)} ({len(share)} tests)', flush=True)
        started = time.monotonic()
        with open(log, 'w') as out:
            proc = run(
                ['go', 'tool', 'test2json', '-t', '-p', COMMAND_PACKAGE,
                 binary, '-test.v=test2json', '-test.count=1', f'-test.timeout={COMMAND_SHARE_LIMIT}s', '-test.run=' + pattern],
                cwd=root / 'cmd/looptender', stdout=out, stderr=subprocess.STDOUT)
        seconds = time.monotonic() - started
        if proc.returncode != 0:
            print(log.read_text(errors='replace'), file=sys.stderr)
            raise RuntimeError(f'macOS cmd/looptender targeted race suite failed in share {index + 1} of {len(shares)} '
                               f'after {seconds:.0f}s of its {COMMAND_SHARE_LIMIT}s limit ({proc.returncode})')
        verify_test2json_execution(log, share)
        line = describe_share(index, len(shares), len(share), seconds, slowest_tests(log))
        print(line, flush=True)
        print('::endgroup::', flush=True)
        lines.append(line)
    return lines


def run_suite(root=ROOT):
    verify_coverage(root)
    verify_linux_race_only(root)
    started = time.monotonic()
    print(f'::group::macOS platform packages under -race ({len(PLATFORM_PACKAGES)} packages)', flush=True)
    subprocess.run(['go', 'test', '-race', '-count=1', *PLATFORM_PACKAGES], cwd=root, check=True)
    print('::endgroup::', flush=True)

    for pkg, globs in UNIX_TEST_GLOBS.items():
        names = collect_tests(root, globs)
        if not names:
            continue
        pattern = '^(' + '|'.join(re.escape(n) for n in names) + ')$'
        print(f'::group::macOS unix/darwin tests in {pkg} ({len(names)} tests)', flush=True)
        subprocess.run([sys.executable, str(root / 'scripts/ci-go-test-ran.py'),
                        'go', 'test', '-race', pkg, '-run', pattern, '-count=1'], cwd=root, check=True)
        print('::endgroup::', flush=True)

    cmd_names = command_tests(root)
    with tempfile.TemporaryDirectory(prefix='ci-macos-race-') as build:
        binary = str(Path(build) / 'command.test')
        print('::group::Compile cmd/looptender tests under -race', flush=True)
        compile_started = time.monotonic()
        subprocess.run(['go', 'test', '-race', '-c', '-o', binary, './cmd/looptender'], cwd=root, check=True)
        print(f'Compiled in {time.monotonic() - compile_started:.0f}s, before any share limit starts.', flush=True)
        print('::endgroup::', flush=True)
        share_lines = run_command_shares(root, binary, Path(build), cmd_names)
    elapsed = time.monotonic() - started
    msg = f'macOS targeted race suite passed ({len(PLATFORM_PACKAGES)} packages + {len(cmd_names)} cmd OS/service tests) in {elapsed:.0f}s.'
    print(msg, flush=True)
    summary = os.environ.get('GITHUB_STEP_SUMMARY')
    if summary:
        with open(summary, 'a') as s:
            s.write(msg + '\n\n' + ''.join(f'- {line}\n' for line in share_lines) + '\n')


def main(argv):
    if argv == ['--check']:
        verify_coverage(ROOT)
        verify_linux_race_only(ROOT)
        names = command_tests(ROOT)
        shares = split_command_tests(names)
        verify_command_shares(names, shares)
        verify_slow_command_tests(names, shares)
        print(f'ci-macos-race: all darwin files covered ({len(names)} cmd/looptender OS/service tests selected, '
              f'{sum(map(len, LINUX_RACE_ONLY.values()))} more run under the race detector on Linux only).')
        return 0
    if not argv:
        run_suite(ROOT)
        return 0
    sys.exit('usage: ci-macos-race.py [--check]')


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
