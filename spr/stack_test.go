package spr

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/git/mockgit"
	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
	"github.com/ejoffe/spr/github/mockclient"
	"github.com/stretchr/testify/require"
)

// makeStackTestObjects switches stacks on and uses realistic PR numbers.
func makeStackTestObjects(t *testing.T, sync bool) (
	*stackediff, *mockgit.Mock, *mockclient.MockClient, *bytes.Buffer) {
	s, gitmock, githubmock, _, output := makeTestObjects(t, sync)
	s.config.Repo.GitHubStack = true
	githubmock.SequentialPRNumbers = true
	return s, gitmock, githubmock, output
}

func stackTestCommits() (git.Commit, git.Commit, git.Commit) {
	return git.Commit{
		CommitID:   "00000001",
		CommitHash: "c100000000000000000000000000000000000000",
		Subject:    "test commit 1",
	}, git.Commit{
		CommitID:   "00000002",
		CommitHash: "c200000000000000000000000000000000000000",
		Subject:    "test commit 2",
	}, git.Commit{
		CommitID:   "00000003",
		CommitHash: "c300000000000000000000000000000000000000",
		Subject:    "test commit 3",
	}
}

// openStack builds a stack whose live members are the given numbers.
func openStack(number int, prNumbers ...int) *github.Stack {
	stack := &github.Stack{Number: number, BaseRef: "master", Open: true}
	for _, n := range prNumbers {
		stack.Entries = append(stack.Entries, github.StackEntry{Number: n, State: "open"})
	}
	return stack
}

// expectCreateThreePullRequests stops short of the reconcile.
func expectCreateThreePullRequests(gitmock *mockgit.Mock, githubmock *mockclient.MockClient,
	c1, c2, c3 git.Commit) {
	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c3, &c2, &c1})
	gitmock.ExpectPushCommits([]*git.Commit{&c1, &c2, &c3})
	githubmock.ExpectCreatePullRequest(c1, nil)
	githubmock.ExpectCreatePullRequest(c2, &c1)
	githubmock.ExpectCreatePullRequest(c3, &c2)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, &c1)
	githubmock.ExpectUpdatePullRequest(c3, &c2)
}

func TestStackCreatedWhenNoneExists(t *testing.T) {
	for _, sync := range []bool{true, false} {
		t.Run(fmt.Sprintf("Sync: %v", sync), func(t *testing.T) {
			s, gitmock, githubmock, _ := makeStackTestObjects(t, sync)
			ctx := context.Background()
			c1, c2, c3 := stackTestCommits()

			expectCreateThreePullRequests(gitmock, githubmock, c1, c2, c3)
			githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
			githubmock.ExpectCreateStack([]git.Commit{c1, c2, c3})
			githubmock.ExpectGetInfo()

			s.UpdatePullRequests(ctx, nil, nil)
			gitmock.ExpectationsMet()
			githubmock.ExpectationsMet()
		})
	}
}

