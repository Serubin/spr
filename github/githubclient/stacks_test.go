package githubclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ejoffe/spr/config"
	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
	"github.com/stretchr/testify/require"
)

func TestAPIEndpoints(t *testing.T) {
	tests := []struct {
		host    string
		graphql string
		rest    string
	}{
		{"github.com", "https://api.github.com/graphql", "https://api.github.com"},
		{"api.github.com", "https://api.github.com/graphql", "https://api.github.com"},
		{"git.corp.example", "https://git.corp.example/api/graphql", "https://git.corp.example/api/v3"},
		{"https://git.corp.example", "https://git.corp.example/api/graphql", "https://git.corp.example/api/v3"},
		{"http://git.internal:8080", "http://git.internal:8080/api/graphql", "http://git.internal:8080/api/v3"},
		{"octocorp.ghe.com", "https://api.octocorp.ghe.com/graphql", "https://api.octocorp.ghe.com"},
		{"https://octocorp.ghe.com", "https://api.octocorp.ghe.com/graphql", "https://api.octocorp.ghe.com"},
	}
	for _, tc := range tests {
		graphql, rest := apiEndpoints(tc.host)
		require.Equal(t, tc.graphql, graphql, "graphql endpoint for %q", tc.host)
		require.Equal(t, tc.rest, rest, "rest base url for %q", tc.host)
	}
}

// newStackTestClient wires a client against a stand-in for the REST API.
func newStackTestClient(t *testing.T, handler http.HandlerFunc) *client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	cfg := config.EmptyConfig()
	cfg.Repo.GitHubRepoOwner = "owner"
	cfg.Repo.GitHubRepoName = "repo"
	cfg.Repo.GitHubStack = true

	return &client{
		config:      cfg,
		restBaseURL: server.URL,
		httpClient:  server.Client(),
	}
}

// A trimmed copy of a real response from the stacks API.
const stackPayload = `{
  "id": 123067, "number": 8, "node_id": "PRS_x", "open": true,
  "base": {"ref": "main"},
  "pull_requests": [
    {"number": 5, "state": "closed", "draft": false, "merged_at": "2026-08-03T17:21:36Z",
     "head": {"ref": "s1", "sha": "aaaaaaaa"}},
    {"number": 6, "state": "closed", "draft": false, "merged_at": null,
     "head": {"ref": "s2", "sha": "bbbbbbbb"}},
    {"number": 7, "state": "open", "draft": false, "merged_at": null,
     "head": {"ref": "s3", "sha": "cccccccc"}}
  ]
}`

func TestGetStacksDecodesAndFiltersMembers(t *testing.T) {
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/repos/owner/repo/stacks", r.URL.Path)
		require.Equal(t, "2022-11-28", r.Header.Get("X-GitHub-Api-Version"))
		w.Write([]byte("[" + stackPayload + "]"))
	})

	prs := []*github.PullRequest{{Number: 7}}
	stacks, err := c.GetStacks(context.Background(), prs)
	require.NoError(t, err)

	stack := stacks[7]
	require.NotNil(t, stack)
	require.Equal(t, 8, stack.Number)
	require.Equal(t, "main", stack.BaseRef)
	// A merged and a closed member are listed but neither is live.
	require.Equal(t, []int{7}, stack.LiveNumbers())
	require.NotNil(t, stacks[5])
	require.NotNil(t, stacks[6])
}

func TestGetStacksIgnoresDeadStacks(t *testing.T) {
	// GitHub keeps these around and still returns them for a merged member.
	dead := `[{"number": 4, "open": false, "base": {"ref": "main"},
	  "pull_requests": [{"number": 1, "state": "closed", "draft": false,
	    "merged_at": "2026-08-03T17:21:36Z", "head": {"ref": "b1", "sha": "dd"}}]}]`
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(dead))
	})

	stacks, err := c.GetStacks(context.Background(), []*github.PullRequest{{Number: 1}})
	require.NoError(t, err)
	require.Empty(t, stacks, "a stack with nothing live must not be reused")
}

func TestGetStacksUnavailableLatches(t *testing.T) {
	var calls int
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message":"Not Found"}`))
	})

	_, err := c.GetStacks(context.Background(), []*github.PullRequest{{Number: 1}})
	require.Error(t, err)
	require.True(t, unavailable(err), "404 means the feature isn't usable here")

	require.ErrorIs(t, err, github.ErrStacksUnavailable)

	_, err = c.GetStacks(context.Background(), []*github.PullRequest{{Number: 2}})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
}

