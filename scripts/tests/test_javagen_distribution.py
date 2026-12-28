import contextlib
import hashlib
import importlib.util
import io
import json
import os
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as ET
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
MODULE_PATH = ROOT / "scripts" / "javagen_distribution.py"
SPEC = importlib.util.spec_from_file_location("javagen_distribution", MODULE_PATH)
javagen = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(javagen)

COORDINATES = (
    ("io.github.4ra1n", "class-obf", "1.10.1"),
    ("io.github.test", "memshell-party-server-spring-webflux", "3.4.0"),
    ("io.github.test", "memshell-party-server-xxljob", "3.2.0"),
    ("io.github.test", "memshell-party-server-struts2", "3.0.0"),
)


def write_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + "\n", encoding="utf-8")


def snapshot(directory):
    return {
        str(path.relative_to(directory)): path.read_bytes() for path in sorted(directory.rglob("*")) if path.is_file()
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
            self.components.append(
                {
                    "type": "library",
                    "bom-ref": ref,
                    "group": group,
                    "name": name,
                    "version": version,
                    "purl": ref,
                    "hashes": [{"alg": "SHA-256", "content": hashlib.sha256(jar.read_bytes()).hexdigest()}],
                }
            )
            self.lock_lines.append(f"{coord}=runtimeClasspath")
            pom_dir = self.cache / "caches" / "modules-2" / "files-2.1" / group / name / version / "pom-hash"
            pom_dir.mkdir(parents=True)
            (pom_dir / f"{name}-{version}.pom").write_text(
                "<project><licenses><license><name>MIT</name>"
                "<url>https://spdx.org/licenses/MIT.html</url></license></licenses></project>",
                encoding="utf-8",
            )
        bom_ref = "pkg:maven/io.github.test/aggregate-bom@1.0.0?type=pom"
        self.components.append(
            {
                "type": "library",
                "bom-ref": bom_ref,
                "group": "io.github.test",
                "name": "aggregate-bom",
                "version": "1.0.0",
                "purl": bom_ref,
            }
        )
        self.lock_lines.append("io.github.test:aggregate-bom:1.0.0=runtimeClasspath")
        (self.root / "javagen-cli" / "gradle.lockfile").write_text(
            "\n".join(sorted(self.lock_lines)) + "\nempty=\n", encoding="utf-8"
        )
        self.write_sbom()
        self.write_verification_metadata()
        self.write_test_lock_lines()

    def tearDown(self):
        self.temp.cleanup()

    def write_sbom(self):
        write_json(
            self.root / "javagen-cli" / "build" / "reports" / "sbom.json",
            {
                "bomFormat": "CycloneDX",
                "specVersion": "1.6",
                "version": 1,
                "metadata": {
                    "timestamp": "2026-12-11T12:00:00Z",
                    "component": {"type": "application", "name": "javagen-cli"},
                },
                "components": self.components,
            },
        )

    def write_verification_metadata(self):
        root = ET.Element("verification-metadata")
        components = ET.SubElement(root, "components")
        for component in self.components:
            if not component.get("hashes"):
                continue
            node = ET.SubElement(
                components,
                "component",
                {
                    "group": component["group"],
                    "name": component["name"],
                    "version": component["version"],
                },
            )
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

    def prepare(self, name="staging"):
        staging = self.base / name
        javagen.prepare(self.root, staging, cache=self.cache)
        return staging

    def read_manifest(self, staging):
        return json.loads((staging / "manifest.json").read_text(encoding="utf-8"))

    def write_manifest(self, staging, manifest):
        write_json(staging / "manifest.json", manifest)

    def assert_invalid(self, staging):
        with self.assertRaises(ValueError):
            javagen.verify(staging)

    def test_prepare_and_verify_without_license_review(self):
        staging = self.prepare()
        manifest = javagen.verify(staging)
        self.assertNotIn("license_review", manifest)
        self.assertEqual(len(manifest["license_inventory"]), 4)
        self.assertTrue(all(item["license"] == "unverified" for item in manifest["license_inventory"]))
        self.assertTrue(all(set(item) == javagen.INVENTORY_FIELDS for item in manifest["license_inventory"]))
        self.assertNotIn("timestamp", json.loads((staging / "sbom.json").read_text())["metadata"])
        command = f'source "{ROOT}/scripts/lib/packaging.sh"; verify_javagen_payload "{staging}"'
        result = subprocess.run(["bash", "-c", command], check=False, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)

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
            jar = min((staging / "lib").glob("*.jar"))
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
        jar = min(self.lib.glob("*.jar"))
        jar.unlink()
        lock_path = self.root / "javagen-cli" / "gradle.lockfile"
        coord = next(line for line in self.lock_lines if jar.name.startswith(line.split(":")[1] + "-"))
        lock_path.write_text(lock_path.read_text().replace(coord + "\n", ""))
        for component in self.components:
            if (
                component.get("hashes")
                and javagen.expected_filename(javagen.component_coordinates(component)) == jar.name
            ):
                component["bom-ref"] = component["purl"] = component["purl"].replace("type=jar", "type=pom")
                component.pop("hashes")
        self.write_sbom()
        self.write_verification_metadata()
        with self.assertRaises(ValueError):
            javagen.prepare(self.root, self.base / "aggregate-only", cache=self.cache)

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
        javagen.verify(destination)

    def test_build_script_has_no_old_manifest_copy_or_false_notice(self):
        script = (ROOT / "scripts" / "build-javagen.sh").read_text(encoding="utf-8")
        self.assertNotIn("GPL dependency excluded", script)
        self.assertNotIn("class-obf GPL", script)
        self.assertNotIn("javagen-dist/manifest.json", script)
        self.assertNotIn("NOONE_JAVAGEN_LICENSE_APPROVED", script)
        self.assertIn('javagen_distribution.py" publish', script)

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
            check=False,
            capture_output=True,
            text=True,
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

    def test_corrupt_pom_emits_stderr_warning_and_legal_writes_leave_no_temp_files(self):
        group, name, version = COORDINATES[0]
        pom_path = (
            self.cache
            / "caches"
            / "modules-2"
            / "files-2.1"
            / group
            / name
            / version
            / "pom-hash"
            / f"{name}-{version}.pom"
        )
        pom_path.write_text("<project><licenses><unclosed>", encoding="utf-8")

        stderr_buf = io.StringIO()
        with contextlib.redirect_stderr(stderr_buf):
            staging = self.prepare("corrupt-pom")

        self.assertIn("skipping unreadable POM", stderr_buf.getvalue())
        self.assertIn(f"{name}-{version}.pom", stderr_buf.getvalue())
        license_files = sorted(p.name for p in (staging / "licenses").iterdir())
        self.assertTrue(all(name == "README.md" or name.endswith(".txt") for name in license_files))
        javagen.verify(staging)

    def test_atomic_json_creates_missing_parent_directories(self):
        target = self.base / "nested" / "sub" / "output.json"
        javagen.atomic_json(target, {"b": 2, "a": 1})
        self.assertEqual(json.loads(target.read_text(encoding="utf-8")), {"a": 1, "b": 2})
        self.assertEqual([p.name for p in target.parent.iterdir()], ["output.json"])


if __name__ == "__main__":
    unittest.main()
