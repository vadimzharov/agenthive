#!/usr/bin/env python3
import http.server
import json
import os
import re
import subprocess
import tempfile
import threading
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
GUIDE = ROOT / "docs/guides/scripting-example.md"
SCRIPT = re.search(r"```sh\n(#!/bin/sh.*?)\n```", GUIDE.read_text(), re.S).group(1)


class API(http.server.BaseHTTPRequestHandler):
    mode = "success"
    requests = []

    def log_message(self, format, *args):
        pass

    def respond(self, status, body=b"", content_type="application/json"):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        type(self).requests.append(("GET", self.path, None))
        if self.path == "/api/auth/me":
            return self.respond(200, b'{"subject":"local:alice"}')
        if self.path == "/api/saved-configs":
            configs = [
                {"id": "foreign-config", "owner": "local:bob", "name": "my-saved-config", "agentType": "opencode"},
                {"id": "other-type", "owner": "local:alice", "name": "my-saved-config", "agentType": "claude"},
                {"id": "alice-config", "owner": "local:alice", "name": "my-saved-config", "agentType": "opencode"},
            ]
            if type(self).mode == "ambiguous":
                configs.append({"id": "alice-config-2", "owner": "local:alice", "name": "my-saved-config", "agentType": "opencode"})
            return self.respond(200, json.dumps(configs).encode())
        if self.path == "/api/instances/instance-1":
            if type(self).mode == "success" and any(method == "DELETE" and path.endswith("confirm=true&wait=true") for method, path, _ in type(self).requests):
                return self.respond(404)
            return self.respond(200, b'{"phase":"Running"}')
        if self.path == "/api/instances/instance-1/tasks/task-1":
            status = "Succeeded" if type(self).mode == "success" else "Failed"
            return self.respond(200, json.dumps({"status": status}).encode())
        if self.path == "/api/instances/instance-1/tasks/task-1/output":
            return self.respond(200, b"mock task output", "text/plain")
        return self.respond(404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        body = self.rfile.read(length)
        parsed = json.loads(body) if body else None
        type(self).requests.append(("POST", self.path, parsed))
        if self.path == "/api/instances/check":
            return self.respond(200, b"{}")
        if self.path == "/api/instances?wait=true":
            return self.respond(201, b'{"spec":{"id":"instance-1"}}')
        if self.path == "/api/instances/instance-1/tasks":
            return self.respond(202, b'{"id":"task-1"}')
        return self.respond(404)

    def do_DELETE(self):
        type(self).requests.append(("DELETE", self.path, None))
        if type(self).mode == "success":
            return self.respond(204)
        return self.respond(500)


class ScriptMockTests(unittest.TestCase):
    def run_script(self, mode, existing_output=False):
        API.mode = mode
        API.requests = []
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), API)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output.txt"
            env = os.environ.copy()
            if existing_output:
                output.write_text("keep-me")
            env.update({
                "AH": f"http://127.0.0.1:{server.server_port}",
                "AH_TOKEN": "mock-token",
                "SAVED_CONFIG_NAME": "my-saved-config",
                "LLM_ENV_CREDENTIAL_ID": "credential-1",
                "LLM_BASE_URL": "https://gateway.example.invalid/v1",
                "LLM_MODEL": "mock-model",
                "INSTANCE_NAME": "mock-instance",
                "OUTPUT_FILE": str(output),
                "TASK_INSTRUCTIONS": "mock task",
            })
            result = subprocess.run(["sh", "-c", SCRIPT], cwd=directory, env=env, capture_output=True, text=True, timeout=20)
            output_data = output.read_text() if output.exists() else None
        server.shutdown()
        server.server_close()
        return result, output_data, list(API.requests)

    def test_success_and_persisted_output(self):
        result, output, requests = self.run_script("success")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(output, "mock task output")
        create = next(item[2] for item in requests if item[0] == "POST" and item[1] == "/api/instances?wait=true")
        self.assertEqual(create["restoreConfigFromId"], "alice-config")
        self.assertEqual(create["envCredentialIds"], ["credential-1"])
        self.assertEqual(create["llmBaseUrl"], "https://gateway.example.invalid/v1")
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true&wait=true", None), requests)
        self.assertIn(("GET", "/api/instances/instance-1", None), requests)

    def test_task_failure_cleans_up_without_output(self):
        result, output, requests = self.run_script("failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIsNone(output)
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true&wait=true", None), requests)
        self.assertIn("Manually run:", result.stderr)
        self.assertNotIn(("GET", "/api/instances/instance-1/tasks/task-1/output", None), requests)

    def test_existing_output_is_not_overwritten(self):
        result, output, requests = self.run_script("success", existing_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(output, "keep-me")
        self.assertFalse(any(item[0] == "POST" and item[1] == "/api/instances?wait=true" for item in requests))

    def test_ambiguous_owned_configs_are_rejected_before_create(self):
        result, output, requests = self.run_script("ambiguous")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(item[0] == "POST" and item[1] == "/api/instances?wait=true" for item in requests))
        self.assertIsNone(output)


if __name__ == "__main__":
    unittest.main(verbosity=2)
