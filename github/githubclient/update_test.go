package githubclient

import (
	"context"
	"errors"
	"testing"

	"github.com/ejoffe/spr/config"
	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
	"github.com/stretchr/testify/require"
)

// fakeGenClient records UpdatePullRequest calls. The embedded interface is nil,
// so any other method panics.
type fakeGenClient struct {
	genclient.Client
	updates []genclient.UpdatePullRequestInput
	err     error
}

func (f *fakeGenClient) UpdatePullRequest(ctx context.Context,
	input genclient.UpdatePullRequestInput) (*genclient.UpdatePullRequestResponse, error) {
	f.updates = append(f.updates, input)
	if f.err != nil {
		return nil, f.err
	}
	return &genclient.UpdatePullRequestResponse{}, nil
}

func makeUpdateTestClient(preserveTitleAndBody bool) (*client, *fakeGenClient) {
	cfg := config.EmptyConfig()
	cfg.Repo.GitHubBranch = "master"
	cfg.Repo.PRTemplateType = "stack"
	cfg.User.BranchPrefix = "spr"
	cfg.User.PreserveTitleAndBody = preserveTitleAndBody

	api := &fakeGenClient{}
	return &client{config: cfg, api: api}, api
}

func updateTestCommit(id, subject string) git.Commit {
	return git.Commit{
		CommitID:   id,
		CommitHash: "hash" + id,
		Subject:    subject,
		Body:       subject + " body",
	}
}

// TestUpdatePullRequestWritesBackBase covers the reorder path: without the
// write back, the re-parenting update compares against what GetInfo read and
// skips itself, stranding the pull request on the target branch.
func TestUpdatePullRequestWritesBackBase(t *testing.T) {
	// An always-changing body otherwise hides this.
	c, api := makeUpdateTestClient(true)

	commit1 := updateTestCommit("00000001", "commit one")
	commit2 := updateTestCommit("00000002", "commit two")

	pr := &github.PullRequest{
		ID:         "PR2",
		Number:     2,
		FromBranch: "spr/master/00000002",
		ToBranch:   "spr/master/00000001",
		Commit:     commit2,
		Title:      commit2.Subject,
	}
	info := &github.GitHubInfo{PullRequests: []*github.PullRequest{pr}}

	// Flatten onto the target branch.
	c.UpdatePullRequest(context.Background(), nil, info, nil, pr, commit2, nil)
	require.Len(t, api.updates, 1)
	require.NotNil(t, api.updates[0].BaseRefName)
	require.Equal(t, "master", *api.updates[0].BaseRefName)
	require.Equal(t, "master", pr.ToBranch, "base must be recorded on the pull request")

	// Re-parent onto the pull request below.
	c.UpdatePullRequest(context.Background(), nil, info, nil, pr, commit2, &commit1)
	require.Len(t, api.updates, 2, "re-parenting must not be skipped as unchanged")
	require.NotNil(t, api.updates[1].BaseRefName)
	require.Equal(t, "spr/master/00000001", *api.updates[1].BaseRefName)
	require.Equal(t, "spr/master/00000001", pr.ToBranch)
}

// Guards the skip that avoids a duplicate GitHub Actions run.
func TestUpdatePullRequestSkipsWhenUnchanged(t *testing.T) {
	c, api := makeUpdateTestClient(true)

	commit1 := updateTestCommit("00000001", "commit one")
	commit2 := updateTestCommit("00000002", "commit two")

	pr := &github.PullRequest{
		ID:         "PR2",
		Number:     2,
		FromBranch: "spr/master/00000002",
		ToBranch:   "spr/master/00000001",
		Commit:     commit2,
		Title:      commit2.Subject,
	}
	info := &github.GitHubInfo{PullRequests: []*github.PullRequest{pr}}

	c.UpdatePullRequest(context.Background(), nil, info, nil, pr, commit2, &commit1)
	require.Empty(t, api.updates, "nothing changed, so no API call")
}

// A failed base change must not kill the process midway through a reorder.
func TestUpdatePullRequestErrorIsNotFatal(t *testing.T) {
	c, api := makeUpdateTestClient(true)
	api.err = errors.New("boom")

	commit2 := updateTestCommit("00000002", "commit two")
	pr := &github.PullRequest{
		ID:         "PR2",
		Number:     2,
		FromBranch: "spr/master/00000002",
		ToBranch:   "spr/master/00000001",
		Commit:     commit2,
		Title:      commit2.Subject,
	}
	info := &github.GitHubInfo{PullRequests: []*github.PullRequest{pr}}

	err := c.UpdatePullRequest(context.Background(), nil, info, nil, pr, commit2, nil)

	require.ErrorContains(t, err, "boom", "the merge path has to know the retarget failed")
	require.Len(t, api.updates, 1)
	require.Equal(t, "spr/master/00000001", pr.ToBranch,
		"a failed update must not record the base as applied")
}

// Title and body are read by concurrent updates rendering the stack list.
func TestUpdatePullRequestLeavesTitleAlone(t *testing.T) {
	c, _ := makeUpdateTestClient(false)

	commit2 := updateTestCommit("00000002", "commit two")
	pr := &github.PullRequest{
		ID:         "PR2",
		Number:     2,
		FromBranch: "spr/master/00000002",
		ToBranch:   "master",
		Commit:     commit2,
		Title:      "old title",
	}
	info := &github.GitHubInfo{PullRequests: []*github.PullRequest{pr}}

	require.NoError(t, c.UpdatePullRequest(context.Background(), nil, info, nil, pr, commit2, nil))
	require.Equal(t, "old title", pr.Title)
}

// The re-parent pass after a reorder must not rewrite title and body from unpushed commits.
func TestUpdatePullRequestBaseSendsOnlyTheBase(t *testing.T) {
	c, api := makeUpdateTestClient(false)

	commit1 := updateTestCommit("00000001", "commit one")
	pr := &github.PullRequest{ID: "PR2", Number: 2, ToBranch: "master"}

	require.NoError(t, c.UpdatePullRequestBase(context.Background(), pr, &commit1))
	require.Len(t, api.updates, 1)
	require.Nil(t, api.updates[0].Title)
	require.Nil(t, api.updates[0].Body)
	require.Equal(t, "spr/master/00000001", *api.updates[0].BaseRefName)
	require.Equal(t, "spr/master/00000001", pr.ToBranch)

	require.NoError(t, c.UpdatePullRequestBase(context.Background(), pr, &commit1))
	require.Len(t, api.updates, 1, "an unchanged base needs no call")
}
