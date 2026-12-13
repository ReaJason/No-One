# javagen combined-distribution review

`class-obf:1.10.1` is a runtime dependency of the bundled generator and declares
GPL-3.0. Byte Buddy, ASM, the generator modules, and their transitive libraries
remain in `lib/` as unmodified upstream artifacts. A separate process or classpath
is **not** treated as a legal exception to combined-distribution obligations.

The distribution is blocked by default. A release requires all of the following:

1. `gradle.lockfile`, Gradle dependency verification, CycloneDX `sbom.json`, and
   the manifest's per-JAR `dependency_lock` agree with the actual runtime files.
2. Every component in `manifest.json.license_inventory` has verified coordinates,
   SPDX license identity, source metadata, applicable license text, and copyright
   notices. JAR-embedded materials are extracted; `legal/sources/` supplements
   artifacts that do not embed the required text.
3. A named responsible reviewer records an explicit decision for the GPL-3.0
   combined work and all other components in `legal/review.json`. The record must
   exactly match the current file/hash inventory and reference its review ticket.
4. The reviewer-approved build uses both the matching committed record and
   `NOONE_JAVAGEN_LICENSE_APPROVED=1`. The environment variable alone is never
   sufficient. `pending` artifacts may be inspected locally but must not be
   included in desktop or cross-platform distribution packages.

No review approval is asserted by this document.
