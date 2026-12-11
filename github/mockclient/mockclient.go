package mockclient

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
	"github.com/stretchr/testify/require"
)

const (
	NobodyUserID = "U_kgDOBb2UmA"
	NobodyLogin  = "nobody"
)

// NewMockClient creates a new mock client
func NewMockClient(t *testing.T) *MockClient {
	return &MockClient{
		assert: require.New(t),
	}
}

const MockStackNumber = 42

type MockClient struct {
	assert       *require.Assertions
	Info         *github.GitHubInfo
	expect       []expectation
	expectMutex  sync.Mutex
	Synchronized bool // When true code is executed without goroutines. Allows test to be deterministic

	// SequentialPRNumbers hands out increasing numbers instead of numbering
	// every pull request 1. The stack tests opt in; the rest assert on the 1.
	SequentialPRNumbers bool
	lastPRNumber        int

	// Programmed return values, popped in call order. The stack operations run
	// serially, so a FIFO stays deterministic even in unsynchronized mode.
	responseMutex  sync.Mutex
	stackResponses []stackResponse
	mergeResponses []*github.MergeResult
	unstackErrors  []error
	updateErrors   map[string]error
}

type stackResponse struct {
	stack *github.Stack
	err   error
}

func (c *MockClient) GetInfo(ctx context.Context, gitcmd git.GitInterface) *github.GitHubInfo {
	fmt.Printf("HUB: GetInfo\n")
	c.verifyExpectation(expectation{
		op: getInfoOP,
	})
	return c.Info
}

func (c *MockClient) GetAssignableUsers(ctx context.Context) []github.RepoAssignee {
	fmt.Printf("HUB: GetAssignableUsers\n")
	c.verifyExpectation(expectation{
		op: getAssignableUsersOP,
	})
	return []github.RepoAssignee{
		{
			ID:    NobodyUserID,
			Login: NobodyLogin,
			Name:  "No Body",
		},
	}
}

func (c *MockClient) CreatePullRequest(ctx context.Context, gitcmd git.GitInterface, info *github.GitHubInfo,
	commit git.Commit, prevCommit *git.Commit) *github.PullRequest {
	fmt.Printf("HUB: CreatePullRequest\n")
	c.verifyExpectation(expectation{
		op:     createPullRequestOP,
		commit: commit,
		prev:   prevCommit,
	})

	// TODO - set FromBranch and ToBranch correctly
	id, number := "001", 1
	if c.SequentialPRNumbers {
		c.responseMutex.Lock()
		c.lastPRNumber++
		number = c.lastPRNumber
		c.responseMutex.Unlock()
		id = fmt.Sprintf("%03d", number)
	}
	return &github.PullRequest{
		ID:         id,
		Number:     number,
		FromBranch: "from_branch",
		ToBranch:   "to_branch",
		Commit:     commit,
		Title:      commit.Subject,
		MergeStatus: github.PullRequestMergeStatus{
			ChecksPass:     github.CheckStatusPass,
			ReviewApproved: true,
			NoConflicts:    true,
			Stacked:        true,
		},
	}
}

func (c *MockClient) UpdatePullRequest(ctx context.Context, gitcmd git.GitInterface, info *github.GitHubInfo, pullRequests []*github.PullRequest, pr *github.PullRequest, commit git.Commit, prevCommit *git.Commit) error {
	fmt.Printf("HUB: UpdatePullRequest\n")
	c.verifyExpectation(expectation{
		op:     updatePullRequestOP,
		commit: commit,
		prev:   prevCommit,
	})
	return c.updateError(commit.CommitID)
}

func (c *MockClient) UpdatePullRequestBase(ctx context.Context, pr *github.PullRequest, prevCommit *git.Commit) error {
	fmt.Printf("HUB: UpdatePullRequestBase\n")
	c.verifyExpectation(expectation{
		op:     updatePullRequestBaseOP,
		commit: pr.Commit,
		prev:   prevCommit,
	})
	return c.updateError(pr.Commit.CommitID)
}

// FailUpdates makes every update of the commit's pull request return err, the
// way GitHub refuses a base change on a stacked pull request.
func (c *MockClient) FailUpdates(commitID string, err error) {
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	if c.updateErrors == nil {
		c.updateErrors = map[string]error{}
	}
	c.updateErrors[commitID] = err
}

func (c *MockClient) updateError(commitID string) error {
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	return c.updateErrors[commitID]
}

func (c *MockClient) ExpectUpdatePullRequestBase(commit git.Commit, prev *git.Commit) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:     updatePullRequestBaseOP,
		commit: commit,
		prev:   prev,
	})
}

func (c *MockClient) AddReviewers(ctx context.Context, pr *github.PullRequest, userIDs []string) {
	c.verifyExpectation(expectation{
		op:      addReviewersOP,
		userIDs: userIDs,
	})
}

func (c *MockClient) CommentPullRequest(ctx context.Context, pr *github.PullRequest, comment string) {
	fmt.Printf("HUB: CommentPullRequest\n")
	c.verifyExpectation(expectation{
		op:     commentPullRequestOP,
		commit: pr.Commit,
	})
}

