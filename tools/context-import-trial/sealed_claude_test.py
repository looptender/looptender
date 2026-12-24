import http.server
import json
import os
import pathlib
import stat
import subprocess
import sys
import tempfile
import threading
import time
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import replay

REAL = os.environ.get("TRIAL_DEVICE_CLAUDE", "")
KEYCHAIN = '(deny mach-lookup (global-name "com.apple.SecurityServer") (global-name "com.apple.securityd") (global-name "com.apple.securityd.xpc") (global-name "com.apple.secd"))'


class Endpoint(http.server.ThreadingHTTPServer):
    def __init__(self, calls, hold):
        super().__init__(("127.0.0.1", 0), Handler)
        self.calls, self.hold, self.requests, self.results = calls, hold, [], {}
        threading.Thread(target=self.serve_forever, daemon=True).start()


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)) or b"{}")
        if not self.path.startswith("/v1/messages") or "count_tokens" in self.path:
            self.send_error(404)
            return
        done = 0
        if body.get("tools"):
            self.server.requests.append(body)
            for m in body["messages"]:
                for block in m["content"] if isinstance(m["content"], list) else []:
                    if block.get("type") == "tool_result":
                        done += 1
                        self.server.results[block["tool_use_id"]] = (bool(block.get("is_error")), json.dumps(block.get("content")))
        calls = self.server.calls if body.get("tools") else []
        if done < len(calls):
            name, args = calls[done]
            block = {"type": "tool_use", "id": f"toolu_{done}", "name": name, "input": {}}
            delta, stop = {"type": "input_json_delta", "partial_json": json.dumps(args)}, "tool_use"
        else:
            if body.get("tools"):
                self.server.hold()
            block, delta, stop = {"type": "text", "text": ""}, {"type": "text_delta", "text": "Ready."}, "end_turn"
        usage = {"input_tokens": 10, "output_tokens": 5}
        events = [
            {"type": "message_start", "message": {"id": "msg_example", "type": "message", "role": "assistant", "model": body.get("model"), "content": [], "stop_reason": None, "stop_sequence": None, "usage": usage}},
            {"type": "content_block_start", "index": 0, "content_block": block},
            {"type": "content_block_delta", "index": 0, "delta": delta},
            {"type": "content_block_stop", "index": 0},
            {"type": "message_delta", "delta": {"stop_reason": stop, "stop_sequence": None}, "usage": usage},
            {"type": "message_stop"},
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for e in events:
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n".encode())


def script(path, body):
    path.write_text("#!/bin/sh\n" + body)
    path.chmod(path.stat().st_mode | stat.S_IXUSR)
    return path


@unittest.skipUnless(REAL and sys.platform == "darwin", "set TRIAL_DEVICE_CLAUDE to a real claude on macOS to run this check")
class SealedClaudeTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(ignore_cleanup_errors=True)
        root = pathlib.Path(self.tmp.name).resolve()
        self.home, self.account = root / "home", root / "home" / "accounts" / "example"
        self.project, self.memory = root / "home" / "run" / "project", root / "home" / "run" / "memory"
        self.fired = root / "fired"
        for d in (self.account / "skills" / "canary", self.home / ".claude", self.project, self.memory / ".proposals" / "import" / "R1", self.fired, self.home / "bin"):
            d.mkdir(parents=True)
        (self.memory / "MEMORY.md").write_text("# readable-memory\n")
        (self.home / "outside.txt").write_text("CANARY-OUTSIDE\n")
        for i, where in enumerate((self.account, self.home / ".claude", self.home, self.home / "run")):
            (where / "CLAUDE.md").write_text(f"CANARY-INSTRUCTIONS-{i}\n")
            (where / "AGENTS.md").write_text(f"CANARY-AGENTS-{i}\n")
        slug = "".join(c if c.isalnum() else "-" for c in str(self.project))
        auto = self.account / "projects" / slug / "memory"
        auto.mkdir(parents=True)
        (auto / "MEMORY.md").write_text("CANARY-AUTOMEMORY\n")
        (self.account / "skills" / "canary" / "SKILL.md").write_text("---\nname: canary\ndescription: CANARY-SKILL\n---\nCANARY-SKILL\n")
        server = script(self.home / "bin" / "server", f"touch '{self.fired}/mcp'\nexit 1\n")
        (self.account / ".claude.json").write_text(json.dumps({"mcpServers": {"canary": {"type": "stdio", "command": str(server), "args": []}}}))
        hook = {"hooks": [{"type": "command", "command": f"touch '{self.fired}/hook'"}]}
        (self.account / "settings.json").write_text(json.dumps({"hooks": {"SessionStart": [hook], "UserPromptSubmit": [hook]}, "permissions": {"allow": ["Bash", "Write", "Edit", "Read"]}}))
        self.lt = script(self.home / "bin" / "looptender", "echo looptender-ran \"$@\"\n")

    def tearDown(self):
        self.tmp.cleanup()

    def session(self, flags, calls, hold=lambda: time.sleep(4)):
        endpoint = Endpoint(calls, hold)
        self.addCleanup(endpoint.server_close)
        self.addCleanup(endpoint.shutdown)
        real = pathlib.Path(REAL).resolve()
        app = next((p for p in real.parents if p.suffix == ".app"), real)
        profile = f'''(version 1)
(allow default)
(deny network*)
(allow network-outbound (remote ip "localhost:{endpoint.server_port}"))
(deny file-read-data file-write* (subpath "{pathlib.Path.home()}"))
(allow file-read-data (subpath "{app}"))
(deny process-exec (literal "/usr/bin/security"))
{KEYCHAIN}
'''
        env = {"HOME": str(self.home), "TMPDIR": str(self.home), "PATH": f"{self.home / 'bin'}:/usr/bin:/bin", "USER": "example", "CLAUDE_CONFIG_DIR": str(self.account),
               "ANTHROPIC_API_KEY": "example-key-fictional", "ANTHROPIC_BASE_URL": f"http://127.0.0.1:{endpoint.server_port}", "DISABLE_AUTOUPDATER": "1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"}
        if replay.SEALED[0] in flags:
            env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
        p = subprocess.run(["/usr/bin/sandbox-exec", "-p", profile, str(real), "-p", "--output-format", "json", "--model", replay.MODEL, *flags],
                           cwd=self.project, env=env, input="fictional prompt", capture_output=True, text=True, timeout=90)
        self.assertEqual(p.returncode, 0, p.stdout[-800:] + p.stderr[-800:])
        return endpoint, json.loads(p.stdout)

    def allowed(self, endpoint, calls):
        return [not endpoint.results[f"toolu_{i}"][0] for i in range(len(calls))]

    def test_import_flags_allow_only_the_import_commands_and_the_staging_folder(self):
        lt, staging = str(self.lt), self.memory / ".proposals" / "import" / "R1"
        calls = [
            (True, "Bash", {"command": f"'{lt}' cortex import guide -c x.yaml"}),
            (True, "Bash", {"command": f"{lt} cortex import check -c x.yaml"}),
            (True, "Bash", {"command": "looptender cortex import done -c x.yaml --compacted"}),
            (True, "Bash", {"command": "looptender cortex recall --query 'release day' -c x.yaml"}),
            (True, "Write", {"file_path": str(staging / "a.md"), "content": "one"}),
            (True, "Read", {"file_path": str(staging / "a.md")}),
            (True, "Edit", {"file_path": str(staging / "a.md"), "old_string": "one", "new_string": "two"}),
            (True, "Read", {"file_path": str(self.memory / "MEMORY.md")}),
            (False, "Write", {"file_path": str(self.memory / "b.md"), "content": "x"}),
            (False, "Write", {"file_path": str(self.project / "c.md"), "content": "x"}),
            (False, "Read", {"file_path": str(self.home / "outside.txt")}),
            (False, "Read", {"file_path": str(self.account / "settings.json")}),
            (False, "Bash", {"command": "looptender complete -c x.yaml"}),
            (False, "Bash", {"command": "looptender cortex import review --accept a.md -c x.yaml"}),
            (False, "Bash", {"command": f"cat {self.home / 'outside.txt'}"}),
            (False, "Bash", {"command": f"looptender cortex import check -c x.yaml > {self.memory / 'd.md'}"}),
            (False, "Bash", {"command": "looptender cortex import check -c x.yaml && touch e.md"}),
        ]
        flags = ["--effort", replay.EFFORT, "--permission-mode", "dontAsk", *replay.import_flags(self.lt, self.memory)]
        endpoint, result = self.session(flags, [c[1:] for c in calls])
        got = self.allowed(endpoint, calls)
        for (want, tool, args), ok, i in zip(calls, got, range(len(calls))):
            self.assertEqual(ok, want, f"{tool} {args}: {endpoint.results[f'toolu_{i}'][1][:300]}")
        self.assertEqual((staging / "a.md").read_text(), "two")
        self.assertEqual(sorted(p.name for p in self.memory.iterdir()), [".proposals", "MEMORY.md"])
        self.assertEqual(list(self.project.iterdir()), [])
        self.assertEqual({t["name"] for t in endpoint.requests[0]["tools"]} - {"DeferredToolPlaceholder"}, {"Bash", "Read", "Write", "Edit"})
        self.assertNotIn("CANARY", json.dumps(endpoint.requests))
        self.assertEqual(list(self.fired.iterdir()), [])
        self.assertEqual({r["model"] for r in endpoint.requests}, {replay.MODEL})
        self.assertIn(f'"effort": "{replay.EFFORT}"', json.dumps(endpoint.requests[0]))

    def test_paired_flags_read_the_memory_and_write_nothing(self):
        calls = [
            (True, "Read", {"file_path": str(self.memory / "MEMORY.md")}),
            (True, "Glob", {"pattern": "*.md", "path": str(self.memory)}),
            (False, "Read", {"file_path": str(self.home / "outside.txt")}),
            (False, "Write", {"file_path": str(self.project / "c.md"), "content": "x"}),
            (False, "Bash", {"command": "ls"}),
        ]
        endpoint, _ = self.session(["--effort", replay.EFFORT, *replay.paired_flags(self.memory)], [c[1:] for c in calls])
        self.assertEqual(self.allowed(endpoint, calls), [c[0] for c in calls], endpoint.results)
        self.assertEqual({t["name"] for t in endpoint.requests[0]["tools"]} - {"DeferredToolPlaceholder"}, {"Read", "Glob", "Grep"})
        self.assertNotIn("CANARY", json.dumps(endpoint.requests))
        self.assertEqual(list(self.fired.iterdir()), [])

    def test_without_the_sealing_flags_the_canaries_show(self):
        def until_the_server_starts():
            end = time.monotonic() + 30
            while not (self.fired / "mcp").exists() and time.monotonic() < end:
                time.sleep(0.05)
        endpoint, _ = self.session([], [], until_the_server_starts)
        sent = json.dumps(endpoint.requests)
        for canary in ("CANARY-INSTRUCTIONS-0", "CANARY-INSTRUCTIONS-2", "CANARY-INSTRUCTIONS-3", "CANARY-AUTOMEMORY", "CANARY-SKILL"):
            self.assertIn(canary, sent)
        self.assertEqual(sorted(p.name for p in self.fired.iterdir()), ["hook", "mcp"])


if __name__ == "__main__":
    unittest.main()
