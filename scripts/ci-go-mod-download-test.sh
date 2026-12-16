#!/usr/bin/env bash
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'GOMODCACHE="$work/cache" go clean -modcache; rm -rf "$work"' EXIT
python3 - "$work" <<'PY'
import io, sys, zipfile
z = io.BytesIO()
with zipfile.ZipFile(z, 'w') as f:
    f.writestr('example.com/tiny@v1.0.0/go.mod', 'module example.com/tiny\n')
    f.writestr('example.com/tiny@v1.0.0/tiny.go', 'package tiny\n')
open(sys.argv[1] + '/tiny.zip', 'wb').write(z.getvalue())
PY
cat > "$work/proxy.py" <<'PY'
import http.server, sys
mode, zipfile, failures = sys.argv[1], sys.argv[2], [0]
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        if mode == 'down' or (mode == 'once' and failures[0] == 0):
            failures[0] += 1
            return self.send_error(500)
        if mode in ('404', '410'):
            self.send_response(int(mode), 'Unavailable'); self.end_headers(); return
        if mode == '503':
            self.send_response(503); self.send_header('Content-Type', 'text/plain'); self.end_headers()
            return self.wfile.write(b'temporary upstream failure: invalid version of proxy')
        bodies = {'.info': lambda: b'{"Version":"v1.0.0"}', '.mod': lambda: b'module example.com/tiny\n', '.zip': lambda: open(zipfile, 'rb').read()}
        body = next((f() for end, f in bodies.items() if self.path.endswith(end)), None)
        if body is None: return self.send_error(404)
        self.send_response(200); self.end_headers(); self.wfile.write(body)
s = http.server.HTTPServer(('127.0.0.1', 0), H)
open(sys.argv[3], 'w').write(str(s.server_port))
s.serve_forever()
PY
run() {
  rm -rf "$work/mod"; mkdir "$work/mod"
  printf 'module example.com/main\n\ngo 1.21\n\nrequire example.com/tiny v1.0.0\n' > "$work/mod/go.mod"
  if [ -n "$2" ]; then printf 'example.com/tiny v1.0.0 h1:%s=\n' "$2" > "$work/mod/go.sum"; fi
  rm -f "$work/port"
  python3 "$work/proxy.py" "$1" "$work/tiny.zip" "$work/port" & proxy=$!
  until [ -s "$work/port" ]; do sleep 0.1; done
  port=$(cat "$work/port")
  (cd "$work/mod" && GOPROXY="http://127.0.0.1:$port" GOSUMDB=off GOFLAGS= GOTOOLCHAIN=local GOMODCACHE="$work/cache" GO_MOD_DOWNLOAD_WAIT=0 "$root/scripts/ci-go-mod-download.sh") >"$work/out" 2>&1 && status=0 || status=$?
  kill "$proxy"; wait "$proxy" 2>/dev/null || true
  GOMODCACHE="$work/cache" go clean -modcache
}
expect() {
  grep -q "$1" "$work/out" || { echo "FAIL $2: missing '$1'"; cat "$work/out"; exit 1; }
  [ "$(grep -c 'trying again' "$work/out")" = "$3" ] || { echo "FAIL $2: expected $3 retries"; cat "$work/out"; exit 1; }
  echo "ok $2"
}
run once ''; [ "$status" = 0 ]; expect 'succeeded on try 2 of 3' 'fails once then succeeds' 1
run down ''; [ "$status" = 1 ]; expect 'failed after 3 tries' 'stops after three tries' 2
run 404 ''; [ "$status" = 1 ]; expect 'not retrying' '404 with another reason stops at once' 0
run 410 ''; [ "$status" = 1 ]; expect 'not retrying' '410 with another reason stops at once' 0
run 503 ''; [ "$status" = 1 ]; expect 'failed after 3 tries' '503 whose body names an invalid version is retried' 2
run ok 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'; [ "$status" = 1 ]; expect 'not retrying' 'wrong checksum stops at once' 0
