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
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"sigs.k8s.io/cluster-api/test/framework"
	"sigs.k8s.io/cluster-api/util"

	turtlesframework "github.com/rancher/turtles/test/framework"
)

// examplesBranch is the branch the examples folder is pushed to.
const examplesBranch = "main"

// PushExamplesToGiteaInput represents the input parameters for PushExamplesToGitea.
type PushExamplesToGiteaInput struct {
	// BootstrapClusterProxy is the cluster proxy for the bootstrap cluster.
	BootstrapClusterProxy framework.ClusterProxy

	// RootDir is the root of the repository checkout.
	RootDir string `env:"ROOT_DIR"`

	// GiteaUsername is the username for Gitea authentication.
	GiteaUsername string `env:"GITEA_USER_NAME"`

	// GiteaPassword is the password for Gitea authentication.
	GiteaPassword string `env:"GITEA_USER_PWD"`
}

// PushExamplesToGiteaResult represents the result of PushExamplesToGitea.
type PushExamplesToGiteaResult struct {
	// Repo is the URL of the Gitea repository holding the examples folder.
	Repo string

	// Branch is the branch holding the examples folder.
	Branch string
}

// PushExamplesToGitea pushes the examples folder of the current checkout (including uncommitted changes) to a new
// repository in the Gitea server of the management cluster, so Fleet GitRepos can use it. This way the ClusterClasses
// under test are always the ones of the code under test, and no remote repository is needed.
func PushExamplesToGitea(ctx context.Context, input PushExamplesToGiteaInput) PushExamplesToGiteaResult {
	Expect(turtlesframework.Parse(&input)).To(Succeed(), "Failed to parse environment variables")

	Expect(ctx).NotTo(BeNil(), "ctx is required for PushExamplesToGitea")
	Expect(input.BootstrapClusterProxy).ToNot(BeNil(), "BootstrapClusterProxy is required for PushExamplesToGitea")
	Expect(input.RootDir).ToNot(BeEmpty(), "RootDir is required for PushExamplesToGitea")
	Expect(input.GiteaUsername).ToNot(BeEmpty(), "GiteaUsername is required for PushExamplesToGitea")
	Expect(input.GiteaPassword).ToNot(BeEmpty(), "GiteaPassword is required for PushExamplesToGitea")

	giteaAddress := GiteaAddress(ctx, GiteaAddressInput{BootstrapClusterProxy: input.BootstrapClusterProxy})

	By("Pushing the examples folder to Gitea at " + giteaAddress)

	repoDir, err := os.MkdirTemp("", "examples-repo")
	Expect(err).ToNot(HaveOccurred(), "Failed to create temp dir for the examples repository")

	defer os.RemoveAll(repoDir)

	examples := filepath.Join(input.RootDir, "examples")
	Expect(os.CopyFS(filepath.Join(repoDir, "examples"), os.DirFS(examples))).To(Succeed(), "Failed to copy %s", examples)

	branchRef := commitAll(repoDir)

	// A new repository per call: Gitea fails to create a repository that already exists.
	repoName := "examples-" + util.RandomString(6)
	turtlesframework.GiteaCreateRepo(ctx, turtlesframework.GiteaCreateRepoInput{
		ServerAddr: giteaAddress,
		RepoName:   repoName,
		Username:   input.GiteaUsername,
		Password:   input.GiteaPassword,
	})

	repoURL := fmt.Sprintf("%s/%s/%s.git", giteaAddress, input.GiteaUsername, repoName)

	turtlesframework.GitSetRemote(ctx, turtlesframework.GitSetRemoteInput{
		RepoLocation: repoDir,
		RemoteURL:    repoURL,
		Username:     input.GiteaUsername,
		Password:     input.GiteaPassword,
	})

	// Force push: Gitea creates the repository with an initial commit.
	turtlesframework.GitPush(ctx, turtlesframework.GitPushInput{
		RepoLocation: repoDir,
		// go-git does not resolve HEAD in a refspec, so the branch created by the commit is pushed.
		RefSpec:  branchRef + ":refs/heads/" + examplesBranch,
		Username: input.GiteaUsername,
		Password: input.GiteaPassword,
		Force:    true,
	})

	return PushExamplesToGiteaResult{Repo: repoURL, Branch: examplesBranch}
}

// commitAll creates a git repository in dir with a single commit containing all its files, and returns the
// reference of the branch holding the commit (e.g. refs/heads/master).
func commitAll(dir string) string {
	repo, err := git.PlainInit(dir, false)
	Expect(err).ToNot(HaveOccurred(), "Failed to init git repository in %s", dir)

	worktree, err := repo.Worktree()
	Expect(err).ToNot(HaveOccurred(), "Failed to get worktree of %s", dir)

	Expect(worktree.AddWithOptions(&git.AddOptions{All: true})).To(Succeed(), "Failed to add files in %s", dir)

	_, err = worktree.Commit("examples folder for e2e Fleet GitRepos", &git.CommitOptions{
		Author: &object.Signature{Name: "turtles-e2e", Email: "turtles-e2e@localhost", When: time.Now()},
	})
	Expect(err).ToNot(HaveOccurred(), "Failed to commit files in %s", dir)

	head, err := repo.Head()
	Expect(err).ToNot(HaveOccurred(), "Failed to get HEAD of %s", dir)

	return head.Name().String()
}