func TestStackUnchangedIsLeftAlone(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()

	expectCreateThreePullRequests(gitmock, githubmock, c1, c2, c3)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c1, c2, c3})
	githubmock.ExpectGetInfo()
	s.UpdatePullRequests(ctx, nil, nil)
	githubmock.ExpectationsMet()

	// Rebuilding an already matching stack would mint a new number.
	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c3, &c2, &c1})
	gitmock.ExpectStatus()
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, &c1)
	githubmock.ExpectUpdatePullRequest(c3, &c2)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2, 3))
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(ctx, nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

func TestStackGrowsByDelta(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()

	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c2, &c1})
	gitmock.ExpectPushCommits([]*git.Commit{&c1, &c2})
	githubmock.ExpectCreatePullRequest(c1, nil)
	githubmock.ExpectCreatePullRequest(c2, &c1)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, &c1)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c1, c2})
	githubmock.ExpectGetInfo()
	s.UpdatePullRequests(ctx, nil, nil)
	githubmock.ExpectationsMet()

	// Only the new pull request may be sent; re-adding a member is rejected.
	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c3, &c2, &c1})
	gitmock.ExpectPushCommits([]*git.Commit{&c3})
	githubmock.ExpectCreatePullRequest(c3, &c2)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, &c1)
	githubmock.ExpectUpdatePullRequest(c3, &c2)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2))
	githubmock.ExpectAddToStack(42, []git.Commit{c3})
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(ctx, nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

// GitHub rejects a base branch change on a stacked pull request, so the stack
// has to come apart before spr re-parents anything.
func TestStackDissolvedBeforeReorder(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()

	expectCreateThreePullRequests(gitmock, githubmock, c1, c2, c3)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c1, c2, c3})
	githubmock.ExpectGetInfo()
	s.UpdatePullRequests(ctx, nil, nil)
	githubmock.ExpectationsMet()

	// Expectations are strictly ordered, pinning unstack before re-parenting.
	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c1, &c3, &c2})
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2, 3))
	githubmock.ExpectUnstack(42)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, nil)
	githubmock.ExpectUpdatePullRequest(c3, nil)
	gitmock.ExpectStatus()
	githubmock.ExpectUpdatePullRequest(c2, nil)
	githubmock.ExpectUpdatePullRequest(c3, &c2)
	githubmock.ExpectUpdatePullRequest(c1, &c3)
	githubmock.ExpectGetStacks([]git.Commit{c2, c3, c1}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c2, c3, c1})
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(ctx, nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

func TestStackNotCreatedForSinglePullRequest(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, _, _ := stackTestCommits()

	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c1})
	gitmock.ExpectPushCommits([]*git.Commit{&c1})
	githubmock.ExpectCreatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	// Two pull requests are needed, so only the lookup happens.
	githubmock.ExpectGetStacks([]git.Commit{c1}, nil)
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(ctx, nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

// A WIP commit stops the stack there, since the base refs above one don't
// form the unbroken chain GitHub requires.
func TestStackSkippedAboveWorkInProgress(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()

	expectCreateThreePullRequests(gitmock, githubmock, c1, c2, c3)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c1, c2, c3})
	githubmock.ExpectGetInfo()
	s.UpdatePullRequests(ctx, nil, nil)
	githubmock.ExpectationsMet()

	// spr marks WIP from the subject line and stops managing the stack there.
	wip := c2
	wip.Subject = "WIP " + c2.Subject
	wip.WIP = true
	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c3, &wip, &c1})
	gitmock.ExpectStatus()
	githubmock.ExpectUpdatePullRequest(c1, nil)
	// Those at and above the WIP commit are left alone.
	// Only c1 is left below it, and a lone pull request can't be a stack.
	githubmock.ExpectGetStacks([]git.Commit{c1}, openStack(42, 1, 2, 3))
	githubmock.ExpectUnstack(42)
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(ctx, nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

// mergeReadyStack leaves three pull requests stacked, ready to merge.
func mergeReadyStack(t *testing.T, s *stackediff, gitmock *mockgit.Mock,
	githubmock *mockclient.MockClient, c1, c2, c3 git.Commit) {
	t.Helper()
	expectCreateThreePullRequests(gitmock, githubmock, c1, c2, c3)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c1, c2, c3})
	githubmock.ExpectGetInfo()
	s.UpdatePullRequests(context.Background(), nil, nil)
	githubmock.ExpectationsMet()
}

func TestNativeMergeLandsWholeStack(t *testing.T) {
	s, gitmock, githubmock, output := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)
	output.Reset()

	githubmock.ExpectGetInfo()
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2, 3))
	// One atomic merge, none of the retarget or close calls of the fallback.
	githubmock.ExpectMergePullRequestAsync(c3, genclient.PullRequestMergeMethod_REBASE, nil)

	s.MergePullRequests(ctx, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()

	lines := strings.Split(output.String(), "\n")
	require.Equal(t, "MERGED   1 : test commit 1", lines[0])
	require.Equal(t, "MERGED   2 : test commit 2", lines[1])
	require.Equal(t, "MERGED   3 : test commit 3", lines[2])
}

func TestNativeMergeCount(t *testing.T) {
	s, gitmock, githubmock, output := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)
	output.Reset()

	githubmock.ExpectGetInfo()
	githubmock.ExpectGetStacks([]git.Commit{c1, c2}, openStack(42, 1, 2, 3))
	githubmock.ExpectMergePullRequestAsync(c2, genclient.PullRequestMergeMethod_REBASE, nil)

	count := uint(2)
	s.MergePullRequests(ctx, &count)
	githubmock.ExpectationsMet()

	lines := strings.Split(output.String(), "\n")
	require.Equal(t, "MERGED   1 : test commit 1", lines[0])
	require.Equal(t, "MERGED   2 : test commit 2", lines[1])
	require.NotContains(t, output.String(), "test commit 3")
}

