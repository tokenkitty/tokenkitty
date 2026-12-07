"""A stand-in Tokenkitty server for testing the installers in CI.

It answers the three calls a collector makes (enroll, who-am-I, send events)
and records the events it receives, so a test can check that the background
service really sent something. Standard library only.
"""

import gzip
import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

TOKEN = "tk_dev_ci_fake_token"


class Handler(BaseHTTPRequestHandler):
    def reply(self, status, body):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def authorized(self):
        return self.headers.get("Authorization") == "Bearer " + TOKEN

    def do_GET(self):
        if self.path == "/healthz":
            return self.reply(200, {"server": "tokenkitty-fake"})
        if self.path == "/api/v1/device" and self.authorized():
            return self.reply(200, {"device_id": "dev-ci", "enrolled_at": "2026-12-07T00:00:00Z"})
        self.reply(401 if self.path == "/api/v1/device" else 404, {"error": {"code": "unauthorized", "message": "no"}})

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.headers.get("Content-Encoding") == "gzip":
            body = gzip.decompress(body)
        if self.path == "/api/v1/enroll":
            req = json.loads(body)
            if not req.get("enroll_code") or not req.get("email"):
                return self.reply(400, {"error": {"code": "invalid_field", "message": "missing"}})
            return self.reply(201, {"device_id": "dev-ci", "device_token": TOKEN})
        if self.path == "/api/v1/ingest/events" and self.authorized():
            events = json.loads(body).get("events", [])
            with open("received.txt", "a") as f:
                f.write(f"{len(events)}\n")
            return self.reply(200, {"accepted": len(events), "duplicates": 0, "rejected": []})
        self.reply(404, {"error": {"code": "not_found", "message": "no"}})

    def log_message(self, fmt, *args):
        # to stderr, so CI can print it when a step fails
        print("fake server:", fmt % args, file=sys.stderr, flush=True)


if __name__ == "__main__":
    server = ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler)
    print(f"fake server: listening on 127.0.0.1:{sys.argv[1]}", file=sys.stderr, flush=True)
    server.serve_forever()