// A rate limit says nothing about whether stacks work, so it mustn't latch.
func TestGetStacksRateLimitDoesNotLatch(t *testing.T) {
	var calls int
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"API rate limit exceeded for user ID 1."}`))
	})

	_, err := c.GetStacks(context.Background(), []*github.PullRequest{{Number: 1}})
	require.Error(t, err)
	require.False(t, unavailable(err))
	require.NotErrorIs(t, err, github.ErrStacksUnavailable)

	_, err = c.GetStacks(context.Background(), []*github.PullRequest{{Number: 2}})
	require.Error(t, err)
	require.Equal(t, 2, calls)
}

func TestForbiddenWithoutRateLimitIsUnavailable(t *testing.T) {
	err := &apiError{StatusCode: http.StatusForbidden, Message: "Resource not accessible by integration"}
	require.True(t, err.Unavailable())
	require.False(t, (&apiError{StatusCode: http.StatusTooManyRequests}).Unavailable())
}

func TestCreateStackRequiresTwoPullRequests(t *testing.T) {
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("must not reach the API")
	})
	_, err := c.CreateStack(context.Background(), []*github.PullRequest{{Number: 1}})
	require.ErrorContains(t, err, "at least 2")
}

func TestCreateStackSendsOrderedNumbers(t *testing.T) {
	var body map[string][]int
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, decodeJSON(r, &body))
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(stackPayload))
	})

	stack, err := c.CreateStack(context.Background(),
		[]*github.PullRequest{{Number: 5}, {Number: 6}, {Number: 7}})
	require.NoError(t, err)
	require.Equal(t, []int{5, 6, 7}, body["pull_requests"])
	require.Equal(t, 8, stack.Number)
}

func TestUnstackDissolved(t *testing.T) {
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/repos/owner/repo/stacks/8/unstack", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	})
	remaining, err := c.Unstack(context.Background(), &github.Stack{Number: 8})
	require.NoError(t, err)
	require.Nil(t, remaining, "204 means the stack is gone")
}

func TestUnstackNothingRemovableIsAConflict(t *testing.T) {
	// A second unstack is a 422 rather than a no-op.
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"message":"Pull request #3 cannot be removed from this stack"}`))
	})
	_, err := c.Unstack(context.Background(), &github.Stack{Number: 8})
	require.Error(t, err)
	apiErr, ok := err.(*apiError)
	require.True(t, ok)
	require.True(t, apiErr.Conflict())
	require.False(t, apiErr.Unavailable())
}

func TestMergePullRequestAsyncImmediateSuccess(t *testing.T) {
	var body map[string]string
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPut, r.Method)
		require.Equal(t, "/repos/owner/repo/pulls/7/merge-async", r.URL.Path)
		require.NoError(t, decodeJSON(r, &body))
		w.Write([]byte(`{"status":"merged","details":{"message":"Pull request was merged."}}`))
	})

	pr := &github.PullRequest{Number: 7, Commit: git.Commit{CommitHash: "abc123"}}
	result, err := c.MergePullRequestAsync(context.Background(), pr, genclient.PullRequestMergeMethod_REBASE)
	require.NoError(t, err)
	require.True(t, result.Merged())
	require.Equal(t, "rebase", body["merge_method"])
	require.Equal(t, "abc123", body["sha"], "guards against the branch having moved")
}

func TestMergePullRequestAsyncDraftFailsWithoutPolling(t *testing.T) {
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"status":"failed","details":{"message":"Pull request is in draft."}}`))
	})

	result, err := c.MergePullRequestAsync(context.Background(),
		&github.PullRequest{Number: 7}, genclient.PullRequestMergeMethod_REBASE)
	require.NoError(t, err, "a rejection with a reason is an answer, not a transport failure")
	require.Equal(t, github.MergeStatusFailed, result.Status)
	require.Equal(t, "Pull request is in draft.", result.Message)
	require.False(t, result.Merged())
}

func TestMergePullRequestAsyncPollsUntilTerminal(t *testing.T) {
	restorePolling(t)

	var polls int
	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"status":"pending","details":{"uuid":"u-1"}}`))
			return
		}
		require.Equal(t, "/repos/owner/repo/pulls/7/merge-async/u-1", r.URL.Path)
		polls++
		if polls < 2 {
			w.Write([]byte(`{"status":"pending","details":{"uuid":"u-1"}}`))
			return
		}
		w.Write([]byte(`{"status":"merged","details":{"message":"done"}}`))
	})

	result, err := c.MergePullRequestAsync(context.Background(),
		&github.PullRequest{Number: 7}, genclient.PullRequestMergeMethod_SQUASH)
	require.NoError(t, err)
	require.True(t, result.Merged())
	require.Equal(t, 2, polls)
}

// A duplicate request answers 409 but still names the merge in flight.
func TestMergePullRequestAsyncConflictFollowsExisting(t *testing.T) {
	restorePolling(t)

	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"status":"pending","details":{` +
				`"message":"A merge request already exists for this pull request.","uuid":"u-9"}}`))
			return
		}
		require.Equal(t, "/repos/owner/repo/pulls/7/merge-async/u-9", r.URL.Path)
		w.Write([]byte(`{"status":"merged","details":{"message":"done"}}`))
	})

	result, err := c.MergePullRequestAsync(context.Background(),
		&github.PullRequest{Number: 7}, genclient.PullRequestMergeMethod_REBASE)
	require.NoError(t, err)
	require.True(t, result.Merged())
}

func TestMergePullRequestAsyncHonorsCancellation(t *testing.T) {
	restorePolling(t)

	c := newStackTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"status":"pending","details":{"uuid":"u-1"}}`))
			return
		}
		w.Write([]byte(`{"status":"pending","details":{"uuid":"u-1"}}`))
	})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	_, err := c.MergePullRequestAsync(ctx, &github.PullRequest{Number: 7},
		genclient.PullRequestMergeMethod_REBASE)
	require.ErrorContains(t, err, "running on GitHub",
		"the merge is server side, so the user has to be told it continues without spr")
}

func decodeJSON(r *http.Request, out any) error {
	return json.NewDecoder(r.Body).Decode(out)
}

func restorePolling(t *testing.T) {
	t.Helper()
	initial, max, budget := mergePollInitial, mergePollMax, mergePollBudget
	mergePollInitial, mergePollMax, mergePollBudget = time.Millisecond, time.Millisecond, time.Second
	t.Cleanup(func() {
		mergePollInitial, mergePollMax, mergePollBudget = initial, max, budget
	})
}
