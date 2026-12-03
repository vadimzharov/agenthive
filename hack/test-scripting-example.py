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
GUIDE = ROOT / "docs/api/guides/scripting-example.md"
SCRIPT = re.search(r"```sh\n(#!/bin/sh.*?)\n```", GUIDE.read_text(), re.S).group(1)


class API(http.server.BaseHTTPRequestHandler):
    mode = "success"
    auth_mode = "local"
    requests = []
    authorization_headers = []
    task_status_gets = 0

    def log_message(self, format, *args):
        pass

    def record_auth(self):
        type(self).authorization_headers.append((self.command, self.path, self.headers.get("Authorization")))

    def respond(self, status, body=b"", content_type="application/json"):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.end_headers()
        self.wfile.write(body)

    @property
    def subject(self):
        if type(self).auth_mode == "none":
            return "none:"
        return "local:alice"

    def do_GET(self):
        self.record_auth()
        type(self).requests.append(("GET", self.path, None))
        if self.path == "/api/auth/me":
            return self.respond(200, json.dumps({"subject": self.subject}).encode())
        if self.path == "/api/saved-configs":
            owner = self.subject
            configs = [
                {"id": "foreign-config", "owner": "local:bob", "name": "my-saved-config", "agentType": "opencode"},
                {"id": "other-type", "owner": owner, "name": "my-saved-config", "agentType": "claude"},
                {"id": "alice-config", "owner": owner, "name": "my-saved-config", "agentType": "opencode"},
            ]
            if type(self).mode == "ambiguous":
                configs.append({"id": "alice-config-2", "owner": owner, "name": "my-saved-config", "agentType": "opencode"})
            return self.respond(200, json.dumps(configs).encode())
        if self.path == "/api/instances/instance-1":
            if type(self)._deleted:
                return self.respond(404)
            return self.respond(200, json.dumps({
                "phase": "Running",
                "requestId": "req-1",
                "observedRequestId": "req-1",
                "applyError": ""
            }).encode())
        if self.path == "/api/instances/instance-1/tasks/task-1":
            if type(self).mode in ("transient_404", "persistent_404"):
                type(self).task_status_gets += 1
                if type(self).mode == "persistent_404" or type(self).task_status_gets == 1:
                    return self.respond(404)
            status = "Succeeded" if type(self).mode in ("success", "transient_404") else "Failed"
            return self.respond(200, json.dumps({"status": status}).encode())
        if self.path == "/api/instances/instance-1/tasks/task-1/output":
            return self.respond(200, b"mock task output", "text/plain")
        return self.respond(404)

    def do_POST(self):
        self.record_auth()
        length = int(self.headers.get("Content-Length", "0"))
        body = self.rfile.read(length)
        parsed = json.loads(body) if body else None
        type(self).requests.append(("POST", self.path, parsed))
        if self.path == "/api/instances/check":
            return self.respond(200, b"{}")
        if self.path == "/api/instances":
            return self.respond(202, json.dumps({
                "spec": {"id": "instance-1"},
                "requestId": "req-1",
                "phase": "Provisioning"
            }).encode())
        if self.path == "/api/instances/instance-1/tasks":
            return self.respond(202, b'{"id":"task-1"}')
        return self.respond(404)

    def do_DELETE(self):
        self.record_auth()
        type(self).requests.append(("DELETE", self.path, None))
        if type(self).mode in ("success", "transient_404", "persistent_404"):
            type(self)._deleted = True
            return self.respond(202, json.dumps({
                "spec": {"id": "instance-1"},
                "requestId": "del-1",
                "phase": "Deleting"
            }).encode())
        return self.respond(500)


