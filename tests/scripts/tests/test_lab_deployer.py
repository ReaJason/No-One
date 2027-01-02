from __future__ import annotations

import base64
import json
import sys
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
SCRIPTS_DIR = REPO_ROOT / "tests" / "scripts"
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

import lab_deployer  # noqa: E402


class TestLabDeployer(unittest.TestCase):
    def setUp(self) -> None:
        self.temp = tempfile.TemporaryDirectory(prefix="lab-deployer-test-")
        self.base = Path(self.temp.name)
        self.runtime_dir = self.base / "runtime"
        self.win_state_dir = self.base / "windows-lab"
        self.runtime_dir.mkdir(parents=True, exist_ok=True)
        self.win_state_dir.mkdir(parents=True, exist_ok=True)

        def fake_compiler(_repo_root: Path, cs_path: Path, out_dir: Path) -> Path:
            out_dir.mkdir(parents=True, exist_ok=True)
            dll_path = out_dir / "NoOneMiddleware.dll"
            dll_path.write_bytes(b"MZ-FAKE-DLL:" + cs_path.read_bytes())
            return dll_path

        self.config = lab_deployer.DeployerConfig(
            repo_root=REPO_ROOT,
            runtime_dir=self.runtime_dir,
            compose_file=self.base / "nonexistent-compose.yaml",
            windows_state_dir=self.win_state_dir,
            dotnet_compiler=fake_compiler,
            probe_timeout=0.05,
        )
        self.deployer = lab_deployer.LabDeployer(self.config)

    def tearDown(self) -> None:
        self.temp.cleanup()

    def test_validate_bind_host_enforces_loopback_by_default(self) -> None:
        self.assertEqual(lab_deployer.validate_bind_host("127.0.0.1"), "127.0.0.1")
        self.assertEqual(lab_deployer.validate_bind_host("localhost"), "localhost")
        self.assertEqual(lab_deployer.validate_bind_host("::1"), "::1")
        with self.assertRaises(lab_deployer.DeployerError):
            lab_deployer.validate_bind_host("0.0.0.0")
        with self.assertRaises(lab_deployer.DeployerError):
            lab_deployer.validate_bind_host("192.168.1.10")
        self.assertEqual(lab_deployer.validate_bind_host("0.0.0.0", allow_non_loopback=True), "0.0.0.0")

    def test_validate_filename_rejects_traversal_and_baseline_overwrite(self) -> None:
        self.assertEqual(lab_deployer.validate_filename("noone.php", (".php",)), "noone.php")
        for bad in ("../evil.php", "sub/noone.php", r"sub\noone.php", "noone.txt", "index.php", "bad\x00.php", ""):
            with self.assertRaises(lab_deployer.DeployerError, msg=f"expected rejection for {bad!r}"):
                lab_deployer.validate_filename(bad, (".php",))

    def test_deploy_and_undeploy_php_java_node_dotnet_and_internal(self) -> None:
        php_res = self.deployer.deploy("linux-php-fpm", "noone.php", b"<?php echo 'ok'; ?>")
        self.assertTrue(php_res["ok"])
        self.assertEqual(php_res["endpoints"]["http"], "http://127.0.0.1:28081/noone.php")
        self.assertEqual((self.runtime_dir / "php" / "web" / "noone.php").read_bytes(), b"<?php echo 'ok'; ?>")

        jsp_res = self.deployer.deploy("linux-tomcat85-jdk8", "custom.jspx", b"<jsp:root/>")
        self.assertEqual(jsp_res["endpoints"]["http"], "http://127.0.0.1:28083/custom.jspx")
        self.assertTrue((self.runtime_dir / "java8" / "web" / "custom.jspx").is_file())

        node_res = self.deployer.deploy("linux-node22-cjs", "custom.js", b"module.exports = () => {};")
        self.assertEqual(node_res["filename"], "noone-middleware.js")
        self.assertTrue((self.runtime_dir / "node" / "deploy" / "noone-middleware.js").is_file())

        dotnet_res = self.deployer.deploy("linux-aspnet8", "NoOneMiddleware.cs", b"public class Test {}")
        self.assertEqual(dotnet_res["filename"], "NoOneMiddleware.dll")
        dll_data = (self.runtime_dir / "dotnet" / "deploy" / "NoOneMiddleware.dll").read_bytes()
        self.assertEqual(dll_data, b"MZ-FAKE-DLL:public class Test {}")

        internal_res = self.deployer.deploy("internal-pivot-php", "noone.php", b"<?php echo 'internal'; ?>")
        self.assertEqual(internal_res["endpoints"]["internal_http"], "http://internal-target.lab:8080/noone.php")

        # Baseline files must survive undeploy
        baseline = self.runtime_dir / "php" / "web" / "index.php"
        baseline.write_text("<?php echo 'baseline'; ?>", encoding="utf-8")
        undep = self.deployer.undeploy("linux-php-fpm")
        self.assertEqual(undep["removed"], ["noone.php"])
        self.assertTrue(baseline.is_file())
        self.assertFalse((self.runtime_dir / "php" / "web" / "noone.php").exists())

    def test_catalog_includes_windows_tier0_manifest_entries(self) -> None:
        manifest = {
            "version": 1,
            "sites": [
                {
                    "id": "192-0-2-10-8085-iis-classic-asp-x64",
                    "name": "iis-classic-asp-x64",
                    "host": "192.0.2.10",
                    "port": 8085,
                    "runtime": "asp",
                    "profile": "standalone",
                    "business_url": "http://192.0.2.10:8085/business.asp",
                    "endpoint": "http://192.0.2.10:8085/noone.asp",
                }
            ],
        }
        (self.win_state_dir / "tier0-manifest.json").write_text(json.dumps(manifest), encoding="utf-8")
        cat = self.deployer.catalog()
        linux_ids = {entry["target_id"] for entry in cat["linux_targets"]}
        self.assertIn("linux-tomcat85-jdk8", linux_ids)
        self.assertIn("linux-node22-esm", linux_ids)
        self.assertIn("linux-audit", linux_ids)
        self.assertIn("internal-pivot-php", linux_ids)
        self.assertEqual(len(cat["windows_targets"]), 1)
        self.assertEqual(cat["windows_targets"][0]["runtime"], "asp")
        self.assertEqual(cat["outbound_proxies"]["http"], "http://labproxy:labproxy123@127.0.0.1:28888")

    def test_public_host_rewrites_linux_urls_for_remote_lab(self) -> None:
        remote_deployer = lab_deployer.LabDeployer(
            lab_deployer.DeployerConfig(
                repo_root=REPO_ROOT,
                public_host="192.168.31.59",
                runtime_dir=self.runtime_dir,
                compose_file=self.base / "nonexistent-compose.yaml",
                windows_state_dir=self.win_state_dir,
                probe_timeout=0.05,
            )
        )
        cat = remote_deployer.catalog()
        self.assertEqual(cat["public_host"], "192.168.31.59")
        by_id = {entry["target_id"]: entry for entry in cat["linux_targets"]}
        self.assertEqual(by_id["linux-tomcat10-jdk17"]["business_url"], "http://192.168.31.59:28082/index.jsp")
        self.assertEqual(by_id["linux-tomcat10-jdk17"]["default_endpoints"]["https_mtls"], "https://192.168.31.59:28446/noone.jsp")
        self.assertEqual(by_id["internal-pivot-php"]["business_url"], "http://internal-target.lab:8080/")
        self.assertEqual(cat["gateways"]["mtls_url"], "https://192.168.31.59:28446/")
        self.assertEqual(cat["outbound_proxies"]["socks5"], "socks5://labproxy:labproxy123@192.168.31.59:28889")

        deployed = remote_deployer.deploy("linux-php-fpm", "remote.php", b"<?php echo 1; ?>")
        self.assertEqual(deployed["endpoints"]["http"], "http://192.168.31.59:28081/remote.php")

    def test_http_server_round_trip(self) -> None:
        server = lab_deployer.make_http_server(self.deployer, "127.0.0.1", 0)
        port = server.server_address[1]
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        try:
            with opener.open(f"http://127.0.0.1:{port}/healthz", timeout=5) as resp:
                self.assertEqual(resp.status, 200)
                health = json.loads(resp.read().decode("utf-8"))
                self.assertTrue(health["ok"])

            with opener.open(f"http://127.0.0.1:{port}/api/v1/catalog", timeout=5) as resp:
                self.assertEqual(resp.status, 200)
                cat = json.loads(resp.read().decode("utf-8"))
                self.assertGreaterEqual(len(cat["linux_targets"]), 8)

            payload = json.dumps(
                {
                    "target_id": "linux-php-fpm",
                    "filename": "probe.php",
                    "content_base64": base64.b64encode(b"<?php echo 'via-http'; ?>").decode("ascii"),
                }
            ).encode("utf-8")
            req = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/deploy",
                data=payload,
                headers={"Content-Type": "application/json"},
                method="POST",
            )
            with opener.open(req, timeout=5) as resp:
                self.assertEqual(resp.status, 200)
                deployed = json.loads(resp.read().decode("utf-8"))
                self.assertTrue(deployed["ok"])
                self.assertEqual(deployed["endpoints"]["http"], "http://127.0.0.1:28081/probe.php")

            bad_req = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/deploy",
                data=json.dumps({"target_id": "linux-php-fpm", "filename": "../bad.php", "content": "x"}).encode(),
                headers={"Content-Type": "application/json"},
                method="POST",
            )
            with self.assertRaises(urllib.error.HTTPError) as ctx:
                opener.open(bad_req, timeout=5)
            self.assertEqual(ctx.exception.code, 400)
            ctx.exception.close()

            undep_req = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/undeploy",
                data=json.dumps({"target_id": "linux-php-fpm", "filename": "probe.php"}).encode(),
                headers={"Content-Type": "application/json"},
                method="POST",
            )
            with opener.open(undep_req, timeout=5) as resp:
                self.assertEqual(resp.status, 200)
                undep = json.loads(resp.read().decode("utf-8"))
                self.assertEqual(undep["removed"], ["probe.php"])
        finally:
            server.shutdown()
            server.server_close()
            thread.join(timeout=5)


if __name__ == "__main__":
    unittest.main()
