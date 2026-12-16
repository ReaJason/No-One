#!/usr/bin/env python3
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sys
import tempfile
import urllib.parse
import xml.etree.ElementTree as ET
import zipfile

SCHEMA = "noone.javagen.v1"
HEX64 = re.compile(r"^[0-9a-f]{64}$")
PURL = re.compile(r"^pkg:maven/([^/]+)/([^/@]+)@([^?]+)(?:\?(.*))?$")
REQUIRED = (
    "class-obf-1.10.1.jar",
    "memshell-party-server-spring-webflux-3.4.0-SNAPSHOT.jar",
    "memshell-party-server-xxljob-3.2.0.jar",
    "memshell-party-server-struts2-3.0.0.jar",
)
SPDX_LICENSES = {
    "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "CDDL-1.0", "CDDL-1.1",
    "EPL-1.0", "EPL-2.0", "GPL-2.0-only", "GPL-2.0-or-later", "GPL-3.0-only",
    "GPL-3.0-or-later", "LGPL-2.1-only", "LGPL-2.1-or-later", "LGPL-3.0-only",
    "LGPL-3.0-or-later", "MIT", "MPL-2.0", "UPL-1.0", "W3C", "Zlib",
}
SPDX_ALIASES = {
    "apache license 2.0": "Apache-2.0",
    "apache license, version 2.0": "Apache-2.0",
    "apache-2.0": "Apache-2.0",
    "mit": "MIT",
    "mit license": "MIT",
    "the apache software license, version 2.0": "Apache-2.0",
}
INVENTORY_FIELDS = {
    "file", "sha256", "coordinates", "bom_ref", "license", "license_texts",
    "evidence_sources", "status",
}
REVIEW_FIELDS = INVENTORY_FIELDS | {
    "reviewer", "decision_reference", "evidence", "reviewed_at",
}


