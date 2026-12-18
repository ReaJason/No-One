# javagen distribution license inventory

`class-obf:1.10.1` is a runtime dependency of the bundled generator and declares
GPL-3.0. Byte Buddy, ASM, the generator modules, and their transitive libraries
remain in `lib/` as unmodified upstream artifacts.

`manifest.json.license_inventory` records each runtime JAR's Maven coordinates,
SHA-256, CycloneDX bom-ref, license declarations, and embedded license materials.
`licenses/` contains the extracted license and notice texts referenced by that
inventory. `gradle.lockfile`, Gradle dependency verification, `sbom.json`, and the
manifest's per-JAR `dependency_lock` are cross-checked against the runtime files
before packaging.

License review approval is not a precondition for producing desktop or
cross-platform distribution packages.