class ScriptMockTests(unittest.TestCase):
    def run_script(self, mode, existing_output=False, auth_mode="local"):
        API.mode = mode
        API.auth_mode = auth_mode
        API.requests = []
        API.authorization_headers = []
        API.task_status_gets = 0
        API._deleted = False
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
                "AH_TOKEN": "mock-token" if auth_mode != "none" else "",
                "AUTH_MODE": auth_mode,
                "SAVED_CONFIG_NAME": "my-saved-config",
                "LLM_ENV_CREDENTIAL_ID": "credential-1",
                "LLM_BASE_URL": "https://gateway.example.invalid/v1",
                "LLM_MODEL": "mock-model",
                "INSTANCE_NAME": "mock-instance",
                "OUTPUT_FILE": str(output),
                "TASK_INSTRUCTIONS": "mock task",
            })
            result = subprocess.run(["sh", "-c", SCRIPT], cwd=directory, env=env, capture_output=True, text=True, timeout=45)
            output_data = output.read_text() if output.exists() else None
        server.shutdown()
        server.server_close()
        return result, output_data, list(API.requests)

    def test_success_and_persisted_output(self):
        result, output, requests = self.run_script("success")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(output, "mock task output")
        create = next(item[2] for item in requests if item[0] == "POST" and item[1] == "/api/instances")
        self.assertEqual(create["restoreConfigFromId"], "alice-config")
        self.assertEqual(create["envCredentialIds"], ["credential-1"])
        self.assertEqual(create["llmBaseUrl"], "https://gateway.example.invalid/v1")
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true", None), requests)
        self.assertIn(("GET", "/api/instances/instance-1", None), requests)

    def test_transient_task_404_retries_then_succeeds(self):
        result, output, requests = self.run_script("transient_404")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(output, "mock task output")
        self.assertEqual(API.task_status_gets, 2)
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true", None), requests)

    def test_persistent_task_404_fails_and_cleans_up(self):
        result, output, requests = self.run_script("persistent_404")
        self.assertNotEqual(result.returncode, 0)
        self.assertIsNone(output)
        self.assertEqual(API.task_status_gets, 11)
        self.assertIn("remained unavailable (HTTP 404) after 10 retries", result.stderr)
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true", None), requests)
        self.assertTrue(API._deleted)
        self.assertNotIn("Manually run:", result.stderr)
        self.assertNotIn(("GET", "/api/instances/instance-1/tasks/task-1/output", None), requests)

    def test_task_failure_cleans_up_without_output(self):
        result, output, requests = self.run_script("failure")
        self.assertNotEqual(result.returncode, 0)
        self.assertIsNone(output)
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true", None), requests)
        self.assertIn("Manually run:", result.stderr)
        self.assertNotIn(("GET", "/api/instances/instance-1/tasks/task-1/output", None), requests)

    def test_existing_output_is_not_overwritten(self):
        result, output, requests = self.run_script("success", existing_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(output, "keep-me")
        self.assertFalse(any(item[0] == "POST" and item[1] == "/api/instances" for item in requests))

    def test_ambiguous_owned_configs_are_rejected_before_create(self):
        result, output, requests = self.run_script("ambiguous")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(item[0] == "POST" and item[1] == "/api/instances" for item in requests))
        self.assertIsNone(output)

    def test_none_mode_success_with_persisted_output(self):
        result, output, requests = self.run_script("success", auth_mode="none")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(output, "mock task output")
        create = next(item[2] for item in requests if item[0] == "POST" and item[1] == "/api/instances")
        self.assertEqual(create["restoreConfigFromId"], "alice-config")
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true", None), requests)
        self.assertIn(("GET", "/api/instances/instance-1", None), requests)

    def test_none_mode_failure_cleanup(self):
        result, output, requests = self.run_script("failure", auth_mode="none")
        self.assertNotEqual(result.returncode, 0)
        self.assertIsNone(output)
        self.assertIn(("DELETE", "/api/instances/instance-1?confirm=true", None), requests)
        self.assertNotIn(("GET", "/api/instances/instance-1/tasks/task-1/output", None), requests)

    def test_none_mode_no_auth_headers_sent(self):
        result, output, requests = self.run_script("success", auth_mode="none")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        for method, path, auth in API.authorization_headers:
            self.assertIsNone(auth, f"Authorization header present on {method} {path}")

    def test_local_mode_auth_headers_present(self):
        result, output, requests = self.run_script("success", auth_mode="local")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        for method, path, auth in API.authorization_headers:
            self.assertIsNotNone(auth, f"Missing Authorization header on {method} {path}")
            self.assertIn("Bearer", auth)


if __name__ == "__main__":
    unittest.main(verbosity=2)
