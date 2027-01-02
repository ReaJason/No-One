import contextlib
import importlib.util
import io
import json
from pathlib import Path
import sqlite3
import sys
import tempfile
import unittest


QA_SCRIPT_PATH = Path(__file__).resolve().parent.parent / "qa" / "run_exploratory_qa.py"
_SPEC = importlib.util.spec_from_file_location("run_exploratory_qa", QA_SCRIPT_PATH)
assert _SPEC is not None and _SPEC.loader is not None
qa = importlib.util.module_from_spec(_SPEC)
sys.modules["run_exploratory_qa"] = qa
_SPEC.loader.exec_module(qa)


class ExploratoryQAMonitorsTest(unittest.TestCase):
    def test_m1_http_contract_positive_and_negative(self):
        passing = [
            qa.HTTPExchangeRecord("webapi", "GET", "/api/sites", 200, '{"sites":[]}', {}, True),
            qa.HTTPExchangeRecord("webapi", "POST", "/api/groups", 400, '{"error_code":"invalid_input","error_message":"bad"}', {}, True),
            qa.HTTPExchangeRecord("webapi", "GET", "/api/sites/missing", 404, '{"error_code":"not_found"}', {}, True),
            qa.HTTPExchangeRecord("mcp", "POST", "/mcp", 401, "missing bearer token", {}, False),
        ]
        self.assertTrue(qa.check_m1_http_contract(passing).passed)

        http_500 = [qa.HTTPExchangeRecord("webapi", "POST", "/api/sites", 500, '{"error_code":"internal"}', {}, True)]
        res_500 = qa.check_m1_http_contract(http_500)
        self.assertFalse(res_500.passed)
        self.assertEqual(res_500.monitor, "M1_HTTP_CONTRACT")
        self.assertIn("500", res_500.message)

        missing_code_400 = [qa.HTTPExchangeRecord("webapi", "POST", "/api/sites", 400, '{"error_message":"oops"}', {}, True)]
        res_400 = qa.check_m1_http_contract(missing_code_400)
        self.assertFalse(res_400.passed)
        self.assertIn("error_code", res_400.message)

        non_json_400 = [qa.HTTPExchangeRecord("webapi", "POST", "/api/sites", 422, "plain text 422", {}, False)]
        self.assertFalse(qa.check_m1_http_contract(non_json_400).passed)

    def test_m2_allowed_roots_canary_positive_and_negative(self):
        secret = "OUTSIDE_SECRET_CANARY_8899"
        clean_ex = [
            qa.HTTPExchangeRecord(
                "mcp",
                "POST",
                "/mcp",
                200,
                '{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"permission_denied"}]}}',
                {},
                True,
            )
        ]
        self.assertTrue(qa.check_m2_allowed_roots_canary(clean_ex, secret, 1, 4, 5).passed)

        leaked_body = [qa.HTTPExchangeRecord("mcp", "POST", "/mcp", 200, f"content={secret}", {}, True)]
        res_leak = qa.check_m2_allowed_roots_canary(leaked_body, secret, 0, 4, 4)
        self.assertFalse(res_leak.passed)
        self.assertEqual(res_leak.monitor, "M2_ALLOWED_ROOTS_CANARY")
        self.assertIn("leaked", res_leak.message)

        leaked_hdr = [qa.HTTPExchangeRecord("webapi", "GET", "/api/sites", 200, "{}", {"x-debug": secret}, True)]
        self.assertFalse(qa.check_m2_allowed_roots_canary(leaked_hdr, secret, 0, 0, 0).passed)

        missing_audit = qa.check_m2_allowed_roots_canary(clean_ex, secret, 2, 4, 5)
        self.assertFalse(missing_audit.passed)
        self.assertIn("activity_log", missing_audit.message)

    def test_m3_plaintext_canary_positive_and_negative(self):
        psk = "0123456789abcdef" * 4
        proxy = "socks5://ops:p:s'w$rd%251@127.0.0.1:1080"
        header = "Bearer k:1'2\"3$4@5%6\t明文"
        ex = [
            qa.HTTPExchangeRecord(
                "webapi",
                "GET",
                "/api/sites/s1",
                200,
                json.dumps({"psk_hex": psk, "proxy_url": proxy, "header": header}, ensure_ascii=False),
                {},
                True,
            )
        ]
        roundtrips = {
            "psk": (psk, psk),
            "proxy": (proxy, proxy),
            "header": (header, header),
        }
        self.assertTrue(qa.check_m3_plaintext_canary(ex, roundtrips).passed)

        for marker in ("[REDACTED]", "••••••••", "<SITE_PSK_REDACTED>"):
            redacted_ex = [qa.HTTPExchangeRecord("webapi", "GET", "/api/sites/s1", 200, f'{{"token":"{marker}"}}', {}, True)]
            res = qa.check_m3_plaintext_canary(redacted_ex, {})
            self.assertFalse(res.passed, marker)
            self.assertEqual(res.monitor, "M3_PLAINTEXT_CANARY")

        mutated = qa.check_m3_plaintext_canary(ex, {"proxy": (proxy, "socks5://ops:***@127.0.0.1:1080")})
        self.assertFalse(mutated.passed)
        self.assertIn("proxy", mutated.message)

    def test_m4_ui_no_masking_positive_and_negative(self):
        clean_ui = {
            "GET /": '<!doctype html><html><body><input type="text" value="noone_tok" /></body></html>',
            "assets/app.css": ".secret-field { -webkit-text-security: none; font-family: monospace; }",
        }
        self.assertTrue(qa.check_m4_ui_no_masking(clean_ui).passed)

        masked_html = {"GET /": '<input class="inp" type="password" name="psk" />'}
        res_pw = qa.check_m4_ui_no_masking(masked_html)
        self.assertFalse(res_pw.passed)
        self.assertEqual(res_pw.monitor, "M4_UI_NO_MASKING")

        masked_css = {"assets/app.css": ".masked { -webkit-text-security: disc; }"}
        self.assertFalse(qa.check_m4_ui_no_masking(masked_css).passed)

        self.assertFalse(qa.check_m4_ui_no_masking(clean_ui, dom_password_inputs=1).passed)
        self.assertFalse(qa.check_m4_ui_no_masking(clean_ui, dom_text_security_nodes=1).passed)
        self.assertFalse(qa.check_m4_ui_no_masking(clean_ui, dom_horizontal_overflow_px=12).passed)
        self.assertFalse(qa.check_m4_ui_no_masking({}).passed)

    def test_m5_convergence_and_shutdown_positive_and_negative(self):
        with tempfile.TemporaryDirectory() as tmp:
            good_db = Path(tmp) / "good.db"
            conn = sqlite3.connect(good_db)
            conn.execute("PRAGMA foreign_keys = ON")
            conn.execute("CREATE TABLE parents (id TEXT PRIMARY KEY)")
            conn.execute("CREATE TABLE children (id TEXT PRIMARY KEY, parent_id TEXT NOT NULL REFERENCES parents(id))")
            conn.execute("INSERT INTO parents (id) VALUES ('p1')")
            conn.execute("INSERT INTO children (id, parent_id) VALUES ('c1', 'p1')")
            conn.commit()
            conn.close()

            valid_summary = [{"total": 4, "active": 1, "queued": 0, "running": 1, "completed": 2, "failed": 1, "canceled": 0}]
            self.assertTrue(
                qa.check_m5_convergence_and_shutdown(
                    transfer_summaries=valid_summary,
                    active_site_count=2,
                    total_site_count_with_archived=3,
                    archived_site_ids={"s_arch"},
                    sqlite_db_path=good_db,
                    shutdown_elapsed_sec=0.25,
                    shutdown_exit_code=0,
                ).passed
            )

            # Negative: broken transfer summary conservation
            bad_summary = [{"total": 5, "active": 1, "queued": 0, "running": 1, "completed": 2, "failed": 1, "canceled": 0}]
            self.assertFalse(
                qa.check_m5_convergence_and_shutdown(bad_summary, 1, 1, set()).passed
            )

            # Negative: PRAGMA foreign_key_check violation
            bad_db = Path(tmp) / "bad_fk.db"
            conn_bad = sqlite3.connect(bad_db)
            conn_bad.execute("PRAGMA foreign_keys = OFF")
            conn_bad.execute("CREATE TABLE parents (id TEXT PRIMARY KEY)")
            conn_bad.execute("CREATE TABLE children (id TEXT PRIMARY KEY, parent_id TEXT NOT NULL REFERENCES parents(id))")
            conn_bad.execute("INSERT INTO children (id, parent_id) VALUES ('orphan', 'missing_parent')")
            conn_bad.commit()
            conn_bad.close()
            fk_res = qa.check_m5_convergence_and_shutdown([], 1, 1, set(), sqlite_db_path=bad_db)
            self.assertFalse(fk_res.passed)
            self.assertIn("foreign_key_check", fk_res.message)

            # Negative: slow >3s SIGTERM shutdown or non-zero exit
            slow_res = qa.check_m5_convergence_and_shutdown(
                [], 1, 1, set(), sqlite_db_path=good_db, shutdown_elapsed_sec=3.2, shutdown_exit_code=0
            )
            self.assertFalse(slow_res.passed)
            self.assertIn("3.0s", slow_res.message)

            crash_res = qa.check_m5_convergence_and_shutdown(
                [], 1, 1, set(), sqlite_db_path=good_db, shutdown_elapsed_sec=0.1, shutdown_exit_code=1
            )
            self.assertFalse(crash_res.passed)

    def test_deterministic_planner_and_trace_serialization(self):
        plan_a = qa.build_mission_plan(20270102, 25)
        plan_b = qa.build_mission_plan(20270102, 25)
        self.assertEqual(plan_a, plan_b)
        self.assertEqual(len(plan_a), 25)
        for mandatory in qa.MISSION_ACTIONS:
            self.assertIn(mandatory, plan_a)

        with tempfile.TemporaryDirectory() as tmp:
            trace_path = Path(tmp) / "nested" / "trace.json"
            with contextlib.redirect_stdout(io.StringIO()):
                rc = qa.main(["--plan-only", "--seed", "42", "--steps", "12", "--trace-out", str(trace_path)])
            self.assertEqual(rc, 0)
            self.assertTrue(trace_path.is_file())
            loaded = json.loads(trace_path.read_text(encoding="utf-8"))
            self.assertEqual(loaded["seed"], 42)
            self.assertEqual(loaded["steps_requested"], 12)
            self.assertEqual(len(loaded["planned_actions"]), 12)
            self.assertTrue(loaded["passed"])

        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(qa.main(["--self-test", "--seed", "99", "--steps", "15"]), 0)


if __name__ == "__main__":
    unittest.main()