def sha256(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def load_json(path):
    try:
        with path.open("r", encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError) as exc:
        raise ValueError(f"cannot read {path}: {exc}") from exc


def atomic_json(path, value):
    with tempfile.NamedTemporaryFile(
        mode="w", encoding="utf-8", newline="\n", dir=path.parent,
        prefix=path.name + ".", delete=False,
    ) as f:
        tmp = Path(f.name)
        try:
            json.dump(value, f, ensure_ascii=False, indent=2, sort_keys=True)
            f.write("\n")
            f.flush()
            os.fsync(f.fileno())
        except BaseException:
            tmp.unlink(missing_ok=True)
            raise
    os.replace(tmp, path)


def jars(directory):
    lib = directory / "lib"
    if not lib.is_dir():
        raise ValueError("missing lib directory")
    return sorted(
        (p for p in lib.iterdir() if p.is_file() and p.name.endswith(".jar")),
        key=lambda p: p.name,
    )


def coordinates(group, name, version):
    if not all(isinstance(v, str) and v for v in (group, name, version)):
        raise ValueError("SBOM component has incomplete Maven coordinates")
    return f"{group}:{name}:{version}"


def component_coordinates(component):
    return coordinates(component.get("group"), component.get("name"), component.get("version"))


def component_purl(component):
    ref = component.get("bom-ref")
    if not isinstance(ref, str):
        raise ValueError("SBOM component has no bom-ref")
    match = PURL.fullmatch(ref)
    if not match:
        raise ValueError(f"invalid Maven bom-ref: {ref}")
    group, name, version, query = match.groups()
    coord = coordinates(
        urllib.parse.unquote(group), urllib.parse.unquote(name), urllib.parse.unquote(version)
    )
    if coord != component_coordinates(component) or component.get("purl") != ref:
        raise ValueError(f"SBOM bom-ref and coordinates differ: {coord}")
    params = urllib.parse.parse_qs(query or "", keep_blank_values=True)
    return coord, params.get("type", ["jar"])[0]


def canonical_sbom(path):
    value = load_json(path)
    if value.get("bomFormat") != "CycloneDX" or value.get("specVersion") != "1.6":
        raise ValueError("expected CycloneDX specVersion 1.6")
    if value.get("version") != 1:
        raise ValueError("expected SBOM version 1")
    metadata = value.get("metadata")
    if not isinstance(metadata, dict):
        raise ValueError("SBOM metadata is missing")
    metadata.pop("timestamp", None)
    if not isinstance(value.get("components"), list) or not all(
        isinstance(component, dict) for component in value["components"]
    ):
        raise ValueError("SBOM components must be a list of objects")
    value["components"] = sorted(
        value["components"], key=lambda c: c.get("bom-ref", "")
    )
    return value


def sbom_components(sbom):
    by_coordinate = {}
    by_ref = {}
    jar_components = []
    for component in sbom.get("components", []):
        coord, packaging = component_purl(component)
        ref = component["bom-ref"]
        if coord in by_coordinate or ref in by_ref:
            raise ValueError(f"duplicate SBOM component: {coord}")
        if not isinstance(component.get("hashes", []), list) or not all(
            isinstance(item, dict) for item in component.get("hashes", [])
        ):
            raise ValueError(f"invalid SBOM hashes: {coord}")
        hashes = [h for h in component.get("hashes", []) if h.get("alg") == "SHA-256"]
        if packaging == "jar":
            if len(hashes) != 1 or not HEX64.fullmatch(hashes[0].get("content", "")):
                raise ValueError(f"JAR SBOM component requires one SHA-256: {coord}")
            jar_components.append(component)
        elif component.get("hashes"):
            raise ValueError(f"non-JAR SBOM component cannot supply a JAR hash: {coord}")
        by_coordinate[coord] = component
        by_ref[ref] = component
    return by_coordinate, by_ref, jar_components


def expected_filename(coord):
    group, name, version = coord.split(":", 2)
    if any(not value or "/" in value or "\\" in value for value in (group, name, version)):
        raise ValueError(f"invalid Maven coordinates: {coord}")
    return f"{name}-{version}.jar"


def match_sbom_to_locks(sbom, locks):
    by_coordinate, by_ref, jar_components = sbom_components(sbom)
    expected = {expected_filename(coord): coord for coord in by_coordinate}
    for component in jar_components:
        coord = component_coordinates(component)
        filename = expected_filename(coord)
        if filename not in locks:
            raise ValueError(f"SBOM JAR is absent from dependency_lock: {coord}")
        digest = next(h["content"] for h in component["hashes"] if h["alg"] == "SHA-256")
        if locks[filename] != digest:
            raise ValueError(f"SBOM SHA-256 mismatch: {filename}")
    for filename in locks:
        coord = expected.get(filename)
        if coord is None or not by_coordinate[coord].get("hashes"):
            raise ValueError(f"locked JAR has no exact SBOM coordinate: {filename}")
    return by_coordinate, by_ref


def read_lockfile(root):
    path = root / "javagen-cli" / "gradle.lockfile"
    locked = {}
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except OSError as exc:
        raise ValueError(f"cannot read {path}: {exc}") from exc
    for line in lines:
        if not line or line.startswith("#"):
            continue
        coord, separator, configurations = line.partition("=")
        if not separator or coord == "empty":
            continue
        if not configurations:
            raise ValueError(f"invalid Gradle lock entry: {coord}")
        if "runtimeClasspath" in configurations.split(","):
            if coord in locked:
                raise ValueError(f"duplicate Gradle lock entry: {coord}")
            locked[coord] = configurations
    if not locked:
        raise ValueError("Gradle lockfile has no runtime dependencies")
    return set(locked)


def check_lockfile(sbom, root):
    _, by_ref, _ = sbom_components(sbom)
    sbom_coords = {
        component_coordinates(component) for component in sbom.get("components", [])
    }
    lock_coords = read_lockfile(root)
    if sbom_coords != lock_coords:
        raise ValueError("Gradle lockfile and SBOM coordinates differ")
    return by_ref


def legal_materials(jar, destination):
    entries = {}
    with zipfile.ZipFile(jar) as z:
        for info in sorted(z.infolist(), key=lambda item: item.filename):
            base = info.filename.rsplit("/", 1)[-1].upper()
            if not base.startswith(("LICENSE", "NOTICE", "COPYING")):
                continue
            if info.is_dir() or info.file_size > 1024 * 1024:
                continue
            data = z.read(info)
            if not data:
                continue
            digest = hashlib.sha256(data).hexdigest()
            target = destination / f"{digest}.txt"
            if digest not in entries:
                target.write_bytes(data)
            entries[digest] = target.name
    return sorted(entries.values())


def gradle_cache(root, cache):
    configured = cache or os.environ.get("GRADLE_USER_HOME")
    if configured:
        return Path(configured).expanduser().resolve() / "caches" / "modules-2" / "files-2.1"
    return Path.home() / ".gradle" / "caches" / "modules-2" / "files-2.1"


def pom_metadata(root, coord, cache=None):
    group, name, version = coord.split(":", 2)
    directory = gradle_cache(root, cache) / group / name / version
    if not directory.is_dir():
        return [], "unverified"
    pom_files = sorted(directory.glob(f"*/{name}-{version}.pom"))
    if not pom_files:
        return [], "unverified"
    declarations = []
    for pom in pom_files:
        try:
            tree = ET.parse(pom)
        except (OSError, ET.ParseError):
            continue
        for node in tree.getroot().findall("./{*}licenses/{*}license"):
            license_name = node.findtext("{*}name", default="").strip()
            if not license_name:
                continue
            normalized = SPDX_ALIASES.get(license_name.lower(), license_name)
            declarations.append({
                "name": license_name,
                "spdx": normalized if normalized in SPDX_LICENSES else "unverified",
                "source": f"gradle-cache-pom:{group}/{name}/{version}/{pom.name}",
                "source_sha256": sha256(pom),
            })
    spdx = sorted({item["spdx"] for item in declarations})
    license_id = spdx[0] if len(spdx) == 1 and spdx[0] != "unverified" else "unverified"
    return declarations, license_id


def check_gradle_verification(root, sbom, locks):
    path = root / "javagen-cli" / "gradle" / "verification-metadata.xml"
    try:
        tree = ET.parse(path)
    except (OSError, ET.ParseError) as exc:
        raise ValueError(f"cannot read Gradle dependency verification: {exc}") from exc
    artifacts = {}
    for component in tree.getroot().findall("./{*}components/{*}component"):
        coord = coordinates(component.get("group"), component.get("name"), component.get("version"))
        for artifact in component.findall("{*}artifact"):
            name = artifact.get("name")
            if not name or not name.endswith(".jar"):
                continue
            digests = artifact.findall("{*}sha256")
            if len(digests) != 1 or not HEX64.fullmatch(digests[0].get("value", "")):
                raise ValueError(f"Gradle verification lacks SHA-256: {name}")
            if name in artifacts:
                raise ValueError(f"duplicate Gradle verification artifact: {name}")
            artifacts[name] = (coord, digests[0].get("value"))
    expected = {}
    for component in sbom.get("components", []):
        coord, packaging = component_purl(component)
        if packaging == "jar":
            expected[expected_filename(coord)] = (coord, locks[expected_filename(coord)])
    missing = set(expected) - set(artifacts)
    mismatched = {
        name for name in set(expected) & set(artifacts)
        if expected[name] != artifacts[name]
    }
    if missing or mismatched:
        raise ValueError("Gradle dependency verification and runtime JARs differ")
    return artifacts


def prepare(root, staging, approved=False, cache=None, previous=None):
    root = Path(root).resolve()
    staging = Path(staging).resolve()
    if staging.exists():
        raise ValueError("staging path must be new")
    source = root / "javagen-cli" / "build" / "javagen-dist"
    actual_jars = jars(source)
    if not actual_jars:
        raise ValueError("no runtime JARs found")
    if not (source / "javagen-cli.jar").is_file():
        raise ValueError("missing javagen-cli.jar; run stageDist first")
    sbom = canonical_sbom(root / "javagen-cli" / "build" / "reports" / "sbom.json")
    locks = {jar.name: sha256(jar) for jar in actual_jars}
    by_coordinate, by_ref = match_sbom_to_locks(sbom, locks)
    check_lockfile(sbom, root)
    check_gradle_verification(root, sbom, locks)
    connector = root / "internal" / "assets" / "dist" / "NoOneConnector.class"
    if not connector.is_file():
        raise ValueError(f"missing connector: {connector}")

    staging.mkdir(parents=True)
    try:
        lib = staging / "lib"
        lib.mkdir()
        for jar in actual_jars:
            shutil.copyfile(jar, lib / jar.name)
        shutil.copyfile(source / "javagen-cli.jar", staging / "javagen-cli.jar")
        atomic_json(staging / "sbom.json", sbom)
        license_root = staging / "licenses"
        license_root.mkdir()
        inventory = []
        for jar in actual_jars:
            component = next(
                item for item in by_coordinate.values()
                if expected_filename(component_coordinates(item)) == jar.name
            )
            coordinate = component_coordinates(component)
            pom_declarations, _ = pom_metadata(root, coordinate, cache)
            embedded = legal_materials(lib / jar.name, license_root)
            evidence = list(pom_declarations)
            for filename in embedded:
                evidence.append({
                    "source": f"jar-entry:{filename}",
                    "sha256": sha256(license_root / filename),
                })
            inventory.append({
                "file": jar.name,
                "sha256": locks[jar.name],
                "coordinates": coordinate,
                "bom_ref": component["bom-ref"],
                "license": "unverified",
                "license_texts": embedded,
                "evidence_sources": evidence,
                "status": "pending",
            })
        shutil.copyfile(
            root / "javagen-cli" / "legal" / "README.md", license_root / "README.md"
        )
        manifest = {
            "version": "1.0.0",
            "schema_version": SCHEMA,
            "cli_jar_sha256": sha256(staging / "javagen-cli.jar"),
            "connector_sha256": sha256(connector),
            "dependency_lock": locks,
            "sbom": "sbom.json",
            "sbom_sha256": sha256(staging / "sbom.json"),
            "license_inventory": inventory,
            "license_review": {"status": "pending"},
        }
        if approved:
            review_record = load_review(root, inventory)
            shutil.copyfile(
                root / "javagen-cli" / "legal" / "review.json",
                license_root / "review.json",
            )
            manifest["license_review"] = {
                "status": "approved",
                "record": "licenses/review.json",
                "sha256": sha256(license_root / "review.json"),
            }
            reviewed_by_file = {item["file"]: item for item in review_record["components"]}
            for item in manifest["license_inventory"]:
                reviewed = reviewed_by_file[item["file"]]
                item["status"] = "approved"
                item["license"] = reviewed["license"]
                item["license_texts"] = reviewed["license_texts"]
                item["evidence_sources"] = reviewed["evidence_sources"]
        atomic_json(staging / "manifest.json", manifest)
        if previous is not None:
            preserve_jre(previous, staging)
        verify(staging, require_approved=approved)
    except BaseException:
        shutil.rmtree(staging, ignore_errors=True)
        raise
    return manifest


def preserve_jre(previous, staging):
    jre = Path(previous) / "jre"
    if not jre.is_dir():
        return
    if (staging / "jre").exists():
        raise ValueError("staging already contains a JRE")
    shutil.copytree(jre, staging / "jre", symlinks=True)


def require_approval_environment():
    if os.environ.get("NOONE_JAVAGEN_LICENSE_APPROVED") != "1":
        raise ValueError(
            "release requires NOONE_JAVAGEN_LICENSE_APPROVED=1 and matching review evidence"
        )


def load_review(root, inventory):
    record = load_json(root / "javagen-cli" / "legal" / "review.json")
    return load_review_record(record, inventory, require_environment=True)


def verify_review(directory, mf, require_approved=False):
    review_info = mf.get("license_review")
    if not isinstance(review_info, dict):
        raise ValueError("license_review is invalid")
    status = review_info.get("status")
    if status == "pending":
        if set(review_info) != {"status"}:
            raise ValueError("pending license_review cannot contain approval evidence")
        return
    if status != "approved":
        raise ValueError("unsupported license review status")
    if status == "approved" or require_approved:
        require_approval_environment()
    if set(review_info) != {"status", "record", "sha256"}:
        raise ValueError("approved license_review fields are invalid")
    if review_info["record"] != "licenses/review.json":
        raise ValueError("license review evidence must be licenses/review.json")
    path = directory / "licenses" / "review.json"
    if not path.is_file() or review_info["sha256"] != sha256(path):
        raise ValueError("license review evidence mismatch")
    record = load_json(path)
    inventory = mf["license_inventory"]
    if not all(item.get("status") == "approved" for item in inventory):
        raise ValueError("approved release contains pending license inventory")
    load_record_for_verify(record, inventory)


def load_record_for_verify(record, inventory):
    load_review_record(record, inventory, require_environment=False)


def load_review_record(record, inventory, require_environment):
    if require_environment:
        require_approval_environment()
    elif os.environ.get("NOONE_JAVAGEN_LICENSE_APPROVED") != "1":
        raise ValueError("release verification requires NOONE_JAVAGEN_LICENSE_APPROVED=1")
    if not isinstance(record, dict):
        raise ValueError("license review must be a JSON object")
    if record.get("status") != "approved":
        raise ValueError("license review status is not approved")
    if not all(isinstance(record.get(key), str) and record[key].strip()
               for key in ("reviewer", "decision_reference")):
        raise ValueError("license review requires reviewer and decision_reference")
    components = record.get("components")
    if not isinstance(components, list) or len(components) != len(inventory):
        raise ValueError("license review does not exactly match the current JAR inventory")
    by_file = {}
    for item in components:
        if not isinstance(item, dict) or set(item) != REVIEW_FIELDS or item.get("file") in by_file:
            raise ValueError("license review component fields are invalid")
        if item["status"] != "approved":
            raise ValueError("license review contains a pending component")
        if not all(isinstance(item.get(key), str) and item[key].strip()
                   for key in ("reviewer", "decision_reference", "evidence", "reviewed_at")):
            raise ValueError(f"license review component identity is incomplete: {item.get('file')}")
        if item["reviewer"] != record["reviewer"] or item["decision_reference"] != record["decision_reference"]:
            raise ValueError(f"license review component reviewer differs: {item['file']}")
        if item["license"] == "unverified" or not item["license_texts"] or not item["evidence_sources"]:
            raise ValueError(f"license review lacks license materials: {item['file']}")
        by_file[item["file"]] = item
    for current in inventory:
        reviewed = by_file.get(current["file"])
        if reviewed is None:
            raise ValueError(f"license review is missing {current['file']}")
        for field in ("file", "sha256", "coordinates", "bom_ref"):
            if reviewed[field] != current[field]:
                raise ValueError(f"license review mismatch for {current['file']}: {field}")
        current_evidence = {
            (source["source"], source.get("source_sha256") or source.get("sha256"))
            for source in current["evidence_sources"]
        }
        reviewed_evidence = set()
        for evidence in reviewed["evidence_sources"]:
            if not isinstance(evidence, dict) or not isinstance(evidence.get("source"), str) or not evidence["source"]:
                raise ValueError(f"license review source is invalid: {current['file']}")
            digest = evidence.get("source_sha256") or evidence.get("sha256")
            if not isinstance(digest, str) or not HEX64.fullmatch(digest):
                raise ValueError(f"license review source digest is missing: {current['file']}")
            reviewed_evidence.add((evidence["source"], digest))
        if not current_evidence.issubset(reviewed_evidence):
            raise ValueError(f"license review omitted source evidence: {current['file']}")
    return record


def verify_inventory(directory, mf, locks, by_ref):
    inventory = mf.get("license_inventory")
    if not isinstance(inventory, list) or len(inventory) != len(locks):
        raise ValueError("license inventory and dependency lock differ")
    seen = set()
    for item in inventory:
        if not isinstance(item, dict) or set(item) != INVENTORY_FIELDS:
            raise ValueError("license inventory fields are invalid")
        filename = item.get("file")
        if filename not in locks or filename in seen:
            raise ValueError("license inventory file set differs")
        seen.add(filename)
        if item.get("sha256") != locks[filename]:
            raise ValueError(f"license inventory hash mismatch: {filename}")
        if item.get("coordinates") != expected_coordinate(by_ref, filename):
            raise ValueError(f"license inventory coordinates mismatch: {filename}")
        component = by_ref.get(item.get("bom_ref"))
        if component is None or component_coordinates(component) != item["coordinates"]:
            raise ValueError(f"license inventory bom-ref mismatch: {filename}")
        if item.get("status") not in ("pending", "approved"):
            raise ValueError("license inventory status is invalid")
        if not isinstance(item.get("license"), str) or not item["license"]:
            raise ValueError("license inventory license is missing")
        if item["status"] == "approved" and item["license"] not in SPDX_LICENSES:
            raise ValueError("approved component lacks a valid SPDX license")
        if not isinstance(item.get("license_texts"), list) or not all(
            isinstance(name, str) for name in item["license_texts"]
        ):
            raise ValueError("license_texts is invalid")
        for filename_text in item["license_texts"]:
            path = directory / "licenses" / filename_text
            if not path.is_file() or path.name != filename_text or not HEX64.fullmatch(path.stem):
                raise ValueError("invalid license text path")
            if path.stem != sha256(path):
                raise ValueError("license text digest mismatch")
        evidence = item.get("evidence_sources")
        if not isinstance(evidence, list):
            raise ValueError("license evidence_sources is invalid")
        for source in evidence:
            if not isinstance(source, dict) or not isinstance(source.get("source"), str) or not source["source"]:
                raise ValueError("license evidence source is invalid")


def expected_coordinate(by_ref, filename):
    matches = [
        component_coordinates(component) for component in by_ref.values()
        if expected_filename(component_coordinates(component)) == filename
    ]
    if len(matches) != 1:
        raise ValueError(f"license inventory has no unique SBOM coordinate: {filename}")
    return matches[0]


def verify_review_evidence(inventory):
    for item in inventory:
        if item["status"] != "approved":
            continue
        for source in item["evidence_sources"]:
            if not isinstance(source, dict):
                raise ValueError("approved evidence source is invalid")
            digest = source.get("source_sha256") or source.get("sha256")
            if not isinstance(digest, str) or not HEX64.fullmatch(digest):
                raise ValueError("approved evidence source digest is missing")


def verify(directory, require_approved=False):
    directory = Path(directory).resolve()
    mf = load_json(directory / "manifest.json")
    if not isinstance(mf, dict) or mf.get("schema_version") != SCHEMA:
        raise ValueError("unsupported manifest schema")
    if "jar_sha256" in mf or "libs_sha256" in mf:
        raise ValueError("legacy manifest integrity fields are not accepted")
    required_fields = {
        "version", "schema_version", "cli_jar_sha256", "connector_sha256",
        "dependency_lock", "sbom", "sbom_sha256", "license_inventory", "license_review",
    }
    if set(mf) != required_fields or mf.get("version") != "1.0.0":
        raise ValueError("manifest fields or version are invalid")
    cli = directory / "javagen-cli.jar"
    if not cli.is_file() or mf.get("cli_jar_sha256") != sha256(cli):
        raise ValueError("cli_jar_sha256 mismatch")
    if not HEX64.fullmatch(mf.get("connector_sha256", "")):
        raise ValueError("connector_sha256 is invalid")
    locks = mf.get("dependency_lock")
    if not isinstance(locks, dict) or not locks:
        raise ValueError("dependency_lock is empty")
    actual = jars(directory)
    if set(locks) != {p.name for p in actual}:
        raise ValueError("dependency_lock and lib/*.jar differ")
    for jar in actual:
        if not HEX64.fullmatch(locks.get(jar.name, "")) or locks[jar.name] != sha256(jar):
            raise ValueError(f"dependency_lock mismatch: {jar.name}")
    missing = [name for name in REQUIRED if name not in locks]
    if missing:
        raise ValueError("required runtime dependencies missing: " + ", ".join(missing))
    if mf.get("sbom") != "sbom.json" or not HEX64.fullmatch(mf.get("sbom_sha256", "")):
        raise ValueError("SBOM path or sbom_sha256 is invalid")
    sbom_path = directory / "sbom.json"
    if mf["sbom_sha256"] != sha256(sbom_path):
        raise ValueError("sbom_sha256 mismatch")
    sbom = canonical_sbom(sbom_path)
    if (directory / "sbom.json").read_bytes() != canonical_bytes(sbom):
        raise ValueError("SBOM is not in canonical reproducible form")
    _, by_ref = match_sbom_to_locks(sbom, locks)
    verify_inventory(directory, mf, locks, by_ref)
    verify_review_evidence(mf["license_inventory"])
    verify_review(directory, mf, require_approved=require_approved)
    if require_approved and mf["license_review"]["status"] != "approved":
        raise ValueError("GPL-3.0 combined distribution review is pending; packaging is forbidden")
    return mf


def canonical_bytes(value):
    return (json.dumps(value, ensure_ascii=False, indent=2, sort_keys=True) + "\n").encode("utf-8")


def replace_directory(staging, destination):
    backup = Path(tempfile.mkdtemp(prefix=f".{destination.name}.backup-", dir=destination.parent))
    backup.rmdir()
    had_destination = destination.exists()
    if had_destination:
        if not destination.is_dir():
            raise ValueError("publish destination is not a directory")
        os.rename(destination, backup)
    try:
        os.rename(staging, destination)
    except BaseException:
        if had_destination:
            os.rename(backup, destination)
        raise
    try:
        if had_destination:
            shutil.rmtree(backup)
    except BaseException:
        os.rename(destination, staging)
        os.rename(backup, destination)
        shutil.rmtree(staging, ignore_errors=True)
        raise


def publish(root, destination, approved=False, cache=None):
    root = Path(root).resolve()
    destination = Path(destination).resolve()
    destination.parent.mkdir(parents=True, exist_ok=True)
    if destination.is_symlink() or (destination.exists() and not destination.is_dir()):
        raise ValueError("publish destination must be a real directory")
    staging = Path(tempfile.mkdtemp(prefix=".javagen-staging-", dir=destination.parent))
    staging.rmdir()
    try:
        prepare(root, staging, approved=approved, cache=cache, previous=destination)
        replace_directory(staging, destination)
    except BaseException:
        if staging.exists():
            shutil.rmtree(staging, ignore_errors=True)
        raise
    return destination


def dev_source_paths(root):
    cli_root = root / "javagen-cli"
    paths = []
    main_src = cli_root / "src" / "main"
    if main_src.is_dir():
        paths.append(main_src)
        for item in main_src.rglob("*"):
            if item.name == ".DS_Store":
                continue
            paths.append(item)
    for rel in (
        "build.gradle.kts",
        "settings.gradle.kts",
        "gradle.lockfile",
        "gradle/verification-metadata.xml",
        "legal/README.md",
    ):
        candidate = cli_root / rel
        if candidate.is_file():
            paths.append(candidate)
    return paths


def check_fresh(root, directory):
    root = Path(root).resolve()
    directory = Path(directory).resolve()
    mf = verify(directory, require_approved=False)

    connector = root / "internal" / "assets" / "dist" / "NoOneConnector.class"
    if not connector.is_file():
        raise ValueError(f"missing connector: {connector}")
    if mf["connector_sha256"] != sha256(connector):
        raise ValueError("connector_sha256 is stale")

    sbom = canonical_sbom(directory / "sbom.json")
    check_lockfile(sbom, root)
    check_gradle_verification(root, sbom, mf["dependency_lock"])

    legal_readme = root / "javagen-cli" / "legal" / "README.md"
    published_readme = directory / "licenses" / "README.md"
    if (
        not legal_readme.is_file()
        or not published_readme.is_file()
        or sha256(legal_readme) != sha256(published_readme)
    ):
        raise ValueError("licenses/README.md is stale")

    staged_jar = root / "javagen-cli" / "build" / "javagen-dist" / "javagen-cli.jar"
    if staged_jar.is_file() and mf["cli_jar_sha256"] != sha256(staged_jar):
        raise ValueError("javagen-cli.jar is stale relative to staged dist")

    published_mtime_ns = min(
        (directory / "javagen-cli.jar").stat().st_mtime_ns,
        (directory / "manifest.json").stat().st_mtime_ns,
    )
    for path in dev_source_paths(root):
        if path.stat().st_mtime_ns > published_mtime_ns:
            raise ValueError(
                f"javagen-cli source is newer than published output: {path.relative_to(root)}"
            )
    return mf


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if len(argv) < 2:
        raise ValueError("usage: javagen_distribution.py prepare|verify|publish|check-fresh ...")
    command = argv[0]
    if command == "verify":
        directory = Path(argv[1])
        require_approved = "--release" in argv[2:]
        mf = verify(directory, require_approved=require_approved)
        print(f"verified {directory} ({len(mf['dependency_lock'])} runtime JARs; {mf['license_review']['status']})")
    elif command == "check-fresh":
        if len(argv) != 3:
            raise ValueError("usage: javagen_distribution.py check-fresh ROOT DIRECTORY")
        root, destination = Path(argv[1]).resolve(), Path(argv[2]).resolve()
        mf = check_fresh(root, destination)
        print(f"fresh {destination} ({len(mf['dependency_lock'])} runtime JARs; {mf['license_review']['status']})")
    elif command in ("prepare", "publish"):
        if len(argv) != 4 or argv[3] not in ("pending", "approved"):
            raise ValueError(f"usage: javagen_distribution.py {command} ROOT DIRECTORY pending|approved")
        root, destination = Path(argv[1]).resolve(), Path(argv[2]).resolve()
        approved = argv[3] == "approved"
        if command == "prepare":
            prepare(root, destination, approved=approved)
        else:
            publish(root, destination, approved=approved)
        print(f"{'prepared' if command == 'prepare' else 'published'} {destination} ({'approved' if approved else 'pending'})")
    else:
        raise ValueError("unknown command")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, zipfile.BadZipFile) as exc:
        print(f"javagen distribution: {exc}", file=sys.stderr)
        sys.exit(1)
