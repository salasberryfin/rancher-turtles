#!/usr/bin/env bash

# Copyright © 2023 - 2026 SUSE LLC
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Runs one e2e suite on a local kind cluster that is kept between runs. Used by `make test-e2e-dev`.
# See "Quick local runs" in test/e2e/README.md.
#
# - No kept cluster for the suite: run the suite on a new kind cluster and keep it.
# - Kept cluster found: rebuild the Turtles image, load it and restart the controller only if the
#   image changed, then run the suite again on that cluster, skipping the setup already done there.
# - The chart upgrade suites test the install itself, so they always run on a new cluster that is
#   deleted at the end.
#
# The full output goes to a log file. Only a short summary is printed, with the failures if any.
#
# Usage: e2e-dev.sh <suite> <turtles e2e image>
#   <suite> is one suite folder (e.g. test/e2e/suites/gitops-provisioning) or its name.

set -euo pipefail

TURTLES_NAMESPACE="cattle-turtles-system"
TURTLES_DEPLOYMENT="rancher-turtles-controller-manager"
CLUSTER_PREFIX="rancher-turtles-e2e-"
# Absolute path: ginkgo runs each suite from its own package folder.
STATE_DIR="${PWD}/out/e2e-dev"

suite_path="${1:-}"
IMAGE="${2:-}"
if [[ -z "${suite_path}" || "${suite_path}" == *" "* || -z "${IMAGE}" ]]; then
    echo "Usage: $0 <suite> <turtles e2e image>  (exactly one suite, got: '${suite_path}')" >&2
    exit 1
fi
suite=$(basename "${suite_path}")
suite_path="test/e2e/suites/${suite}"

ARTIFACTS="${ARTIFACTS:-${PWD}/_artifacts}"
LOG="${ARTIFACTS}/e2e-dev-${suite}.log"
mkdir -p "${ARTIFACTS}" "${STATE_DIR}"
: > "${LOG}"
echo "Full log: ${LOG} (follow it with: tail -f ${LOG})"

# Plain text in the log: no color codes to filter out.
export GINKGO_NO_COLOR=TRUE

# run runs a preparation step with its output in the log. On failure it prints the end of the log.
run() {
    if ! "$@" >> "${LOG}" 2>&1; then
        echo "FAILED: $*"
        tail -n 30 "${LOG}"
        exit 1
    fi
}

# run_suite runs the suite with its output in the log, then prints the result and the failures.
run_suite() {
    local status=0
    "$@" >> "${LOG}" 2>&1 || status=$?

    grep -E "^Ran [0-9]+ of|^(SUCCESS|FAIL)!" "${LOG}" || echo "The suite did not run. End of the log:"
    if [[ "${status}" -ne 0 ]]; then
        if grep -qE "^Ran [0-9]+ of" "${LOG}"; then
            # Where each failure happened, then the first failure messages.
            sed -n '/^Summarizing [0-9]* Failure/,/^Ran [0-9]* of/p' "${LOG}" | grep -v "^Ran "
            echo "Failure messages:"
            grep -A6 "^ *\[FAILED\] " "${LOG}" | grep -v "^ *\[FAILED\] in \[" | head -n 40 | cut -c1-400
        else
            tail -n 30 "${LOG}"
        fi
        echo "Artifacts: ${ARTIFACTS}. To find the cause, use the e2e-triage skill."
    fi
    return "${status}"
}

# image_id prints the ID of the local Turtles e2e image.
image_id() {
    docker image inspect --format '{{.Id}}' "${IMAGE}"
}

echo "Checking that the e2e code compiles"
run make e2e-compile

# Each kind cluster binds the same host ports, so only one can exist at a time.
# Suites create kind clusters named rancher-turtles-e2e-<suite>-<6 random characters>.
all_clusters=$(kind get clusters 2>/dev/null | grep "^${CLUSTER_PREFIX}" || true)
own_clusters=$(echo "${all_clusters}" | grep -E "^${CLUSTER_PREFIX}${suite}-[a-z0-9]{6}$" || true)
other_clusters=$(echo "${all_clusters}" | grep -vxF -- "${own_clusters:-none}" | grep . || true)

if [[ -n "${other_clusters}" ]]; then
    echo "Another e2e kind cluster exists and uses the same host ports:" >&2
    echo "${other_clusters}" >&2
    echo "Delete it first with: kind delete cluster --name <name>" >&2
    exit 1
fi

case "${suite}" in
    chart-upgrade*)
        echo "The ${suite} suite tests the install itself: running it on a new cluster, deleted at the end"
        run_suite make test-e2e-quick GINKGO_TESTS="${suite_path}" SKIP_RESOURCE_CLEANUP=false
        exit 0
        ;;
esac

if [[ -z "${own_clusters}" ]]; then
    echo "No kept cluster for ${suite}: running on a new kind cluster and keeping it (~25 min)"
    status=0
    run_suite make test-e2e-quick GINKGO_TESTS="${suite_path}" SKIP_RESOURCE_CLEANUP=true || status=$?

    # Remember the image the new cluster runs, so the next run reloads it only after a change.
    cluster=$(kind get clusters 2>/dev/null | grep -E "^${CLUSTER_PREFIX}${suite}-[a-z0-9]{6}$" || true)
    if [[ -n "${cluster}" ]]; then
        image_id > "${STATE_DIR}/${cluster}.image"
        echo "Kept kind cluster ${cluster}. Run again with: make test-e2e-dev GINKGO_TESTS=${suite_path}"
        if grep -q "BeforeSuite node failed" "${LOG}"; then
            echo "The setup failed, so the cluster cannot be reused. Delete it before running again:"
            echo "  kind delete cluster --name ${cluster}"
        fi
    fi
    exit "${status}"
fi

if [[ $(echo "${own_clusters}" | wc -l) -gt 1 ]]; then
    echo "More than one kind cluster found for ${suite}:" >&2
    echo "${own_clusters}" >&2
    echo "Delete the old ones with: kind delete cluster --name <name>" >&2
    exit 1
fi

cluster="${own_clusters}"
kubeconfig="${STATE_DIR}/${cluster}.kubeconfig"
kind get kubeconfig --name "${cluster}" > "${kubeconfig}"

echo "Rebuilding ${IMAGE}"
run make e2e-image

loaded_image=$(cat "${STATE_DIR}/${cluster}.image" 2>/dev/null || true)
if [[ "$(image_id)" == "${loaded_image}" ]]; then
    echo "Turtles image unchanged, not reloading the controller"
else
    echo "Loading the new Turtles image into ${cluster} and restarting the controller"
    run kind load docker-image "${IMAGE}" --name "${cluster}"
    run kubectl --kubeconfig "${kubeconfig}" -n "${TURTLES_NAMESPACE}" rollout restart deployment "${TURTLES_DEPLOYMENT}"
    run kubectl --kubeconfig "${kubeconfig}" -n "${TURTLES_NAMESPACE}" rollout status deployment "${TURTLES_DEPLOYMENT}" --timeout=5m
    image_id > "${STATE_DIR}/${cluster}.image"
fi

echo "Running ${suite} on the kept cluster ${cluster}"
export EXISTING_CLUSTER_NAME="${cluster}"
export KUBECONFIG="${kubeconfig}"
run_suite make e2e-run-existing-cluster GINKGO_TESTS="${suite_path}"
