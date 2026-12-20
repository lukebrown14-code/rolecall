import json
from pathlib import Path
import subprocess
import sys
import tempfile
import tomllib
import unittest


class CodexHandoff(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        (self.root / "python3").symlink_to(sys.executable)
        self.request = dict(workspace=str(self.root / 'a "quote" $(false)'),
                            application="jobs/123", task="assess-fit")
        self.cli = self.root / "codex"
        self.cli.write_text(f"""#!{sys.executable}
import json, os, sys
with open(os.environ["TRACE"], "w") as f:
    json.dump(sys.argv[1:], f)
print(os.environ["RESULT"])
sys.exit(int(os.environ["EXIT"]))
""")
        self.cli.chmod(0o700)
        self.trace = self.root / "trace"

    def launch(self, result='{"event":"completed"}', code=0):
        return subprocess.run(
            [Path(__file__).resolve().parent.parent / "codex-handoff", "--rolecall-handoff-v1"],
            input=json.dumps(self.request) + "\n", text=True, capture_output=True,
            env=dict(PATH=str(self.root), TRACE=str(self.trace), RESULT=result, EXIT=str(code)),
            timeout=5)

    def test_selected_application_and_mcp_server(self):
        run = self.launch()
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([json.loads(line)["event"] for line in run.stdout.splitlines()],
                         ["running", "completed"])
        args = json.loads(self.trace.read_text())
        self.assertEqual(args[0], "exec")
        self.assertIn("jobs/123", args[-1])
        self.assertIn("set_fit", args[-1])
        self.assertNotIn(self.request["workspace"], args[-1])
        server = tomllib.loads(args[args.index("-c")+1])["mcp_servers"]["rolecall"]
        self.assertEqual(server["command"], "rolecall")
        self.assertEqual(server["args"], ["mcp", "--dir", self.request["workspace"]])
        self.assertTrue(server["required"])
        self.assertEqual(args[args.index("--sandbox")+1], "read-only")
        self.assertIn("shell_tool", args)

    def test_workspace_path_round_trips_through_toml(self):
        self.request["workspace"] = str(self.root / 'résumé-📁-\x7f')
        run = self.launch()
        self.assertEqual(run.returncode, 0, run.stderr)
        args = json.loads(self.trace.read_text())
        server = tomllib.loads(args[args.index("-c") + 1])["mcp_servers"]["rolecall"]
        self.assertEqual(server["args"], ["mcp", "--dir", self.request["workspace"]])

    def test_invalid_request_never_starts_codex(self):
        for key, value in (("workspace", "relative"), ("application", ""), ("task", "send")):
            with self.subTest(key=key):
                original = self.request[key]
                self.request[key] = value
                self.assertNotEqual(self.launch().returncode, 0)
                self.assertFalse(self.trace.exists())
                self.request[key] = original

    def test_cli_failure_is_not_retried_or_reported_as_success(self):
        run = self.launch("", 9)
        self.assertEqual(run.returncode, 9)
        self.assertNotIn("completed", run.stdout)

    def test_document_tasks_limit_writes_to_documents(self):
        for task, kind in (("draft-documents", "cover-letter"),
                           ("draft-follow-up", "follow-up")):
            with self.subTest(task=task):
                self.request["task"] = task
                run = self.launch('{"event":"answer"}')
                self.assertEqual(run.stdout.splitlines()[-1], '{"event":"answer"}')
                args = json.loads(self.trace.read_text())
                self.assertIn(kind, args[-1])
                self.assertIn("write_document", args[-1])
                self.assertNotIn("set_fit", args[args.index("-c")+1])

    def test_interview_preparation_is_limited_to_event_history(self):
        self.request["task"] = "prepare-interview"
        self.assertEqual(self.launch().returncode, 0)
        args = json.loads(self.trace.read_text())
        server = tomllib.loads(args[args.index("-c") + 1])["mcp_servers"]["rolecall"]
        self.assertEqual(set(server["enabled_tools"]), {
            "get_application", "read_application_file", "list_application_events",
            "list_interview_preparation", "save_interview_preparation",
        })
        self.assertIn("event_revision", args[-1])
        self.assertIn("earlier round feedback", args[-1])
        self.assertIn("evidence gap", args[-1])

    def test_draft_documents_respects_the_cover_letter_requirement(self):
        self.request["task"] = "draft-documents"
        self.assertEqual(self.launch().returncode, 0)
        prompt = json.loads(self.trace.read_text())[-1]
        self.assertIn("meta.cover_letter_requirement", prompt)
        self.assertIn("required or requested", prompt)
        self.assertIn("omitted, save only the resume", prompt)
        self.assertIn("unclear, return an answer event before writing", prompt)

    def test_unavailable_codex_leaves_handoff_incomplete(self):
        self.cli.rename(self.root / "offline")
        run = self.launch()
        self.assertNotEqual(run.returncode, 0)
        self.assertNotIn("completed", run.stdout)
