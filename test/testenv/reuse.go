/*
Copyright © 2023 - 2026 SUSE LLC

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package testenv

import (
	"context"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/cluster-api/test/framework"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/rancher/turtles/test/e2e"
	turtlesframework "github.com/rancher/turtles/test/framework"
)

// ReuseExistingSetupInput represents the input parameters for ReuseExistingSetup.
type ReuseExistingSetupInput struct {
	// BootstrapClusterProxy is the cluster proxy for the bootstrap cluster.
	BootstrapClusterProxy framework.ClusterProxy

	// UseExistingCluster specifies whether the suite runs against an existing cluster.
	UseExistingCluster bool `env:"USE_EXISTING_CLUSTER"`

	// WaitInterval is how long to wait for Rancher and Turtles to be available on the existing cluster.
	WaitInterval []interface{} `envDefault:"5m,10s"`
}

// ReuseExistingSetupResult represents the result of ReuseExistingSetup.
type ReuseExistingSetupResult struct {
	// Reused is true when the existing cluster was already set up by a previous run of the same suite,
	// so the suite can skip installing the ingress, Gitea, the charts and Rancher.
	Reused bool

	// RancherHostname is the hostname Rancher was installed with. Only set when Reused is true.
	RancherHostname string
}

// ReuseExistingSetup checks if the suite can reuse the setup of a previous run.
// This is the case when USE_EXISTING_CLUSTER=true and both Rancher and the Turtles controller are
// already installed on the cluster (for example, a kind cluster kept with SKIP_RESOURCE_CLEANUP=true).
// It only skips setup work. The specs, and what they verify, stay the same.
// The cluster must have been set up by the same suite, as each suite installs different components.
func ReuseExistingSetup(ctx context.Context, input ReuseExistingSetupInput) ReuseExistingSetupResult {
	Expect(turtlesframework.Parse(&input)).To(Succeed(), "Failed to parse environment variables")

	Expect(ctx).NotTo(BeNil(), "ctx is required for ReuseExistingSetup")
	Expect(input.BootstrapClusterProxy).ToNot(BeNil(), "BootstrapClusterProxy is required for ReuseExistingSetup")

	if !input.UseExistingCluster {
		return ReuseExistingSetupResult{}
	}

	rancher := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: rancherName, Namespace: e2e.RancherNamespace}}
	turtles := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "rancher-turtles-controller-manager", Namespace: e2e.RancherTurtlesNamespace}}

	for _, deployment := range []*appsv1.Deployment{rancher, turtles} {
		err := input.BootstrapClusterProxy.GetClient().Get(ctx, client.ObjectKeyFromObject(deployment), deployment)
		if apierrors.IsNotFound(err) {
			By("Existing cluster is not set up yet (deployment " + deployment.Namespace + "/" + deployment.Name + " not found), running the full setup")
			return ReuseExistingSetupResult{}
		}

		Expect(err).ToNot(HaveOccurred(), "Failed to get deployment %s/%s", deployment.Namespace, deployment.Name)
	}

	By("Reusing the setup of the existing cluster: skipping ingress, Gitea, charts and Rancher installation")

	for _, deployment := range []*appsv1.Deployment{rancher, turtles} {
		framework.WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
			Getter:     input.BootstrapClusterProxy.GetClient(),
			Deployment: deployment,
		}, input.WaitInterval...)
	}

	// Rancher was installed with its hostname as the host of the Rancher ingress.
	hostname := turtlesframework.GetIngressHost(ctx, turtlesframework.GetIngressHostInput{
		GetLister:        input.BootstrapClusterProxy.GetClient(),
		IngressName:      rancherName,
		IngressNamespace: e2e.RancherNamespace,
		IngressRuleIndex: 0,
	})
	Expect(hostname).ToNot(BeEmpty(), "Rancher ingress has no host")

	deleteLeftoverGitRepos(ctx, input)

	return ReuseExistingSetupResult{
		Reused:          true,
		RancherHostname: hostname,
	}
}

// rancherName is the name of the Rancher deployment and ingress.
const rancherName = "rancher"

// fleetGitRepoNamespace is the namespace where the specs create their Fleet GitRepos.
const fleetGitRepoNamespace = "fleet-local"

// deleteLeftoverGitRepos deletes the Fleet GitRepos created by previous runs on the existing cluster, and waits until
// Fleet removed what they deployed. Specs do not delete their GitRepos, as a normal run deletes the whole cluster.
// On a reused cluster, a leftover GitRepo still owns the resources (e.g. a ClusterClass) that the new run deploys
// again, and Fleet fails to deploy them with an "already exists" error.
func deleteLeftoverGitRepos(ctx context.Context, input ReuseExistingSetupInput) {
	cl := input.BootstrapClusterProxy.GetClient()

	gitRepos := &unstructured.UnstructuredList{}
	gitRepos.SetGroupVersionKind(schema.GroupVersionKind{Group: "fleet.cattle.io", Version: "v1alpha1", Kind: "GitRepoList"})
	Expect(cl.List(ctx, gitRepos, client.InNamespace(fleetGitRepoNamespace))).To(Succeed(), "Failed to list Fleet GitRepos")

	if len(gitRepos.Items) == 0 {
		return
	}

	for i := range gitRepos.Items {
		gitRepo := &gitRepos.Items[i]
		By(fmt.Sprintf("Deleting Fleet GitRepo %s/%s left by a previous run", gitRepo.GetNamespace(), gitRepo.GetName()))
		Expect(client.IgnoreNotFound(cl.Delete(ctx, gitRepo))).To(Succeed(), "Failed to delete GitRepo %s", gitRepo.GetName())
	}

	By("Waiting for Fleet to remove the resources deployed by the deleted GitRepos")
	Eventually(func(g Gomega) {
		remaining := &unstructured.UnstructuredList{}
		remaining.SetGroupVersionKind(gitRepos.GroupVersionKind())
		g.Expect(cl.List(ctx, remaining, client.InNamespace(fleetGitRepoNamespace))).To(Succeed())
		g.Expect(remaining.Items).To(BeEmpty(), "GitRepos are still being deleted")

		// Bundle deployments created from a GitRepo carry its name in this label.
		bundleDeployments := &unstructured.UnstructuredList{}
		bundleDeployments.SetGroupVersionKind(schema.GroupVersionKind{Group: "fleet.cattle.io", Version: "v1alpha1", Kind: "BundleDeploymentList"})
		g.Expect(cl.List(ctx, bundleDeployments, client.HasLabels{"fleet.cattle.io/repo-name"})).To(Succeed())
		g.Expect(bundleDeployments.Items).To(BeEmpty(), "Bundle deployments of the deleted GitRepos are still being removed")
	}, input.WaitInterval...).Should(Succeed())
}