func (c *MockClient) MergePullRequest(ctx context.Context,
	pr *github.PullRequest, mergeMethod genclient.PullRequestMergeMethod) {
	fmt.Printf("HUB: MergePullRequest, method=%q\n", mergeMethod)
	c.verifyExpectation(expectation{
		op:          mergePullRequestOP,
		commit:      pr.Commit,
		mergeMethod: mergeMethod,
	})
}

func (c *MockClient) ClosePullRequest(ctx context.Context, pr *github.PullRequest) {
	fmt.Printf("HUB: ClosePullRequest\n")
	c.verifyExpectation(expectation{
		op:     closePullRequestOP,
		commit: pr.Commit,
	})
}

func (c *MockClient) ExpectGetInfo() {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op: getInfoOP,
	})
}

func (c *MockClient) ExpectGetAssignableUsers() {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op: getAssignableUsersOP,
	})
}

func (c *MockClient) ExpectCreatePullRequest(commit git.Commit, prev *git.Commit) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:     createPullRequestOP,
		commit: commit,
		prev:   prev,
	})
}

func (c *MockClient) ExpectUpdatePullRequest(commit git.Commit, prev *git.Commit) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:     updatePullRequestOP,
		commit: commit,
		prev:   prev,
	})
}

func (c *MockClient) ExpectAddReviewers(userIDs []string) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:      addReviewersOP,
		userIDs: userIDs,
	})
}

func (c *MockClient) ExpectCommentPullRequest(commit git.Commit) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:     commentPullRequestOP,
		commit: commit,
	})
}

func (c *MockClient) ExpectMergePullRequest(commit git.Commit, mergeMethod genclient.PullRequestMergeMethod) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:          mergePullRequestOP,
		commit:      commit,
		mergeMethod: mergeMethod,
	})
}

func (c *MockClient) ExpectClosePullRequest(commit git.Commit) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	c.expect = append(c.expect, expectation{
		op:     closePullRequestOP,
		commit: commit,
	})
}

func (c *MockClient) verifyExpectation(actual expectation) {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	if !c.Synchronized {
		for i := 0; i != len(c.expect); i++ {
			if reflect.DeepEqual(c.expect[i], actual) {
				// Zero out the expectation once it has been met
				c.expect[i] = expectation{}
				return
			}
		}

		c.assert.FailNowf("verifyExpectations", "Unexpected github command: %v\n", actual)
	} else {
		c.assert.NotEmpty(c.expect, fmt.Sprintf("Unexpected github command %v\n", actual))

		expected := c.expect[0]
		c.assert.True(reflect.DeepEqual(expected, actual), "Expected github command %v got %v", expected, actual)
		c.expect = c.expect[1:]
	}
}

func commitsOf(prs []*github.PullRequest) []git.Commit {
	var commits []git.Commit
	for _, pr := range prs {
		commits = append(commits, pr.Commit)
	}
	return commits
}

func (c *MockClient) GetStacks(ctx context.Context,
	prs []*github.PullRequest) (map[int]*github.Stack, error) {
	fmt.Printf("HUB: GetStacks\n")
	c.verifyExpectation(expectation{
		op:      getStacksOP,
		commits: commitsOf(prs),
	})

	stack, err := c.nextStackResponse()
	if err != nil {
		return nil, err
	}
	found := map[int]*github.Stack{}
	if stack != nil {
		for _, entry := range stack.Entries {
			found[entry.Number] = stack
		}
	}
	return found, nil
}

func (c *MockClient) CreateStack(ctx context.Context,
	prs []*github.PullRequest) (*github.Stack, error) {
	fmt.Printf("HUB: CreateStack\n")
	c.verifyExpectation(expectation{
		op:      createStackOP,
		commits: commitsOf(prs),
	})
	return c.synthesizeStack(prs), nil
}

func (c *MockClient) AddToStack(ctx context.Context, stack *github.Stack,
	prs []*github.PullRequest) (*github.Stack, error) {
	fmt.Printf("HUB: AddToStack\n")
	c.verifyExpectation(expectation{
		op:          addToStackOP,
		stackNumber: stack.Number,
		commits:     commitsOf(prs),
	})

	added := c.synthesizeStack(prs)
	updated := &github.Stack{
		Number:  stack.Number,
		BaseRef: stack.BaseRef,
		Open:    true,
		Entries: append(append([]github.StackEntry{}, stack.Entries...), added.Entries...),
	}
	return updated, nil
}

func (c *MockClient) Unstack(ctx context.Context, stack *github.Stack) (*github.Stack, error) {
	fmt.Printf("HUB: Unstack\n")
	c.verifyExpectation(expectation{
		op:          unstackOP,
		stackNumber: stack.Number,
	})

	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	if len(c.unstackErrors) > 0 {
		err := c.unstackErrors[0]
		c.unstackErrors = c.unstackErrors[1:]
		return nil, err
	}
	return nil, nil
}

