"""Fictional selected PR QA only. No runtime, GitHub, provider or controls."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit, parse_qs
import argparse, json

ASSETS = Path(__file__).resolve().parents[2] / "cmd/looptender/dockui"
SAVED = json.loads(Path(__file__).with_name("saved.json").read_text())
KEY = "l000000000001"
CASE = "cached"

def selected_fixture(case):
    data = json.loads(json.dumps(SAVED))
    view = data["view"]
    if case in ("historical", "pending"):
        capture = view["latest"]
        capture["attribution"] = "historical_only"
        capture["freshnessAtRead"] = "stale"
        view.update(state=case, attribution="historical_only", latest=None, historical=[capture])
        data["readAt"] = "2030-01-01T12:05:00.000000001Z"
    elif case in ("not_recorded", "unavailable"):
        view.update(state=case, attribution="unknown" if case == "unavailable" else "not_captured", binding=None, latest=None, historical=[])
    elif case == "cleared":
        view.update(state=case, attribution="not_captured", latest=None, historical=[])
        view["binding"].update(repo=None, pr=None)
    elif case == "long":
        view["binding"]["repo"] = "a" * 100 + "/" + "b" * 100
    return data

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def send(self, value, mime="application/json", status=200):
        body = value if isinstance(value, bytes) else json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", mime)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        url = urlsplit(self.path)
        query = parse_qs(url.query)
        if url.path == "/api/v1/pr-delivery":
            if query != {"loop": [KEY], "identifiers": ["1"]}:
                return self.send({"error": "invalid_selection"}, status=400)
            if CASE == "unsupported":
                return self.send({"error": "unsupported"}, status=404)
            return self.send(selected_fixture(CASE))
        if url.path == "/api/v1/server":
            return self.send(dict(schemaVersion=1, servedBy="panel", changes="off", changesText=[]))
        if url.path == "/api/v1/usage":
            return self.send(dict(schemaVersion=1, loops=[]))
        if url.path == "/api/v1/dock":
            loop = dict(key=KEY, name="Example catalog", evidence="available", state="paused", phrase="Paused", detail="Fictional saved evidence only.", decision=dict(availability="known", phrase="No message needed."), children=dict(availability="known", phrase="No lanes."), hold=dict(state="paused", phrase="Paused"), lastCheck=dict(text="Recorded check"), nextCheck=dict(availability="unknown"), limits=[], chain=dict(entries=[], availability="known", brief="No standby route is ready; its current route is unaffected"), issues=[], can=[], events=dict(availability="known", entries=[]))
            return self.send(dict(schemaVersion=1, readAt="2030-01-01T12:05:00Z", identifiers=query.get("identifiers")==["1"], complete=True, allClear=False, registry=dict(availability="available"), loops=[loop], needsYou=[], needsLine="Fictional fixture", lede="No live loop is loaded.", routes=[], accounts=dict(state="available", cards=[])))
        files = {"/": "index.html", "/index.html": "index.html", "/dock.js": "dock.js", "/dock.css": "dock.css"}
        name = files.get(url.path)
        if name is None:
            return self.send({"error": "unsupported"}, status=404)
        body = (ASSETS / name).read_bytes()
        if name == "index.html":
            body = body.replace(b"<body", b'<body data-fictional-pr-delivery="true"')
        return self.send(body, {"index.html":"text/html", "dock.js":"application/javascript", "dock.css":"text/css"}[name])

    def do_POST(self):
        self.send({"error":"read_only"}, status=405)

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--case", choices=["cached", "historical", "pending", "not_recorded", "unavailable", "cleared", "long", "unsupported"], default="cached")
    CASE = parser.parse_args().case
    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    print(f"Fictional saved PR fixture: http://127.0.0.1:{server.server_port}/#/loop/{KEY}", flush=True)
    try:
        server.serve_forever()
    finally:
        server.server_close()
