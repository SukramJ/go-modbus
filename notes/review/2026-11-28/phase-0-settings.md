# Phase 0 — repository settings for the owner (go-modbus, held)

Decision 10 ("All") and decision 16: each change below as an exact `gh api`
call. **None of them has been run.** The owner runs them, in this order,
after the phase-0 pull request has merged (step 5 names the new CI jobs
`cover` and `cross-check`, which exist on `main` only after the merge).

State read on 2026-11-29 (read-only `gh api`): required checks `lint`,
`test (ubuntu-latest)`, `test (macos-latest)`, `test (windows-latest)`,
`fuzz-smoke`, `codeql (go)`, all `app_id: null`, strict; `enforce_admins`
false; rulesets `[]`; immutable releases off (verifier, MB-P0-sup-23);
`sha_pinning_required` false (threat model, MB-P0-sup-22).

## 1. Tag ruleset for `v*` (MB-P0-sup-23)

Release tags can be created only by a repository admin and can never be
moved or deleted. The workflow half (`release-on-tag.yml` on `v*` only) is
in the pull request.

```sh
gh api -X POST repos/SukramJ/go-modbus/rulesets --input - <<'EOF'
{
  "name": "release tags",
  "target": "tag",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}},
  "rules": [
    {"type": "creation"},
    {"type": "update"},
    {"type": "deletion"},
    {"type": "non_fast_forward"}
  ],
  "bypass_actors": [
    {"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}
  ]
}
EOF
```

`actor_id` 5 is the built-in admin role; the bypass applies to `creation`
as well, so the owner can still tag a release. To forbid moving a tag even
for the owner, drop the bypass after the release tag of this review exists
(then `update` and `deletion` hold for everyone; `creation` would need the
bypass again for the next release).

## 2. Immutable releases (MB-P0-sup-23, verifier correction)

```sh
gh api -X PUT repos/SukramJ/go-modbus/immutable-releases
```

Applies to releases published afterwards; v0.1.0 and v0.2.0 stay mutable.

## 3. `enforce_admins` on `main` (decision 10)

```sh
gh api -X POST repos/SukramJ/go-modbus/branches/main/protection/enforce_admins
```

After this the owner's own pushes and merges also need the required checks.

## 4. SHA pinning required for actions (MB-P0-sup-22)

```sh
gh api -X PUT repos/SukramJ/go-modbus/actions/permissions \
  -F enabled=true -f allowed_actions=all -F sha_pinning_required=true
```

Every `uses:` in `.github/workflows/` is pinned to a full SHA with a
version comment (checked at the pull request's HEAD), so nothing breaks.

## 5. Required checks pinned to GitHub Actions, app 15368 (MB-P0-sup-24)

Includes the two new jobs of the pull request, `cover` and `cross-check`.
`vuln` is left out on purpose: a new standard-library advisory would block
every merge until the Go pin is raised; it runs on every push and weekly
and is visible, but the owner may add
`{"context":"vuln","app_id":15368}` to make it blocking.

```sh
gh api -X PATCH repos/SukramJ/go-modbus/branches/main/protection/required_status_checks --input - <<'EOF'
{"strict": true, "checks": [
  {"context": "lint", "app_id": 15368},
  {"context": "test (ubuntu-latest)", "app_id": 15368},
  {"context": "test (macos-latest)", "app_id": 15368},
  {"context": "test (windows-latest)", "app_id": 15368},
  {"context": "cover", "app_id": 15368},
  {"context": "fuzz-smoke", "app_id": 15368},
  {"context": "cross-check", "app_id": 15368},
  {"context": "codeql (go)", "app_id": 15368}
]}
EOF
```

## Check after running

```sh
gh api repos/SukramJ/go-modbus/rulesets --jq '.[].name'
gh api repos/SukramJ/go-modbus/immutable-releases --jq .enabled
gh api repos/SukramJ/go-modbus/branches/main/protection/enforce_admins --jq .enabled
gh api repos/SukramJ/go-modbus/actions/permissions --jq .sha_pinning_required
gh api repos/SukramJ/go-modbus/branches/main/protection/required_status_checks --jq '.checks'
```