func (c *MockClient) MergePullRequestAsync(ctx context.Context, pr *github.PullRequest,
	mergeMethod genclient.PullRequestMergeMethod) (*github.MergeResult, error) {
	fmt.Printf("HUB: MergePullRequestAsync, method=%q\n", mergeMethod)
	c.verifyExpectation(expectation{
		op:          mergePullRequestAsyncOP,
		commit:      pr.Commit,
		mergeMethod: mergeMethod,
	})

	if result := c.nextMergeResponse(); result != nil {
		return result, nil
	}
	return &github.MergeResult{Status: github.MergeStatusMerged, Message: "merged"}, nil
}

func (c *MockClient) synthesizeStack(prs []*github.PullRequest) *github.Stack {
	stack := &github.Stack{Number: MockStackNumber, BaseRef: "master", Open: true}
	for _, pr := range prs {
		stack.Entries = append(stack.Entries, github.StackEntry{
			Number:  pr.Number,
			State:   "open",
			HeadRef: pr.FromBranch,
		})
	}
	return stack
}

func (c *MockClient) nextStackResponse() (*github.Stack, error) {
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	if len(c.stackResponses) == 0 {
		return nil, nil
	}
	response := c.stackResponses[0]
	c.stackResponses = c.stackResponses[1:]
	return response.stack, response.err
}

func (c *MockClient) nextMergeResponse() *github.MergeResult {
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	if len(c.mergeResponses) == 0 {
		return nil
	}
	result := c.mergeResponses[0]
	c.mergeResponses = c.mergeResponses[1:]
	return result
}

// ExpectGetStacks responds with stack, which may be nil to mean "not stacked".
func (c *MockClient) ExpectGetStacks(commits []git.Commit, stack *github.Stack) {
	c.expect = append(c.expect, expectation{
		op:      getStacksOP,
		commits: commits,
	})
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	c.stackResponses = append(c.stackResponses, stackResponse{stack: stack})
}

// ExpectGetStacksAndFail stands in for a repository without stacks.
func (c *MockClient) ExpectGetStacksAndFail(commits []git.Commit, err error) {
	c.expect = append(c.expect, expectation{
		op:      getStacksOP,
		commits: commits,
	})
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	c.stackResponses = append(c.stackResponses, stackResponse{err: err})
}

func (c *MockClient) ExpectCreateStack(commits []git.Commit) {
	c.expect = append(c.expect, expectation{
		op:      createStackOP,
		commits: commits,
	})
}

func (c *MockClient) ExpectAddToStack(stackNumber int, commits []git.Commit) {
	c.expect = append(c.expect, expectation{
		op:          addToStackOP,
		stackNumber: stackNumber,
		commits:     commits,
	})
}

func (c *MockClient) ExpectUnstack(stackNumber int) {
	c.ExpectUnstackAndFail(stackNumber, nil)
}

// ExpectUnstackAndFail expects an unstack that returns err; nil succeeds.
func (c *MockClient) ExpectUnstackAndFail(stackNumber int, err error) {
	c.expect = append(c.expect, expectation{
		op:          unstackOP,
		stackNumber: stackNumber,
	})
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	c.unstackErrors = append(c.unstackErrors, err)
}

// ExpectMergePullRequestAsync expects a native stack merge; nil result succeeds.
func (c *MockClient) ExpectMergePullRequestAsync(commit git.Commit,
	mergeMethod genclient.PullRequestMergeMethod, result *github.MergeResult) {
	c.expect = append(c.expect, expectation{
		op:          mergePullRequestAsyncOP,
		commit:      commit,
		mergeMethod: mergeMethod,
	})
	c.responseMutex.Lock()
	defer c.responseMutex.Unlock()
	c.mergeResponses = append(c.mergeResponses, result)
}

func (c *MockClient) ExpectationsMet() {
	c.expectMutex.Lock()
	defer c.expectMutex.Unlock()

	// Note that above the expectations are zeroed (not removed)
	for _, expected := range c.expect {
		if expected.op != "" {
			c.assert.FailNowf("ExpectationsMet", "expected additional github commands: %#v", expected)
		}
	}
}

type operation string

const (
	getInfoOP               operation = "GetInfo"
	getAssignableUsersOP    operation = "GetAssignableUsers"
	createPullRequestOP     operation = "CreatePullRequest"
	updatePullRequestOP     operation = "UpdatePullRequest"
	updatePullRequestBaseOP operation = "UpdatePullRequestBase"
	addReviewersOP          operation = "AddReviewers"
	commentPullRequestOP    operation = "CommentPullRequest"
	mergePullRequestOP      operation = "MergePullRequest"
	closePullRequestOP      operation = "ClosePullRequest"
	getStacksOP             operation = "GetStacks"
	createStackOP           operation = "CreateStack"
	addToStackOP            operation = "AddToStack"
	unstackOP               operation = "Unstack"
	mergePullRequestAsyncOP operation = "MergePullRequestAsync"
)

type expectation struct {
	op          operation
	commit      git.Commit
	prev        *git.Commit
	mergeMethod genclient.PullRequestMergeMethod
	userIDs     []string
	// Build by appending to a nil slice: DeepEqual treats nil and empty as
	// different, so both sides have to agree on the empty case.
	commits     []git.Commit
	stackNumber int
}
