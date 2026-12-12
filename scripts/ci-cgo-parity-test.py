import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('ci_cgo_parity', Path(__file__).with_name('ci-cgo-parity.py'))
parity = importlib.util.module_from_spec(spec)
spec.loader.exec_module(parity)

COMMON = {'example.com/common/a.go', 'runtime/runtime.go'}
NATIVE = 'github.com/looptender/looptender/internal/legacyretire/native_darwin.go'
OTHER = 'github.com/looptender/looptender/internal/legacyretire/native_other.go'
SIGNED = 'tailscale.com/control/controlclient/sign_supported.go'
UNSIGNED = 'tailscale.com/control/controlclient/sign_unsupported.go'
CERTSTORE = {'github.com/tailscale/certstore/certstore.go', 'github.com/tailscale/certstore/certstore_darwin.go'}


def builds():
    without = COMMON | {OTHER, UNSIGNED}
    with_cgo = COMMON | {NATIVE, SIGNED, 'runtime/cgo/cgo.go'} | CERTSTORE
    return without, with_cgo


class CompareTest(unittest.TestCase):
    def test_current_table_matches(self):
        self.assertEqual(parity.compare('darwin/arm64', *builds()), [])

    def test_new_cgo_only_file_without_entry_fails(self):
        without, with_cgo = builds()
        problems = parity.compare('darwin/arm64', without, with_cgo | {'example.com/extra/native_darwin.go'})
        self.assertEqual(len(problems), 1)
        self.assertIn('example.com/extra/native_darwin.go is compiled only with cgo', problems[0])

    def test_cgo_only_file_whose_counterpart_disappears_fails(self):
        without, with_cgo = builds()
        problems = parity.compare('darwin/arm64', without - {OTHER}, with_cgo)
        self.assertTrue(any('stated counterpart ' + OTHER in p for p in problems), problems)

    def test_unlisted_non_cgo_only_file_fails(self):
        without, with_cgo = builds()
        problems = parity.compare('darwin/arm64', without | {'example.com/extra/stub.go'}, with_cgo)
        self.assertTrue(any('example.com/extra/stub.go is compiled only without cgo' in p for p in problems), problems)

    def test_listed_file_no_longer_cgo_only_fails(self):
        without, with_cgo = builds()
        problems = parity.compare('darwin/arm64', without | {NATIVE}, with_cgo)
        self.assertTrue(any(NATIVE + ' is listed' in p for p in problems), problems)

    def test_entry_without_behaviour_fails(self):
        table = dict(parity.COUNTERPARTS)
        table[NATIVE] = (OTHER, ' ')
        problems = parity.compare('darwin/arm64', *builds(), table=table)
        self.assertTrue(any('has no stated behaviour' in p for p in problems), problems)

    def test_runtime_cgo_is_not_a_feature_file(self):
        without, with_cgo = builds()
        self.assertEqual(parity.compare('darwin/arm64', without, with_cgo | {'runtime/cgo/gcc_darwin_arm64.c.go'}), [])


class ReleaseScriptTest(unittest.TestCase):
    def test_current_release_script_builds_without_cgo(self):
        self.assertEqual(parity.release_builds_without_cgo((parity.ROOT / 'scripts/build-release.sh').read_text()), [])

    def test_release_script_with_cgo_fails(self):
        script = '  (cd "$root" && GOOS=$os GOARCH=$arch go build -trimpath -o out ./cmd/looptender)\n'
        self.assertEqual(len(parity.release_builds_without_cgo(script)), 1)

    def test_release_script_enabling_cgo_fails(self):
        script = '  (cd "$root" && CGO_ENABLED=1 GOOS=$os GOARCH=$arch go build -o out ./cmd/looptender)\n'
        self.assertEqual(len(parity.release_builds_without_cgo(script)), 1)

    def test_release_script_without_build_fails(self):
        self.assertEqual(len(parity.release_builds_without_cgo('echo nothing\n')), 1)


if __name__ == '__main__':
    unittest.main()
