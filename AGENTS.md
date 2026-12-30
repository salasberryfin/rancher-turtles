# AGENTS.md

This guide is the primary instruction file for AI coding agents. Read `AI_POLICY.md`,
as it defines the project-level policy that governs every AI-asisted contribution.

Humans, please see `CONTRIBUTING.md` and `AI_POLICY`.

## Rules & Constraints

- Add unit tests for every change. Major new features also need to be validated
by E2E tests.
- `make lint` and `make test` must be clean before handoff.
- Do not manually edit generated files (`zz_generated.*`, `config/crd/bases`,
`config/rbac/role.yaml`). Regenerate with `make generate`.
- Do not update the Go, Kubernetes, or controller-runtime versions in go.mod,
unless explicitly asked.
- Match project style; no new dependencies without asking.
`cd test && go mod tidy` (`make generate-modules` does both).
- Tests use Ginkgo v2 + Gomega: follow the existing `suite_test.go` pattern in
each package.
- Keep chart changes consistent across `charts/rancher-turtles` and `values.schema.json`.
- Read only what the task needs: see `Structure` section.
- Never read/search: `out/`, `_artifacts/`, `bin/`, `vendor/`, `hack/crd/bases/`,
`config/crd/bases/`, `zz_generated.*.go`, `go.sum`. Scope greps to the relevant
directories (e.g. `grep -r foo internal api`). Exception: `_artifacts/` may be
read when triaging an e2e failure with the `e2e-triage` skill.

## Project Context

Rancher Turtles is a Kubernetes operator, built in Go using `controller-runtime`
that brings native-Cluster API (CAPI) support to Rancher Manager.

- Imports CAPI clusters into Rancher (creates `management.cattle.io` cluster).
- Manages CAPI providers via the `CAPIProvider` CRD (`turtles.cattle.io/v1alpha1`),
wrapping `cluster-api-operator`.
- Shipped as Helm chart (`rancher-turtles`) published to `rancher/charts` and
consumed by `rancher/rancher`.
- An additional Helm chart (`rancher-turtles-providers`) is available on prime
builds to install certified providers.
- Design decisions live in `docs/adr/`. Check titles (`ls docs/adr`) before
proposing architectural changes; read only the relevant ADR.

## Structure

| Path | Purpose |
|---|---|
| `main.go` | Manager entrypoint, flags, controller setup |
| `api/v1alpha1/` | Turtles CRD types (`CAPIProvider`, `ClusterctlConfig`) |
| `api/rancher/`, `api/fleet/` | Minimal mirrored types of Rancher/Fleet resources (not owned by us) |
| `internal/controllers/` | Reconcilers: import, CAPIProvider, clusterctl config, fleet, credentials, UI plugin |
| `internal/sync/` | Sync logic used by the CAPIProvider reconciler |
| `internal/provider/` | Rancher/wrangler provider defaults |
| `feature/` | Feature gates |
| `util/` | Shared helpers (annotations, naming, predicates) |
| `config/` | Kustomize bases; CRDs/RBAC generated here |
| `charts/` | Helm charts (source of truth for deployment) |
| `test/` | **Separate Go module**: e2e suites (`test/e2e/suites/*`), shared framework (`test/framework`) |
| `examples/` | **Separate Go module**: ClusterClasses (used in `test/e2e`) / sample clusters |
| `updatecli/`, `.github/workflows/` | Dependency bump + release automation |

## Commands

```sh
make generate        # deepcopy, CRDs, RBAC, go mod tidy; run after changing api/ types or kubebuilder markers
make lint            # golangci-lint (.golangci.yml); `make lint-fix` to autofix
make test            # unit/envtest tests (TARGET_BUILD=prime by default)
make test TEST_PKGS=./internal/sync/...   # prefer targeted runs; narrow with TEST_ARGS=-ginkgo.focus=<words>
make e2e-compile     # compile-check e2e suites (cheap; run after changing test/)
make verify          # CI check that generated files/modules are up to date
```

Do not run `make test-e2e`, `test-e2e-remote`, `make release`, `docker-*`, or `push-*`
unless explicitly asked: they need cloud creds or take a long time. If you are asked to
run any of these commands, ask the user for confirmation.

### Verifying your work

Use the cheapest check that covers the change:

1. Always: `make test TEST_PKGS=...` for the packages you changed while iterating, then
   `make lint` and the full `make test` before handoff. Changed `test/`? Also `make e2e-compile`.
2. Local e2e only when behaviour needs a real Rancher, Fleet or CAPI (cluster import, provider
   install, Helm chart, e2e code). Not for docs, refactors, unit-test-only changes, workflows,
   updatecli, or cloud-only code. You may run it without asking:
   `make test-e2e-dev GINKGO_TESTS=<suite>`. Pick the suite from what changed with the table in
   "Choosing the suite" in `test/e2e/README.md`. It prints only a short summary (full log in
   `_artifacts/`); run it in the background and wait, do not poll or read the log.
3. On failure, fix and run the same command again: it reuses the kept kind cluster. Use the
   `e2e-triage` skill only if the summary does not explain the failure.
   Reuse does not reinstall the charts: after changing `charts/` or `config/`, delete the kept
   cluster first (`kind get clusters`, `kind delete cluster --name <name>`).

To investigate a failed e2e run (local `_artifacts/`, a GitHub Actions run, or a
live kind cluster), use the `e2e-triage` skill. It only reads and reports.

## Git / PRs

- Never commit, push, or open PRs unless asked.
- Use conventional prefixes: `feat:`, `fix:`, `test:`, `chore:`, `docs:`.
- Per `AI_POLICY.md`: add an `Assisted-by: <tool/model>` trailer to AI-assisted
commits and disclose AI use in the PR description. Commits need DCO sign-off
(`git commit -s`).
- PRs follow `.github/PULL_REQUEST_TEMPLATE.md` and need a `kind/*` and `area/*`
label.

## Efficiency

- Answer from this file first; open files only when needed, and read targeted
line ranges of large files.
- Prefer `make` targets over re-deriving commands from the Makefile.
- Keep responses and diffs minimal; don't restate code you didn't change.