// Handing GitHub a pull request that isn't stacked would merge it into the
// branch below instead of the target branch.
func TestNativeMergeRefusedWhenNotStacked(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)

	githubmock.ExpectGetInfo()
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	// The original behavior runs instead, once nothing blocks the base change.
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	githubmock.ExpectUpdatePullRequest(c3, nil)
	githubmock.ExpectMergePullRequest(c3, genclient.PullRequestMergeMethod_REBASE)
	githubmock.ExpectCommentPullRequest(c1)
	githubmock.ExpectClosePullRequest(c1)
	githubmock.ExpectCommentPullRequest(c2)
	githubmock.ExpectClosePullRequest(c2)

	s.MergePullRequests(ctx, nil)
	githubmock.ExpectationsMet()
}

// A stack whose bottom isn't the set being merged.
func TestNativeMergeRefusedWhenStackDiffers(t *testing.T) {
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)

	githubmock.ExpectGetInfo()
	// The stack starts elsewhere, so the merged set isn't its bottom run.
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 99, 1, 2, 3))
	// Still stacked, so GitHub would refuse the base change until it's unstacked.
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 99, 1, 2, 3))
	githubmock.ExpectUnstack(42)
	githubmock.ExpectUpdatePullRequest(c3, nil)
	githubmock.ExpectMergePullRequest(c3, genclient.PullRequestMergeMethod_REBASE)
	githubmock.ExpectCommentPullRequest(c1)
	githubmock.ExpectClosePullRequest(c1)
	githubmock.ExpectCommentPullRequest(c2)
	githubmock.ExpectClosePullRequest(c2)

	s.MergePullRequests(ctx, nil)
	githubmock.ExpectationsMet()
}

// Guards against claiming the code landed when a queue only accepted it.
func TestNativeMergeEnqueuedIsNotMerged(t *testing.T) {
	s, gitmock, githubmock, output := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)
	output.Reset()

	githubmock.ExpectGetInfo()
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2, 3))
	githubmock.ExpectMergePullRequestAsync(c3, genclient.PullRequestMergeMethod_REBASE,
		&github.MergeResult{Status: github.MergeStatusEnqueued, Message: "added to the merge queue"})

	s.MergePullRequests(ctx, nil)
	githubmock.ExpectationsMet()

	require.NotContains(t, output.String(), "MERGED",
		"enqueued is not merged: the queue still has to process it")
	require.Contains(t, output.String(), "queued for merge")
}

// A repository without stacks must still get its pull requests updated.
func TestStackFailureDoesNotBreakUpdate(t *testing.T) {
	s, gitmock, githubmock, output := makeStackTestObjects(t, true)
	ctx := context.Background()
	c1, c2, _ := stackTestCommits()

	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c2, &c1})
	gitmock.ExpectPushCommits([]*git.Commit{&c1, &c2})
	githubmock.ExpectCreatePullRequest(c1, nil)
	githubmock.ExpectCreatePullRequest(c2, &c1)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, &c1)
	githubmock.ExpectGetStacksAndFail([]git.Commit{c1, c2}, fmt.Errorf("stacks are not enabled"))
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(ctx, nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()

	require.True(t, strings.Contains(output.String(), "github stack not updated"),
		"the user should be told the stack was skipped, got: %s", output.String())
}

func reorderedStackFixture(t *testing.T) (*stackediff, *mockgit.Mock, *mockclient.MockClient,
	*bytes.Buffer, git.Commit, git.Commit, git.Commit) {
	t.Helper()
	s, gitmock, githubmock, output := makeStackTestObjects(t, true)
	c1, c2, c3 := stackTestCommits()

	expectCreateThreePullRequests(gitmock, githubmock, c1, c2, c3)
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c1, c2, c3})
	githubmock.ExpectGetInfo()
	s.UpdatePullRequests(context.Background(), nil, nil)
	githubmock.ExpectationsMet()
	output.Reset()

	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c1, &c3, &c2})
	return s, gitmock, githubmock, output, c1, c2, c3
}

