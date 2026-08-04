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
	// Those at and above the WIP commit stay open and chained.
	githubmock.ExpectUpdatePullRequest(wip, &c1)
	githubmock.ExpectUpdatePullRequest(c3, &wip)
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
	// The original behavior runs instead.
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
