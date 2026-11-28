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