// GitHub refuses every base change while the stack stands, so nothing may be touched.
func TestReorderStopsWhenUnstackFails(t *testing.T) {
	t.Setenv("SPR_DEBUG", "1")
	s, gitmock, githubmock, _, c1, c2, c3 := reorderedStackFixture(t)

	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2, 3))
	githubmock.ExpectUnstackAndFail(42, fmt.Errorf("server error"))

	require.PanicsWithError(t,
		"removing the pull requests from github stack #42: server error; "+
			"stopped before changing any pull request, run git spr update again to retry",
		func() { s.UpdatePullRequests(context.Background(), nil, nil) })
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

// A failed update must not be reported as success.
func TestUpdateFailsWhenAPullRequestUpdateFails(t *testing.T) {
	t.Setenv("SPR_DEBUG", "1")
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	s.config.Repo.GitHubStack = false
	c1, c2, _ := stackTestCommits()

	githubmock.ExpectGetInfo()
	gitmock.ExpectFetch()
	gitmock.ExpectLogAndRespond([]*git.Commit{&c2, &c1})
	gitmock.ExpectPushCommits([]*git.Commit{&c1, &c2})
	githubmock.ExpectCreatePullRequest(c1, nil)
	githubmock.ExpectCreatePullRequest(c2, &c1)
	githubmock.FailUpdates(c2.CommitID, fmt.Errorf("base change refused"))
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, &c1)
	githubmock.ExpectGetInfo()

	require.PanicsWithError(t,
		"1 pull request update(s) failed (if the pull requests are still in a GitHub stack, "+
			"run with --stack so spr can unstack them); run git spr update again to retry",
		func() { s.UpdatePullRequests(context.Background(), nil, nil) })
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
}

// Where stacks can't exist, nothing blocks the reorder.
func TestReorderProceedsWhenStacksUnavailable(t *testing.T) {
	s, gitmock, githubmock, output, c1, c2, c3 := reorderedStackFixture(t)

	unavailable := fmt.Errorf("github api returned 404: %w", github.ErrStacksUnavailable)
	githubmock.ExpectGetStacksAndFail([]git.Commit{c1, c2, c3}, unavailable)
	githubmock.ExpectUpdatePullRequest(c1, nil)
	githubmock.ExpectUpdatePullRequest(c2, nil)
	githubmock.ExpectUpdatePullRequest(c3, nil)
	gitmock.ExpectStatus()
	githubmock.ExpectUpdatePullRequest(c2, nil)
	githubmock.ExpectUpdatePullRequest(c3, &c2)
	githubmock.ExpectUpdatePullRequest(c1, &c3)
	githubmock.ExpectGetStacks([]git.Commit{c2, c3, c1}, nil)
	githubmock.ExpectCreateStack([]git.Commit{c2, c3, c1})
	githubmock.ExpectGetInfo()

	s.UpdatePullRequests(context.Background(), nil, nil)
	gitmock.ExpectationsMet()
	githubmock.ExpectationsMet()
	require.Contains(t, output.String(), "github stack not updated")
}

// Merging the top pull request while it targets the branch below would land it there.
func TestMergeStopsWhenRetargetFails(t *testing.T) {
	t.Setenv("SPR_DEBUG", "1")
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)
	s.config.Repo.GitHubStack = false

	githubmock.ExpectGetInfo()
	githubmock.FailUpdates(c3.CommitID, fmt.Errorf("base change refused"))
	githubmock.ExpectUpdatePullRequest(c3, nil)

	require.PanicsWithError(t,
		"base change refused (if the pull requests are still in a GitHub stack, run with --stack "+
			"so spr can unstack them); nothing was merged, since pull request #3 still targets to_branch",
		func() { s.MergePullRequests(context.Background(), nil) })
	githubmock.ExpectationsMet()
}

func TestMergeStopsWhenUnstackFails(t *testing.T) {
	t.Setenv("SPR_DEBUG", "1")
	s, gitmock, githubmock, _ := makeStackTestObjects(t, true)
	c1, c2, c3 := stackTestCommits()
	mergeReadyStack(t, s, gitmock, githubmock, c1, c2, c3)
	// A merge queue skips the native merge but the pull requests are still stacked.
	s.config.Repo.MergeQueue = true

	githubmock.ExpectGetInfo()
	githubmock.ExpectGetStacks([]git.Commit{c1, c2, c3}, openStack(42, 1, 2, 3))
	githubmock.ExpectUnstackAndFail(42, fmt.Errorf("server error"))

	require.Panics(t, func() { s.MergePullRequests(context.Background(), nil) })
	githubmock.ExpectationsMet()
}
