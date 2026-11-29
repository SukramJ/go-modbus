# Owner decisions, whole-codebase review

Each put as a wizard step with the recommendation first; the owner's choice
is the row. IDs are `MB-…` (`README.md`, "Finding IDs"). Decisions of the
earlier family reviews are cited as "ha2fabric decision n"
(`go-ha2fabric/notes/review/2026-11-23/decisions.md`).

## 2026-11-28, for the five libraries

The same rows stand in go-ha-catalog, go-modbus, go-mqtt, go-hamqtt and
go-hamapping. Two wizards of four questions; the owner took the
recommendation in seven of eight and chose otherwise in row 4.

| # | Subject | Decision |
| --- | --- | --- |
| 1 | Cut | **Staggered.** go-mqtt, go-hamqtt, go-hamapping: the adapted five phases of go-ha2fabric (0 basis with threat model and fuzz, 1 package pass, 2 flows and adversarial, 3 architecture, tests, docs and supply chain, 4 convergence). go-modbus and go-ha-catalog (each under 1 000 hand-written lines): **compact, three phases** (0 basis, 1 full pass including adversarial and supply chain, 2 convergence) |
| 2 | Order | **Bottom-up by dependency**: go-ha-catalog and go-modbus together, then go-mqtt, go-hamqtt, go-hamapping; fixes below are pinned before the libraries above are read |
| 3 | Releases | **One tag per repository at the end of its review.** Phase pull requests merge into main untagged; after a repository converges it is released, then one consumer lift wave (the bridges, openccu-loom, go-ha2fabric, the libraries above) |
| 4 | API breaks | **Allowed everywhere, go-mqtt included** (owner chose this over "v0 yes, go-mqtt no"): a clean API before compatibility; each break with a `CHANGELOG.md` line and a migration note; a break in go-mqtt means a `/v2` module (row 8) |
| 5 | The go-fabric-server audit (ha2fabric decision 55) | **After the five libraries**; go-ha2fabric and the server lift the new library versions in the consumer wave before the server is read |
| 6 | Trust in the threat models | **The caller trusted, the peer not**: the consuming code is trusted; everything from outside is not: the MQTT broker and its payloads (go-mqtt), the Modbus device or gateway (go-modbus), discovery payloads (go-hamqtt), Home Assistant entity data (go-hamapping); for go-ha-catalog the regeneration pipeline from Home Assistant's source is the supply-chain surface |
| 7 | Process | **As go-ha2fabric, unchanged**: every role Opus (owner rule of 2026-11-24 in place of Fable), at most five agents per phase for review and verification, at most two implementers, no sub-agents in implementer briefs, one fresh session per phase, one bundled fix pull request per phase (squash, auto-merge), open security items held back until their fix merges, owner questions as a wizard. go-ha-catalog and go-modbus run each phase in the same session, the cap counting both |
| 8 | go-mqtt v1 if a v2 is cut | **v1 frozen**: every consumer belongs to the owner and moves to v2 in the lift wave; v1 gets no further release, its README points to v2 |

## 2026-11-29, phase 0

Two wizards of four questions after the phase-0 verification (go-ha-catalog
and go-modbus together); the owner took the recommendation in seven of eight
and chose otherwise in row 16. Rows 9–10 stand family-wide; rows 11–14 concern
go-ha-catalog, row 15 go-modbus. The security rows they answer are held
(`held/phase-0-verify.md`) and are named here by ID only.

| # | Subject | Decision |
| --- | --- | --- |
| 9 | Dependabot auto-merge (CR-P0-sup-25, -26, -36; MB-P0-sup-20, -21) | **One sweep across the family**: gate on the pull request's author, auto-merge only listed update types, never auto-merge `github-actions` in a repository whose workflows hold a PAT or App key (go-ha-catalog), exclude the family libraries from auto-merge in go-hamapping |
| 10 | Repository settings (CR-P0-sup-27; MB-P0-sup-22, -23, -24) | **All**: tag ruleset for `v*`, immutable releases, `enforce_admins`, SHA pinning required, required checks pinned to app 15368; each as an exact `gh api` call, run after the owner approves it |
| 11 | Gate before a catalog release (CR-P0-sup-21, -gen-20, -gen-22) | **Environment on the tag job**: regeneration pull requests keep auto-merging behind a path allow-list (`data/`, `hacatalog.go`, `gen_vocab.go`); the tag job waits in an environment `release` for the owner's approval |
| 12 | Identity of the catalog automation (CR-P0-sup-28) | **A GitHub App** installed on go-ha-catalog only (contents and pull requests write), short-lived tokens per run; `RELEASE_PAT` is retired once the App runs |
| 13 | The regeneration job (CR-P0-sup-20, -24) | **Two jobs, caches off**: an extract job without secrets (`contents: read`) uploading `data/*.json` only; a publish job with the App token and the path allow-list; the Go cache off in every workflow that holds a write token |
| 14 | The stalled 2026.11 regeneration (CR-P0-sup-01, CR-P0-data-50) | **Model, then catch up**: phase 1 G models core's "`components` or `child_devices`" rule and adjusts `TestDeviceBundleSchema`; the catch-up to 2026.11.x runs only behind row 11's gate |
| 15 | go-modbus API and docs | **All four recommendations**: MB-P0-peer-20 README corrected, behaviour accepted; MB-P0-conc-21 `Connect` dials outside the lock; MB-P0-api-20 unit ID 0 documented, go-mtec2mqtt gets a `MODBUS_SLAVE` default in the consumer wave; MB-P0-err-01 a cancelled or expired context yields an error matching `context.Canceled` / `context.DeadlineExceeded`, `Close` during a call yields `ErrNotConnected` |
| 16 | Scope of the phase-0 fix wave | **Everything in phase 0** (owner chose this over "code and docs now, settings later"): every confirmed row of both repositories, the catalog's pipeline rework (rows 11–13), and row 9's Dependabot sweep in go-mqtt, go-hamqtt and go-hamapping in this phase; one pull request per repository; the settings of row 10 and the App of row 12 need the owner's hand |
| 17 | Who may release the catalog (CR-P1-sup-01) | **A second, release-only GitHub App**: its key only in environment `release`; a tag ruleset lets only that App and the owner create `v*` tags; the regeneration App loses tag rights |
| 18 | Scope of the 2026.11 model (decision 14, CR-P1 G design) | **Full design** (owner chose this over the verifier's trimmed cut): `device_discovery_required_one_of` checked against core's own validator, `bundle_device_info_schema`, the child-device schema, `entity_platforms`, the identifiers/connections rule; `TestDeviceBundleSchema` asserts the rule; then the catch-up to 2026.11.3 behind row 11's gate |
| 19 | Allowed actions (CR-P1-sup-23) | **Allow-list in all five libraries**: GitHub-owned actions plus the actions in use, each as an exact `gh api` call run after the owner approves it |
| 20 | Scope of the phase-1 fix wave | **Everything**: every confirmed medium, low and actionable note of both repositories, including data and API breaks (decision 4); notes without an action are accepted with a reason |
