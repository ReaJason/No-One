import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[3]
WINDOWS_LAB_DIR = REPO_ROOT / "tests" / "scripts" / "windows-lab"
if str(WINDOWS_LAB_DIR) not in sys.path:
    sys.path.insert(0, str(WINDOWS_LAB_DIR))

import host_prepare
import lab as lab_cli
import lab_manifest
import ssh_transport


class TestWindowsLab(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="windows-lab-test-")
        self.base = Path(self.temp.name)
        self._saved_env = {
            key: os.environ.get(key)
            for key in (
                "NOONE_WINDOWS_LAB_ENV_FILE",
                "NOONE_WINDOWS_LAB_HOSTS",
                "NOONE_WINDOWS_LAB_USER",
                "NOONE_WINDOWS_LAB_PASSWORD",
            )
        }
        for key in self._saved_env:
            os.environ.pop(key, None)

    def tearDown(self):
        for key, value in self._saved_env.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value
        self.temp.cleanup()

    def test_split_hosts_and_validation(self):
        self.assertEqual(
            lab_manifest.split_hosts("10.0.0.1, 10.0.0.2\nwin-lab-03:22"),
            ["10.0.0.1", "10.0.0.2", "win-lab-03:22"],
        )
        with self.assertRaises(lab_manifest.LabError):
            lab_manifest.split_hosts("10.0.0.1;whoami")

    def test_load_config_from_env_file_and_env_overrides(self):
        env_file = self.base / "local_win_env"
        env_file.write_text(
            "\ufeff# Windows lab credentials\n"
            "hosts: 192.168.10.11, 192.168.10.12\n"
            "username = Administrator\n"
            "password: P@ssword=123\n",
            encoding="utf-8",
        )
        os.environ["NOONE_WINDOWS_LAB_ENV_FILE"] = str(env_file)

        cfg = lab_manifest.load_config()
        self.assertEqual(cfg.hosts, ("192.168.10.11", "192.168.10.12"))
        self.assertEqual(cfg.user, "Administrator")
        self.assertEqual(cfg.password, "P@ssword=123")

        os.environ["NOONE_WINDOWS_LAB_HOSTS"] = "10.1.2.3"
        os.environ["NOONE_WINDOWS_LAB_USER"] = "LabAdmin"
        cfg_override = lab_manifest.load_config()
        self.assertEqual(cfg_override.hosts, ("10.1.2.3",))
        self.assertEqual(cfg_override.user, "LabAdmin")
        self.assertEqual(cfg_override.password, "P@ssword=123")

    def test_load_config_missing_fields_raise_lab_error(self):
        os.environ["NOONE_WINDOWS_LAB_ENV_FILE"] = str(self.base / "nonexistent")
        with self.assertRaisesRegex(lab_manifest.LabError, "no Windows lab hosts"):
            lab_manifest.load_config()

        os.environ["NOONE_WINDOWS_LAB_HOSTS"] = "10.1.2.3"
        with self.assertRaisesRegex(lab_manifest.LabError, "user is missing"):
            lab_manifest.load_config()

        os.environ["NOONE_WINDOWS_LAB_USER"] = "Administrator"
        with self.assertRaisesRegex(lab_manifest.LabError, "password is missing"):
            lab_manifest.load_config()

    def test_ps_quote_remote_path_and_tunnel_destination(self):
        self.assertEqual(lab_manifest.ps_quote("a'b'c"), "'a''b''c'")
        self.assertEqual(lab_manifest.remote_path("scripts", "provision.ps1"), r"C:\noone-lab\scripts\provision.ps1")
        self.assertEqual(ssh_transport.format_tunnel_destination("10.0.0.5", 8081), "10.0.0.5:8081")
        self.assertEqual(ssh_transport.format_tunnel_destination("fe80::1", 8081), "[fe80::1]:8081")
        self.assertEqual(ssh_transport.format_tunnel_destination("[fe80::1]", 8081), "[fe80::1]:8081")

    def test_parse_marked_json_handles_bom_crlf_and_errors(self):
        raw = (
            "noise before\r\n"
            f"{lab_manifest.RESULT_BEGIN}\r\n"
            '\ufeff{"ok": true, "os_build": 20348}\r\n'
            f"{lab_manifest.RESULT_END}\r\n"
            "trailing noise"
        )
        parsed = lab_manifest.parse_marked_json(raw)
        self.assertEqual(parsed, {"ok": True, "os_build": 20348})

        with self.assertRaisesRegex(lab_manifest.LabError, "markers are missing"):
            lab_manifest.parse_marked_json("no markers here")

        with self.assertRaisesRegex(lab_manifest.LabError, "does not contain a JSON object"):
            lab_manifest.parse_marked_json(f"{lab_manifest.RESULT_BEGIN}\nnot json\n{lab_manifest.RESULT_END}")

        with self.assertRaisesRegex(lab_manifest.LabError, "JSON is invalid"):
            lab_manifest.parse_marked_json(f"{lab_manifest.RESULT_BEGIN}\n{{bad}}\n{lab_manifest.RESULT_END}")

    def test_write_json_is_atomic_and_leaves_no_temp_files(self):
        target = self.base / "nested" / "manifest.json"
        payload = {"version": 1, "sites": [{"id": "s1", "name": "iis-ashx-v4"}]}
        lab_manifest.write_json(target, payload)
        self.assertEqual(lab_manifest.read_json(target), payload)
        self.assertEqual([p.name for p in target.parent.iterdir()], ["manifest.json"])

        updated = {"version": 1, "sites": [{"id": "s2", "name": "aspnet-core-inprocess"}]}
        lab_manifest.write_json(target, updated)
        self.assertEqual(lab_manifest.read_json(target), updated)
        self.assertEqual([p.name for p in target.parent.iterdir()], ["manifest.json"])

    def test_site_specs_selection_and_unavailable_reasons(self):
        full_host = {
            "iis_features": {
                "Web-Asp-Net45": "Installed",
                "Web-Asp-Net": "Installed",
                "Web-Net-Ext": "Installed",
            },
            "netfx3_state": "Enabled",
            "ancm_v2_installed": True,
            "dotnet_runtimes": ["Microsoft.AspNetCore.App 8.0.14 [C:\\Program Files\\dotnet\\shared]"],
        }
        specs, unavailable = host_prepare.site_specs(full_host)
        self.assertEqual(
            [s["name"] for s in specs],
            ["iis-ashx-v4", "iis-ashx-v2", "aspnet-core-inprocess", "aspnet-core-outofprocess"],
        )
        self.assertEqual(unavailable, [])

        empty_specs, empty_unavailable = host_prepare.site_specs({})
        self.assertEqual(empty_specs, [])
        self.assertEqual(len(empty_unavailable), 4)

    def test_site_specs_tier0_extensions_and_baseline_filter(self):
        tier0_host = {
            "iis_features": {
                "Web-Asp-Net45": "Installed",
                "Web-Asp-Net": "Installed",
                "Web-Net-Ext": "Installed",
                "Web-ASP": "Installed",
            },
            "netfx3_state": "Enabled",
            "ancm_v2_installed": True,
            "dotnet_runtimes": ["Microsoft.AspNetCore.App 8.0.14 [C:\\Program Files\\dotnet\\shared]"],
        }
        specs, unavailable = host_prepare.site_specs(tier0_host, include_tier0=True)
        self.assertEqual(
            [s["name"] for s in specs],
            [
                "iis-ashx-v4",
                "iis-ashx-v2",
                "aspnet-core-inprocess",
                "aspnet-core-outofprocess",
                "iis-classic-asp-x64",
                "iis-classic-asp-x86",
                "iis-webforms-ws-v4",
            ],
        )
        self.assertEqual(unavailable, [])
        by_name = {s["name"]: s for s in specs}
        self.assertEqual(by_name["iis-classic-asp-x64"]["runtime"], "asp")
        self.assertFalse(by_name["iis-classic-asp-x64"]["enable_32bit"])
        self.assertTrue(by_name["iis-classic-asp-x86"]["enable_32bit"])
        self.assertEqual(by_name["iis-webforms-ws-v4"]["site_mode"], "dotnet-webforms")

        missing_asp = dict(tier0_host)
        missing_asp["iis_features"] = {
            "Web-Asp-Net45": "Installed",
            "Web-Asp-Net": "Installed",
            "Web-Net-Ext": "Installed",
            "Web-ASP": "Available",
        }
        partial_specs, partial_unavail = host_prepare.site_specs(missing_asp, include_tier0=True)
        self.assertEqual(len(partial_specs), 5)
        self.assertEqual(
            [u["name"] for u in partial_unavail],
            ["iis-classic-asp-x64", "iis-classic-asp-x86"],
        )

    def test_resolve_deploy_action_by_extension_and_site_profile(self):
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "asp", "profile": "standalone"}, "noone.asp"), ("deploy-asp", False))
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "dotnet", "profile": "iis-aspx"}, "noone.aspx"), ("deploy-aspx", False))
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "dotnet", "profile": "iis-aspx"}, "noone.asmx"), ("deploy-asmx", False))
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "dotnet", "profile": "iis-ashx"}, "noone.ashx"), ("deploy-ashx", False))
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "dotnet", "profile": "aspnet-core"}, "NoOneMiddleware.dll"), ("deploy-middleware", False))
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "dotnet", "profile": "aspnet-core"}, "NoOneMiddleware.cs"), ("deploy-middleware", True))
        self.assertEqual(lab_cli.resolve_deploy_action({"runtime": "dotnet", "profile": "iis-aspx"}, "MyFilter.cs"), ("deploy-appcode", False))

    def test_tier0_cli_parser_flags(self):
        parser = lab_cli.build_parser()
        prep = parser.parse_args(["prepare", "--tier0"])
        self.assertTrue(prep.tier0)
        rst = parser.parse_args(["reset", "--tier0", "--target", "s1"])
        self.assertEqual(rst.command, "reset")
        self.assertTrue(rst.tier0)
        self.assertEqual(rst.target, ["s1"])

    def test_filter_and_tunnel_manifest_sites(self):
        manifest = {
            "version": 1,
            "hosts": [
                {"host": "10.0.0.1", "sites": []},
                {"host": "10.0.0.2", "sites": []},
            ],
            "sites": [
                {
                    "id": "10-0-0-1-8081-iis-ashx-v4",
                    "host": "10.0.0.1",
                    "port": 8081,
                    "endpoint": "http://10.0.0.1:8081/noone.ashx",
                    "business_url": "http://10.0.0.1:8081/business.txt",
                },
                {
                    "id": "10-0-0-2-8083-aspnet-core-inprocess",
                    "host": "10.0.0.2",
                    "port": 8083,
                    "endpoint": "http://10.0.0.2:8083/business",
                    "business_url": "http://10.0.0.2:8083/business",
                },
            ],
        }
        found = lab_manifest.find_site(manifest, "10-0-0-1-8081-iis-ashx-v4")
        self.assertEqual(found["port"], 8081)
        with self.assertRaises(lab_manifest.LabError):
            lab_manifest.find_site(manifest, "missing-site")

        filtered = lab_manifest.filter_manifest_sites(manifest, ["10-0-0-2-8083-aspnet-core-inprocess"])
        self.assertEqual([s["id"] for s in filtered["sites"]], ["10-0-0-2-8083-aspnet-core-inprocess"])
        self.assertEqual([h["host"] for h in filtered["hosts"]], ["10.0.0.2"])

        tunneled = lab_manifest.tunneled_manifest(
            filtered,
            {"10-0-0-2-8083-aspnet-core-inprocess": 54321},
        )
        self.assertEqual(tunneled["sites"][0]["endpoint"], "http://127.0.0.1:54321/business")
        self.assertEqual(tunneled["sites"][0]["business_url"], "http://127.0.0.1:54321/business")
        # Original manifest must remain unmodified
        self.assertEqual(filtered["sites"][0]["endpoint"], "http://10.0.0.2:8083/business")

    def test_parse_go_timeout_seconds_and_timeout_constants(self):
        self.assertGreater(lab_manifest.DOTNET_PUBLISH_TIMEOUT_SECONDS, 0)
        self.assertEqual(lab_manifest.parse_go_timeout_seconds("45m"), 45 * 60 + lab_manifest.GO_TEST_TIMEOUT_GRACE_SECONDS)
        self.assertEqual(lab_manifest.parse_go_timeout_seconds("1h30m"), 90 * 60 + lab_manifest.GO_TEST_TIMEOUT_GRACE_SECONDS)
        self.assertEqual(lab_manifest.parse_go_timeout_seconds("90s"), 90 + lab_manifest.GO_TEST_TIMEOUT_GRACE_SECONDS)
        self.assertEqual(lab_manifest.parse_go_timeout_seconds("0"), lab_manifest.DEFAULT_GO_TEST_TIMEOUT_SECONDS)
        self.assertEqual(lab_manifest.parse_go_timeout_seconds("invalid"), lab_manifest.DEFAULT_GO_TEST_TIMEOUT_SECONDS)

    def test_validate_windows_executable(self):
        missing = self.base / "missing.exe"
        with self.assertRaisesRegex(lab_manifest.LabError, "does not exist"):
            host_prepare.validate_windows_executable(missing)

        small = self.base / "small.exe"
        small.write_bytes(b"MZ" + b"\x00" * 100)
        with self.assertRaisesRegex(lab_manifest.LabError, "smaller than expected"):
            host_prepare.validate_windows_executable(small)

        bad_header = self.base / "bad.exe"
        with bad_header.open("wb") as handle:
            handle.write(b"NO")
            handle.truncate(10_000_001)
        with self.assertRaisesRegex(lab_manifest.LabError, "invalid header"):
            host_prepare.validate_windows_executable(bad_header)

        valid_exe = self.base / "valid.exe"
        with valid_exe.open("wb") as handle:
            handle.write(b"MZ")
            handle.truncate(10_000_001)
        host_prepare.validate_windows_executable(valid_exe)

    def test_cli_parser_and_help_invocation(self):
        parser = lab_cli.build_parser()
        args = parser.parse_args(["run", "--timeout", "15m", "--no-tunnel", "--site", "s1"])
        self.assertEqual(args.command, "run")
        self.assertEqual(args.timeout, "15m")
        self.assertTrue(args.no_tunnel)
        self.assertEqual(args.site, ["s1"])

        proc = subprocess.run(
            [sys.executable, str(WINDOWS_LAB_DIR / "lab.py"), "--help"],
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("provision", proc.stdout)
        self.assertIn("prepare", proc.stdout)
        self.assertIn("deploy", proc.stdout)
        self.assertIn("control", proc.stdout)
        self.assertIn("run", proc.stdout)


if __name__ == "__main__":
    unittest.main()
