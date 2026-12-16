import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as ET
import zipfile

ROOT = Path(__file__).resolve().parents[2]
MODULE_PATH = ROOT / "scripts" / "javagen_distribution.py"
SPEC = importlib.util.spec_from_file_location("javagen_distribution", MODULE_PATH)
javagen = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(javagen)

COORDINATES = (
    ("io.github.4ra1n", "class-obf", "1.10.1"),
    ("io.github.test", "memshell-party-server-spring-webflux", "3.4.0-SNAPSHOT"),
    ("io.github.test", "memshell-party-server-xxljob", "3.2.0"),
    ("io.github.test", "memshell-party-server-struts2", "3.0.0"),
)


def write_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + "\n", encoding="utf-8")


def snapshot(directory):
    return {
        str(path.relative_to(directory)): path.read_bytes()
        for path in sorted(directory.rglob("*")) if path.is_file()
    }


class DistributionTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="javagen-distribution-test-")
        self.base = Path(self.temp.name)
        self.root = self.base / "root"
        self.dist = self.root / "javagen-cli" / "build" / "javagen-dist"
        self.lib = self.dist / "lib"
        self.lib.mkdir(parents=True)
        (self.root / "internal" / "assets" / "dist").mkdir(parents=True)
        (self.root / "internal" / "assets" / "dist" / "NoOneConnector.class").write_bytes(b"connector")
        legal = self.root / "javagen-cli" / "legal"
        legal.mkdir(parents=True)
        (legal / "README.md").write_text("许可审查要求\n", encoding="utf-8")
        (self.dist / "javagen-cli.jar").write_bytes(b"cli")
        self.cache = self.base / "gradle-home"
        self.components = []
        self.lock_lines = []
        for group, name, version in COORDINATES:
            data = f"payload:{group}:{name}:{version}".encode()
            jar = self.lib / f"{name}-{version}.jar"
            with zipfile.ZipFile(jar, "w") as archive:
                info = zipfile.ZipInfo("META-INF/LICENSE", (1980, 1, 1, 0, 0, 0))
                info.external_attr = 0o644 << 16
                archive.writestr(info, b"Test license text\n")
                archive.writestr("payload.bin", data)
            coord = f"{group}:{name}:{version}"
            ref = f"pkg:maven/{group}/{name}@{version}?type=jar"
            self.components.append({
                "type": "library", "bom-ref": ref, "group": group, "name": name,
                "version": version, "purl": ref,
                "hashes": [{"alg": "SHA-256", "content": hashlib.sha256(jar.read_bytes()).hexdigest()}],
            })
            self.lock_lines.append(f"{coord}=runtimeClasspath")
            pom_dir = self.cache / "caches" / "modules-2" / "files-2.1" / group / name / version / "pom-hash"
            pom_dir.mkdir(parents=True)
            (pom_dir / f"{name}-{version}.pom").write_text(
                "<project><licenses><license><name>MIT</name>"
                "<url>https://spdx.org/licenses/MIT.html</url></license></licenses></project>",
                encoding="utf-8",
            )
        bom_ref = "pkg:maven/io.github.test/aggregate-bom@1.0.0?type=pom"
        self.components.append({
            "type": "library", "bom-ref": bom_ref, "group": "io.github.test",
            "name": "aggregate-bom", "version": "1.0.0", "purl": bom_ref,
        })
        self.lock_lines.append("io.github.test:aggregate-bom:1.0.0=runtimeClasspath")
        (self.root / "javagen-cli" / "gradle.lockfile").write_text(
            "\n".join(sorted(self.lock_lines)) + "\nempty=\n", encoding="utf-8"
        )
        self.write_sbom()
        self.write_verification_metadata()
        self.write_test_lock_lines()

    def tearDown(self):
        os.environ.pop("NOONE_JAVAGEN_LICENSE_APPROVED", None)
        self.temp.cleanup()

    def write_sbom(self):
        write_json(self.root / "javagen-cli" / "build" / "reports" / "sbom.json", {
            "bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1,
            "metadata": {
                "timestamp": "2026-12-11T12:00:00Z",
                "component": {"type": "application", "name": "javagen-cli"},
            },
            "components": self.components,
        })

    def write_verification_metadata(self):
        root = ET.Element("verification-metadata")
        components = ET.SubElement(root, "components")
        for component in self.components:
            if not component.get("hashes"):
                continue
            node = ET.SubElement(components, "component", {
                "group": component["group"], "name": component["name"],
                "version": component["version"],
            })
            filename = f"{component['name']}-{component['version']}.jar"
            artifact = ET.SubElement(node, "artifact", {"name": filename})
            ET.SubElement(artifact, "sha256", {"value": component["hashes"][0]["content"]})
        path = self.root / "javagen-cli" / "gradle" / "verification-metadata.xml"
        path.parent.mkdir(parents=True, exist_ok=True)
        ET.ElementTree(root).write(path, encoding="utf-8", xml_declaration=True)

    def write_test_lock_lines(self):
        path = self.root / "javagen-cli" / "gradle.lockfile"
        with path.open("a", encoding="utf-8") as lockfile:
            lockfile.write("org.example:test-only:1=testRuntimeClasspath\n")
            lockfile.write(f"{COORDINATES[0][0]}:{COORDINATES[0][1]}:{COORDINATES[0][2]}=compileClasspath\n")

    def prepare(self, name="pending"):
        staging = self.base / name
        javagen.prepare(self.root, staging, cache=self.cache)
        return staging

    def read_manifest(self, staging):
        return json.loads((staging / "manifest.json").read_text(encoding="utf-8"))

    def write_manifest(self, staging, manifest):
        write_json(staging / "manifest.json", manifest)

    def write_review(self, staging=None, root=None):
        staging = staging or self.prepare("for-review")
        root = root or self.root
        inventory = self.read_manifest(staging)["license_inventory"]
        components = []
        for item in inventory:
            reviewed = dict(item)
            reviewed.update({
                "status": "approved", "license": "MIT", "reviewer": "测试审查员",
                "decision_reference": "LEGAL-TEST-1", "evidence": "本地 fixture 审查证据",
                "reviewed_at": "2026-12-11",
            })
            components.append(reviewed)
        write_json(root / "javagen-cli" / "legal" / "review.json", {
            "status": "approved", "reviewer": "测试审查员",
            "decision_reference": "LEGAL-TEST-1", "components": components,
        })
        return staging

    def assert_invalid(self, staging, release=False):
        with self.assertRaises(ValueError):
            javagen.verify(staging, require_approved=release)

    def test_pending_is_complete_but_release_and_packaging_fail(self):
        staging = self.prepare()
        manifest = javagen.verify(staging)
        self.assertEqual(manifest["license_review"], {"status": "pending"})
        self.assertEqual(len(manifest["license_inventory"]), 4)
        self.assertTrue(all(item["license"] == "unverified" for item in manifest["license_inventory"]))
        self.assertTrue(all(item["status"] == "pending" for item in manifest["license_inventory"]))
        self.assertNotIn("timestamp", json.loads((staging / "sbom.json").read_text())["metadata"])
        self.assert_invalid(staging, release=True)
        env = dict(os.environ)
        env.pop("NOONE_JAVAGEN_LICENSE_APPROVED", None)
        for function, extra in (("verify_javagen_payload", []), ("stage_javagen_dir", ["missing-jre", "darwin-arm64", str(self.base / "package")])):
            command = f'source "{ROOT}/scripts/lib/packaging.sh"; {function} "{staging}"'
            if extra:
                command += " " + " ".join(f'"{item}"' for item in extra)
            result = subprocess.run(["bash", "-c", command], env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0, function)
            self.assertIn("pending", result.stderr, function)

    def test_legacy_fields_fail(self):
        staging = self.prepare()
        for field in ("jar_sha256", "libs_sha256"):
            manifest = self.read_manifest(staging)
            manifest[field] = "obsolete"
            self.write_manifest(staging, manifest)
            self.assert_invalid(staging)

    def test_tampered_missing_and_extra_jars_fail(self):
        for operation in ("tamper", "missing", "extra"):
            staging = self.prepare(operation)
            jar = sorted((staging / "lib").glob("*.jar"))[0]
            if operation == "tamper":
                jar.write_bytes(jar.read_bytes() + b"tampered")
            elif operation == "missing":
                jar.unlink()
            else:
                with zipfile.ZipFile(staging / "lib" / "extra.jar", "w") as archive:
                    archive.writestr("extra", b"extra")
            self.assert_invalid(staging)

    def test_sbom_hash_and_coordinate_tampering_fail(self):
        staging = self.prepare()
        manifest = self.read_manifest(staging)
        manifest["sbom_sha256"] = "0" * 64
        self.write_manifest(staging, manifest)
        self.assert_invalid(staging)

        staging = self.prepare("sbom-coordinate")
        sbom = json.loads((staging / "sbom.json").read_text())
        sbom["components"][0]["group"] = "tampered.group"
        write_json(staging / "sbom.json", sbom)
        manifest = self.read_manifest(staging)
        manifest["sbom_sha256"] = javagen.sha256(staging / "sbom.json")
        self.write_manifest(staging, manifest)
        self.assert_invalid(staging)

        staging = self.prepare("sbom-timestamp")
        sbom = json.loads((staging / "sbom.json").read_text())
        sbom["metadata"]["timestamp"] = "2026-12-11T13:00:00Z"
        write_json(staging / "sbom.json", sbom)
        manifest = self.read_manifest(staging)
        manifest["sbom_sha256"] = javagen.sha256(staging / "sbom.json")
        self.write_manifest(staging, manifest)
        self.assert_invalid(staging)

    def test_lockfile_and_inventory_bidirectional_checks_fail(self):
        for operation in ("lock-extra", "lock-missing", "inventory-missing", "inventory-extra", "inventory-coordinate"):
            staging = self.prepare(operation)
            if operation.startswith("lock"):
                lock_path = self.root / "javagen-cli" / "gradle.lockfile"
                original = lock_path.read_text()
                if operation == "lock-extra":
                    lock_path.write_text(original + "org.example:extra:1=runtimeClasspath\n")
                else:
                    lock_path.write_text("\n".join(original.splitlines()[1:]) + "\n")
                invalid = self.base / (operation + "-new")
                with self.assertRaises(ValueError):
                    javagen.prepare(self.root, invalid, cache=self.cache)
                lock_path.write_text(original)
                continue
            manifest = self.read_manifest(staging)
            if operation == "inventory-missing":
                manifest["license_inventory"].pop()
            elif operation == "inventory-extra":
                extra = dict(manifest["license_inventory"][0])
                extra["file"] = "extra.jar"
                manifest["license_inventory"].append(extra)
            else:
                manifest["license_inventory"][0]["coordinates"] = "wrong:coordinates:1"
            self.write_manifest(staging, manifest)
            self.assert_invalid(staging)

    def test_bom_aggregate_cannot_impersonate_jar(self):
        jar = sorted(self.lib.glob("*.jar"))[0]
        jar.unlink()
        lock_path = self.root / "javagen-cli" / "gradle.lockfile"
        coord = next(line for line in self.lock_lines if jar.name.startswith(line.split(":")[1] + "-"))
        lock_path.write_text(lock_path.read_text().replace(coord + "\n", ""))
        for component in self.components:
            if component.get("hashes") and javagen.expected_filename(javagen.component_coordinates(component)) == jar.name:
                component["bom-ref"] = component["purl"] = component["purl"].replace("type=jar", "type=pom")
                component.pop("hashes")
        self.write_sbom()
        self.write_verification_metadata()
        with self.assertRaises(ValueError):
            javagen.prepare(self.root, self.base / "aggregate-only", cache=self.cache)

    def test_environment_variable_alone_cannot_approve(self):
        os.environ["NOONE_JAVAGEN_LICENSE_APPROVED"] = "1"
        with self.assertRaises(ValueError):
            javagen.prepare(self.root, self.base / "approved-without-review", approved=True, cache=self.cache)
        self.assertFalse((self.base / "approved-without-review").exists())
        staging = self.prepare("pending-env")
        self.assert_invalid(staging, release=True)

    def test_approved_review_path_hash_and_exact_component_matching(self):
        source = self.prepare("review-source")
        self.write_review(source)
        os.environ["NOONE_JAVAGEN_LICENSE_APPROVED"] = "1"
        approved = self.base / "approved"
        javagen.prepare(self.root, approved, approved=True, cache=self.cache)
        self.assertTrue((approved / "licenses" / "review.json").is_file())
        self.assertEqual(
            javagen.verify(approved, require_approved=True)["license_review"]["record"],
            "licenses/review.json",
        )
        os.environ.pop("NOONE_JAVAGEN_LICENSE_APPROVED")
        self.assert_invalid(approved, release=True)
        os.environ["NOONE_JAVAGEN_LICENSE_APPROVED"] = "1"

        for operation in ("path", "evidence", "component", "identity"):
            staging = self.base / ("approved-" + operation)
            shutil.copytree(approved, staging)
            manifest = self.read_manifest(staging)
            if operation == "path":
                manifest["license_review"]["record"] = "legal/review.json"
                self.write_manifest(staging, manifest)
            elif operation == "evidence":
                (staging / "licenses" / "review.json").write_bytes(
                    (staging / "licenses" / "review.json").read_bytes() + b" "
                )
            elif operation == "component":
                record = json.loads((staging / "licenses" / "review.json").read_text())
                record["components"][0]["sha256"] = "0" * 64
                write_json(staging / "licenses" / "review.json", record)
                manifest["license_review"]["sha256"] = javagen.sha256(staging / "licenses" / "review.json")
                self.write_manifest(staging, manifest)
            else:
                record = json.loads((staging / "licenses" / "review.json").read_text())
                record["components"][0]["reviewer"] = ""
                write_json(staging / "licenses" / "review.json", record)
                manifest["license_review"]["sha256"] = javagen.sha256(staging / "licenses" / "review.json")
                self.write_manifest(staging, manifest)
            self.assert_invalid(staging, release=True)

    def test_unverified_or_missing_license_material_blocks_approval(self):
        source = self.prepare("unverified-source")
        for pom in self.cache.rglob("*.pom"):
            pom.write_text("<project />", encoding="utf-8")
        source = self.base / "unverified"
        javagen.prepare(self.root, source, cache=self.cache)
        reviewed = self.write_review(source)
        os.environ["NOONE_JAVAGEN_LICENSE_APPROVED"] = "1"
        review_path = self.root / "javagen-cli" / "legal" / "review.json"
        record = json.loads(review_path.read_text(encoding="utf-8"))
        record["components"][0]["license"] = "unverified"
        write_json(review_path, record)
        with self.assertRaises(ValueError):
            javagen.prepare(self.root, self.base / "unverified-approved", approved=True, cache=self.cache)
        record["components"][0]["license"] = "MIT"
        record["components"][0]["license_texts"] = []
        write_json(review_path, record)
        with self.assertRaises(ValueError):
            javagen.prepare(self.root, self.base / "missing-text-approved", approved=True, cache=self.cache)

    def test_repeated_prepare_is_file_for_file_identical(self):
        first = self.prepare("repeat-one")
        sbom_path = self.root / "javagen-cli" / "build" / "reports" / "sbom.json"
        sbom = json.loads(sbom_path.read_text())
        sbom["metadata"]["timestamp"] = "2030-01-01T00:00:00Z"
        write_json(sbom_path, sbom)
        second = self.prepare("repeat-two")
        self.assertEqual(snapshot(first), snapshot(second))

    def test_publish_preserves_jre_and_replaces_only_after_validation(self):
        destination = self.base / "published"
        destination.mkdir()
        (destination / "jre" / "bin").mkdir(parents=True)
        (destination / "jre" / "bin" / "java").write_bytes(b"preserved-jre")
        (destination / "old.txt").write_bytes(b"old")
        before = snapshot(destination)
        (self.dist / "javagen-cli.jar").unlink()
        with self.assertRaises(ValueError):
            javagen.publish(self.root, destination, cache=self.cache)
        self.assertEqual(snapshot(destination), before)
        (self.dist / "javagen-cli.jar").write_bytes(b"cli")
        javagen.publish(self.root, destination, cache=self.cache)
        self.assertEqual((destination / "jre" / "bin" / "java").read_bytes(), b"preserved-jre")
        self.assertFalse((destination / "old.txt").exists())
        self.assertEqual(javagen.verify(destination)["license_review"]["status"], "pending")

    def test_cross_platform_entry_rejects_pending_before_build(self):
        staging = self.prepare("packaging-entry")
        fixture_root = self.base / "packaging-root"
        scripts = fixture_root / "scripts"
        shutil.copytree(ROOT / "scripts", scripts, ignore=shutil.ignore_patterns("tests", "__pycache__"))
        (fixture_root / "mygo.json").write_text('{"version":"test"}\n', encoding="utf-8")
        result = subprocess.run(
            ["bash", str(scripts / "build-cross-platform.sh"), "--javagen-dir", str(staging), "--skip-frontend"],
            cwd=fixture_root, capture_output=True, text=True,
            env={key: value for key, value in os.environ.items() if key != "NOONE_JAVAGEN_LICENSE_APPROVED"},
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("pending", result.stderr)
        self.assertNotIn("Compiling", result.stdout)

    def test_build_script_has_no_old_manifest_copy_or_false_notice(self):
        script = (ROOT / "scripts" / "build-javagen.sh").read_text(encoding="utf-8")
        self.assertNotIn("GPL dependency excluded", script)
        self.assertNotIn("class-obf GPL", script)
        self.assertNotIn("javagen-dist/manifest.json", script)
        self.assertIn("javagen_distribution.py\" publish", script)

    def test_check_fresh_detects_missing_connector_source_and_staged_drift(self):
        main_src = self.root / "javagen-cli" / "src" / "main" / "java" / "Main.java"
        main_src.parent.mkdir(parents=True)
        main_src.write_text("class Main {}\n", encoding="utf-8")
        build_gradle = self.root / "javagen-cli" / "build.gradle.kts"
        build_gradle.write_text("// build\n", encoding="utf-8")

        destination = self.base / "fresh-dist"
        with self.assertRaises(ValueError):
            javagen.check_fresh(self.root, destination)

        javagen.publish(self.root, destination, cache=self.cache)
        javagen.check_fresh(self.root, destination)

        cli_result = subprocess.run(
            ["python3", "-I", str(MODULE_PATH), "check-fresh", str(self.root), str(destination)],
            capture_output=True, text=True,
        )
        self.assertEqual(cli_result.returncode, 0, cli_result.stderr)
        self.assertIn("fresh", cli_result.stdout)

        test_src = self.root / "javagen-cli" / "src" / "test" / "java" / "MainTest.java"
        test_src.parent.mkdir(parents=True)
        test_src.write_text("class MainTest {}\n", encoding="utf-8")
        future_ns = (destination / "manifest.json").stat().st_mtime_ns + 5_000_000_000
        os.utime(test_src, ns=(future_ns, future_ns))
        javagen.check_fresh(self.root, destination)

        os.utime(main_src, ns=(future_ns, future_ns))
        with self.assertRaisesRegex(ValueError, "source is newer"):
            javagen.check_fresh(self.root, destination)
        past_ns = (destination / "manifest.json").stat().st_mtime_ns - 5_000_000_000
        os.utime(main_src, ns=(past_ns, past_ns))
        os.utime(main_src.parent, ns=(past_ns, past_ns))
        javagen.check_fresh(self.root, destination)

        os.utime(build_gradle, ns=(future_ns, future_ns))
        with self.assertRaisesRegex(ValueError, "source is newer"):
            javagen.check_fresh(self.root, destination)
        os.utime(build_gradle, ns=(past_ns, past_ns))
        javagen.check_fresh(self.root, destination)

        (self.dist / "javagen-cli.jar").write_bytes(b"cli-v2")
        with self.assertRaisesRegex(ValueError, "staged dist"):
            javagen.check_fresh(self.root, destination)
        (self.dist / "javagen-cli.jar").write_bytes(b"cli")
        javagen.check_fresh(self.root, destination)

        connector = self.root / "internal" / "assets" / "dist" / "NoOneConnector.class"
        connector.write_bytes(b"connector-v2")
        with self.assertRaisesRegex(ValueError, "connector_sha256 is stale"):
            javagen.check_fresh(self.root, destination)
        javagen.publish(self.root, destination, cache=self.cache)
        javagen.check_fresh(self.root, destination)

        (self.root / "javagen-cli" / "legal" / "README.md").write_text("updated\n", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "licenses/README.md is stale"):
            javagen.check_fresh(self.root, destination)
        javagen.publish(self.root, destination, cache=self.cache)
        javagen.check_fresh(self.root, destination)


if __name__ == "__main__":
    unittest.main()
