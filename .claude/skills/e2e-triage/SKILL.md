---
name: e2e-triage
description: Triage a failed Rancher Turtles e2e run (local `_artifacts/`, a GitHub Actions run, or a live kind cluster) and return a root-cause hypothesis with evidence and a flake/infra/real-bug verdict. Use when asked to look at, triage, or explain an e2e failure (e.g. "/e2e-triage", "/e2e-triage 12345678901", "/e2e-triage https://github.com/rancher/turtles/actions/runs/...").
argument-hint: "[GitHub Actions run id or URL | path to an artifacts folder] (default: ./_artifacts)"
allowed-tools:
  - Read
  - Grep
  - Glob
  - Bash(ls *)
  - Bash(find *)
  - Bash(grep *)
  - Bash(head *)
  - Bash(tail *)
  - Bash(wc *)
  - Bash(git log *)
  - Bash(git diff *)
  - Bash(git show *)
  - Bash(gh run view *)
  - Bash(gh run list *)
  - Bash(gh run download *)
  - Bash(gh pr view *)
  - Bash(kind get *)
  - Bash(kubectl get *)
  - Bash(kubectl describe *)
  - Bash(kubectl logs *)
  - Bash(kubectl events *)
---

# E2E triage

Find out why an e2e run failed, using the smallest number of files possible, and report it in the format at the end.

This skill only reads. Do not edit product code, do not re-run e2e, do not delete clusters or artifacts. If a fix is obvious, describe it in the report. Fixes to e2e code in `test/` can be proposed. For product bugs, propose an issue instead of a patch.

## 0. Get the artifacts

- **No argument**: use `./_artifacts`. Check `collected.timestamp` files or `ls -lt` to make sure they belong to the run you are triaging and are not left over from an older run.
- **GitHub Actions run id or URL**:
  1. `gh run view <id> --json jobs --jq '.jobs[] | select(.conclusion=="failure") | .name'` to find the failed jobs.
  2. `gh run view <id> --log-failed | tail -n 300` to read the Ginkgo summary. This often gives the answer before you download anything.
  3. Only if needed: `gh run download <id> -n <artifact-name> -D /tmp/e2e-triage-<id>`. Artifact names are `artifacts_<matrix name>` (e2e-short, run-e2e-suite), `artifacts_vsphere` or `artifacts-<flavor>` (chart tests). Use `gh run view <id> --json artifacts` if unsure.
- **Live cluster** (the run kept its cluster with `SKIP_RESOURCE_CLEANUP=true`): `kind get clusters`, then use `kubectl` with the matching context or kubeconfig. Only read.
- **`make test-e2e-dev` run**: its full output is in `_artifacts/e2e-dev-<suite>.log` (plain text). Search it, never read it whole: `grep -n '\[FAILED\]\|^Summarizing\|BeforeSuite node failed' <log>`, then read a few lines around the hits. Its kept cluster is still running (`kind get kubeconfig --name <cluster>`).

## 1. Find which spec failed and where

Start from the test result, not from the logs.

- `grep -n 'status="failed"\|status="timedout"\|status="panicked"' <artifacts>/junit.e2e_suite.1.xml`
- Read the `<failure>` message of each failed testcase: it has the Gomega assertion, the file and line in `test/`, and often the timeout that expired.
- Open the referenced line in `test/e2e/specs/` or `test/testenv/` to see **what condition was being waited on** (for example: Rancher cluster ready, CAPIProvider ready, Fleet bundle ready, machine count). That condition tells you which controller to look at.
- If `[SynchronizedBeforeSuite]` failed, the problem is setup (kind, ingress, Gitea, Rancher install, Turtles system chart), not a spec. Go straight to section 3 and look at `cattle-system` and `cattle-turtles-system`.

## 2. Artifacts layout

```
_artifacts/
  junit.e2e_suite.1.xml                     # results, start here
  <mgmt-cluster>/                           # e.g. rancher-turtles-e2e-capiprovider-xxxxxx
    bootstrap/                              # crust-gather dump of the management cluster
      namespaces/<ns>/<group-version>/<kind>/<name>.yaml
      namespaces/<ns>/v1/pod/<pod>/<container>/current.log   (previous.log after a restart)
      cluster/<group-version>/...           # cluster-scoped objects (e.g. management.cattle.io-v3)
    cluster-<name>-<bootstrap|workload>-<spec>/   # dumps taken during a spec, same layout
  clusters/<mgmt-cluster>/resources/<spec-namespace>/events.log   # events per spec namespace
  etcd/                                     # etcd key and size dumps (etcd checks only)
  repository/                               # clusterctl local repository (rarely useful)
```

