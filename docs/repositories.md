# Repository ownership

ARAM uses separate repositories where components have different portability,
release, or evidence requirements. The split is not a microservice exercise;
it prevents UI dependencies and reverse-engineering data from leaking into the
headless core.

## Active repositories

| Repository | Owns | Must not own |
|---|---|---|
| `aram-core` | Machine and CPU contracts, safe loaders, profiles, WIPI/OEM runtime, state and debugger services | Windows, Android, or Ebitengine UI code |
| `aram-frontend` | Shared Ebitengine screens, commands, settings, keyboard/gamepad/touch UI, platform host bridges | WIPI parsing, guest execution, device internals |
| `aram-emu` | Integration adapter, release manifests, platform packaging, project roadmap and acceptance gates | Copies of sibling implementation |
| `aram-networkd` | Localhost daemon, handset authentication, SMS mailboxes, rankings, virtual purchase and game protocols, HTTP and TCP clients | Guest execution, UI |
| `aram-test` | Black-box probe orchestration, authorized corpus runs, compatibility deltas, history, and failure triage | Emulator implementation or proprietary inputs |
| `aram-cheat` | Per-title cheat catalogs keyed by input SHA-256, schema, and catalog validation | Game files, dumps, assets, or emulator code |
| `anycall_magichole` | Reverse-engineering notes, scripts, traces, recovered structures, executable reference | Clean-room product implementation claims |

Their Git histories remain independent. `aram-cheat` is data the product reads
at runtime rather than a build input, so a cheat ships without a release and
without pinning a new component revision.

## Planned repositories

These are roadmap boundaries, not repositories to create prematurely:

- `aram-specs`: machine-readable WIPI, carrier, OEM, device, and ABI
  descriptions after the schema is stable enough to have independent users;
- `aram-compatibility`: public or separately distributable compatibility
  results extracted from private `aram-test` reports after the reporting
  schema and privacy review are complete;
- `aram-wipi-sdk`: clean development headers, stubs, examples, and tooling
  after enough WIPI behavior is understood to support third-party programs.

Until those extraction criteria are met, specifications and compatibility
contracts stay with `aram-core` or this repository. Avoid creating empty
repositories whose only content is a future idea.

## Versioning and integration

- Each code repository tags its own semantic version.
- `product-components.json` pins exact core, frontend, networkd, RG DS Ebitengine
  fork, and `aram-test` runner revisions for a product build.
- Development may use a local Go workspace; CI and releases use reproducible
  tagged or commit-pinned dependencies.
- Contract changes land with a migration document before the integration pin
  advances.
- Release artifacts are produced by integration workflows, not copied into
  Git.

Component Nightly notifications select candidate core/frontend SHAs without
changing the product lock. The reusable workspace gate tests those candidates
against an exact product revision, runs the ordered ownership checks, and runs
`aram-test all --force --jobs 4 --slices 4096`, including its checked-in SDK
fixtures. It fetches no private corpus. Promotion proceeds only if `main`
still equals the tested product revision; concurrent product changes require a
new validation. Both Nightly and stable publication also require this gate for
the exact revisions used to package the artifacts. Privacy-safe compatibility
reports remain workflow artifacts, separate from the downloadable release.

The `aram-test` repository is private. Add a dedicated, read-only deploy key
to that repository and store its private key in the `aram-emu` Actions secret
`ARAM_TEST_DEPLOY_KEY`. Both build and component-sync workflows explicitly pass
only that secret to the reusable gate. Checkout does not persist credentials;
the key grants no access to other repositories and cannot push test-runner changes.
To rotate it, register the new public key on `aram-test`, update the secret,
verify a complete gate run, then remove the old deploy key.

Fork pull requests run the public platform checks without the private runner
credential. The complete private-runner gate runs for same-repository pull requests,
branch builds, and releases, and is mandatory before promotion or publication.