Namespaces worth knowing on the management cluster:

| Namespace | What runs there |
|---|---|
| `cattle-turtles-system` | Turtles controller (import, CAPIProvider, clusterctl config, Fleet) |
| `cattle-capi-system` | core CAPI controller |
| `capd-system`, `capa-system`, `capz-system`, `capg-system`, `capv-system`, ... | infrastructure providers |
| `rke2-bootstrap-system`, `rke2-control-plane-system` | CAPRKE2 |
| `cattle-system` | Rancher itself, system chart operations (`helm-operation-*`) |
| `cattle-fleet-system`, `fleet-default`, `fleet-local` | Fleet controller and bundles |
| `<spec>-xxxxxx` (e.g. `creategitops-abc123`) | the CAPI cluster objects of one spec |

Useful searches (scope them to one `<mgmt-cluster>` folder):

- Errors from Turtles: `grep -h -i 'error\|panic' <mgmt>/bootstrap/namespaces/cattle-turtles-system/v1/pod/*/manager/current.log | tail -n 50`
- Controller restarts: `find <mgmt> -name previous.log` (any hit means a container crashed, read its tail).
- Cluster and machine state: the `*.yaml` under `<mgmt>/bootstrap/namespaces/<spec-ns>/cluster.x-k8s.io-v1beta2/` and `controlplane.cluster.x-k8s.io-v1beta2/`. Read `status.conditions`, not the whole object.
- Spec events: `clusters/<mgmt>/resources/<spec-ns>/events.log`, look for `Warning`.

## 3. Follow the chain

Walk the provisioning chain and stop at the first link that is not healthy. The first broken link is usually the cause; everything after it is a symptom.

1. Provider installed: the CAPIProvider and the provider Deployment are ready (`turtles.cattle.io-v1alpha1/capiprovider`, provider namespace pods).
2. Cluster objects created: Cluster, control plane and infrastructure objects exist in the spec namespace (for GitOps specs, the Fleet bundle was deployed first).
3. Infrastructure ready: infrastructure cluster and machines have `Ready` true. If not, read the infrastructure provider log.
4. Control plane ready: control plane object conditions and the control plane provider log (CAPRKE2 or kubeadm).
5. Import into Rancher: the Turtles import controller created the `management.cattle.io` cluster and the cluster agent connected. Read the Turtles log for the cluster name, and the Rancher cluster object under `cluster/management.cattle.io-v3/`.
6. Deletion (if the spec failed during cleanup): objects stuck with `deletionTimestamp` and remaining finalizers.

Match log timestamps with the time the failing wait started (in the Ginkgo output or `failure` message). Logs from before or long after that window are usually noise.

## 4. Classify

- **Infra**: the environment failed, not the code. Signs: image pull errors or registry rate limits, cloud quota or capacity errors, kind or docker failures, DNS or network timeouts to external hosts, ngrok problems, runner out of disk.
- **Flake**: timing or ordering problem in the test or the product that passes on retry. Signs: the condition became true shortly after the timeout, a race between two controllers, the same spec passed on another recent run of the same commit (`gh run list --workflow <file> --branch <branch> -L 10`).
- **Real bug**: a deterministic error in Turtles, a provider, or the test. Signs: the same error on every attempt, a clear error message in a controller log, a regression that lines up with a recent commit (`git log --oneline -20 -- <relevant path>`).

If the evidence is not strong enough to tell, say so and name the one extra piece of data that would decide it (for example "rerun with `SKIP_RESOURCE_CLEANUP=true` and check the CAPRKE2 log for the machine bootstrap").

## 5. Report

Keep it short. Use this format:

```
## E2E triage: <suite> / <spec>

Verdict: infra | flake | real bug | unclear
Confidence: high | medium | low

Failed at: <test file:line>, waiting for <condition>, timed out after <duration>

First broken link: <step from section 3> (<object kind/name>)

Evidence:
- <file path>: <the 1-3 log lines or condition that matter>
- <file path>: ...

Root cause (hypothesis): <one or two sentences>

Next step: <rerun | fix in test/ (describe) | open an issue for <repo> (one-line summary) | collect <specific data>>
```

Quote paths relative to the artifacts folder so the user can open them. Do not paste whole logs or whole YAML objects.
