package githubclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
	"github.com/rs/zerolog/log"
)

// restTimeout bounds a single REST call; the oauth2 client has none of its own.
const restTimeout = 30 * time.Second

// Variables so tests don't have to wait them out.
var (
	mergePollInitial = 1 * time.Second
	mergePollMax     = 5 * time.Second
	mergePollBudget  = 5 * time.Minute
)

// apiError is a non 2xx response from the REST API.
type apiError struct {
	StatusCode int
	Message    string
}

func (e *apiError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("github api returned %d", e.StatusCode)
	}
	return fmt.Sprintf("github api returned %d: %s", e.StatusCode, e.Message)
}

// Unavailable reports whether the stacks API can't be used here at all, in
// which case callers degrade to the pre-stack behavior.
func (e *apiError) Unavailable() bool {
	if e.StatusCode == http.StatusForbidden {
		return !e.RateLimited()
	}
	return e.StatusCode == http.StatusNotFound
}

// RateLimited reports a primary or secondary rate limit, which GitHub may
// answer with either 403 or 429. It says nothing about whether stacks work.
func (e *apiError) RateLimited() bool {
	return e.StatusCode == http.StatusTooManyRequests ||
		strings.Contains(strings.ToLower(e.Message), "rate limit")
}

func (e *apiError) Is(target error) bool {
	return target == github.ErrStacksUnavailable && e.Unavailable()
}

// Conflict reports whether the stack's membership doesn't allow the request,
// such as re-adding an existing member. Not fatal.
func (e *apiError) Conflict() bool {
	return e.StatusCode == http.StatusConflict || e.StatusCode == http.StatusUnprocessableEntity
}

func unavailable(err error) bool {
	apiErr, ok := err.(*apiError)
	return ok && apiErr.Unavailable()
}

// restDo returns the status code and raw body. err is reserved for transport
// failures; a non 2xx response comes back intact, since the merge endpoint
// returns a meaningful payload with a 400.
func (c *client) restDo(ctx context.Context, method, path string, body any) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("encoding request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.restBaseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if c.config.User.LogGitHubCalls {
		fmt.Printf("> github %s %s\n", method, path)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, payload, nil
}

func restError(status int, body []byte) *apiError {
	var envelope struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &envelope)
	return &apiError{StatusCode: status, Message: envelope.Message}
}

func (c *client) stacksPath(suffix string) string {
	return fmt.Sprintf("/repos/%s/%s/stacks%s",
		c.config.Repo.GitHubRepoOwner, c.config.Repo.GitHubRepoName, suffix)
}

type stackWire struct {
	Number int  `json:"number"`
	Open   bool `json:"open"`
	Base   struct {
		Ref string `json:"ref"`
	} `json:"base"`
	PullRequests []struct {
		Number   int     `json:"number"`
		State    string  `json:"state"`
		Draft    bool    `json:"draft"`
		MergedAt *string `json:"merged_at"`
		Head     struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_requests"`
}

func (w *stackWire) toStack() *github.Stack {
	stack := &github.Stack{
		Number:  w.Number,
		BaseRef: w.Base.Ref,
		Open:    w.Open,
	}
	for _, pr := range w.PullRequests {
		stack.Entries = append(stack.Entries, github.StackEntry{
			Number:  pr.Number,
			State:   pr.State,
			Draft:   pr.Draft,
			Merged:  pr.MergedAt != nil,
			HeadRef: pr.Head.Ref,
			HeadSHA: pr.Head.SHA,
		})
	}
	return stack
}

func decodeStack(body []byte) (*github.Stack, error) {
	var wire stackWire
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, fmt.Errorf("decoding stack: %w", err)
	}
	return wire.toStack(), nil
}

// GetStacks returns the live stack each pull request belongs to, keyed by pull
// request number. Stacks whose members have all merged or closed are ignored;
// GitHub keeps those around and still returns them for a merged member.
func (c *client) GetStacks(ctx context.Context, prs []*github.PullRequest) (map[int]*github.Stack, error) {
	found := map[int]*github.Stack{}
	if c.stacksUnavailable {
		return found, nil
	}

	for _, pr := range prs {
		// A stack found earlier already covers every member it lists.
		if _, ok := found[pr.Number]; ok {
			continue
		}

		status, body, err := c.restDo(ctx, http.MethodGet,
			c.stacksPath(fmt.Sprintf("?pull_request=%d", pr.Number)), nil)
		if err != nil {
			return found, err
		}
		if status != http.StatusOK {
			apiErr := restError(status, body)
			if apiErr.Unavailable() {
				c.stacksUnavailable = true
			}
			return found, apiErr
		}

		var wires []stackWire
		if err := json.Unmarshal(body, &wires); err != nil {
			return found, fmt.Errorf("decoding stacks: %w", err)
		}
		for i := range wires {
			stack := wires[i].toStack()
			if !stack.Open || !stack.HasLive() {
				continue
			}
			for _, entry := range stack.Entries {
				found[entry.Number] = stack
			}
		}
	}

	return found, nil
}

func pullRequestNumbers(prs []*github.PullRequest) []int {
	numbers := make([]int, 0, len(prs))
	for _, pr := range prs {
		numbers = append(numbers, pr.Number)
	}
	return numbers
}

// CreateStack registers the pull requests, ordered bottom first, as a stack.
// GitHub requires at least two, already chained by base ref.
func (c *client) CreateStack(ctx context.Context, prs []*github.PullRequest) (*github.Stack, error) {
	numbers := pullRequestNumbers(prs)
	if len(numbers) < 2 {
		return nil, fmt.Errorf("a stack needs at least 2 pull requests, got %d", len(numbers))
	}

	status, body, err := c.restDo(ctx, http.MethodPost, c.stacksPath(""),
		map[string][]int{"pull_requests": numbers})
	if err != nil {
		return nil, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		apiErr := restError(status, body)
		if apiErr.Unavailable() {
			c.stacksUnavailable = true
		}
		return nil, apiErr
	}

	stack, err := decodeStack(body)
	if err != nil {
		return nil, err
	}
	if c.config.User.LogGitHubCalls {
		fmt.Printf("> github create stack %d : %v\n", stack.Number, numbers)
	}
	return stack, nil
}

// AddToStack appends pull requests to the top of a stack. Only the delta may be
// passed; re-sending an existing member is rejected.
func (c *client) AddToStack(ctx context.Context, stack *github.Stack,
	prs []*github.PullRequest) (*github.Stack, error) {
	numbers := pullRequestNumbers(prs)
	if len(numbers) == 0 {
		return stack, nil
	}

	status, body, err := c.restDo(ctx, http.MethodPost,
		c.stacksPath(fmt.Sprintf("/%d/add", stack.Number)),
		map[string][]int{"pull_requests": numbers})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return nil, restError(status, body)
	}

	updated, err := decodeStack(body)
	if err != nil {
		return nil, err
	}
	if c.config.User.LogGitHubCalls {
		fmt.Printf("> github add to stack %d : %v\n", updated.Number, numbers)
	}
	return updated, nil
}

// Unstack removes every unmerged pull request from the stack. Merged members
// stay behind, and the stack survives holding them. A stack with nothing
// removable responds with 422, so unstacking twice is an error, not a no-op.
func (c *client) Unstack(ctx context.Context, stack *github.Stack) (*github.Stack, error) {
	status, body, err := c.restDo(ctx, http.MethodPost,
		c.stacksPath(fmt.Sprintf("/%d/unstack", stack.Number)), nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNoContent {
		if c.config.User.LogGitHubCalls {
			fmt.Printf("> github dissolved stack %d\n", stack.Number)
		}
		return nil, nil
	}
	if status != http.StatusOK {
		return nil, restError(status, body)
	}

	remaining, err := decodeStack(body)
	if err != nil {
		return nil, err
	}
	if c.config.User.LogGitHubCalls {
		fmt.Printf("> github unstacked %d\n", stack.Number)
	}
	return remaining, nil
}

type mergeAsyncWire struct {
	Status  string `json:"status"`
	Details struct {
		Message string `json:"message"`
		UUID    string `json:"uuid"`
	} `json:"details"`
}

func (w *mergeAsyncWire) toResult() *github.MergeResult {
	return &github.MergeResult{
		Status:  w.Status,
		Message: w.Details.Message,
		UUID:    w.Details.UUID,
	}
}

func (c *client) mergeAsyncPath(prNumber int, suffix string) string {
	return fmt.Sprintf("/repos/%s/%s/pulls/%d/merge-async%s",
		c.config.Repo.GitHubRepoOwner, c.config.Repo.GitHubRepoName, prNumber, suffix)
}

// MergePullRequestAsync merges the pull request and, when it is stacked, every
// pull request below it, blocking until the merge is terminal. A failure GitHub
// reports immediately comes back as a failed result rather than an error.
func (c *client) MergePullRequestAsync(ctx context.Context, pr *github.PullRequest,
	mergeMethod genclient.PullRequestMergeMethod) (*github.MergeResult, error) {
	request := map[string]string{
		"merge_method": strings.ToLower(string(mergeMethod)),
	}
	// Guard against the branch having moved since the pull requests were read.
	if pr.Commit.CommitHash != "" {
		request["sha"] = pr.Commit.CommitHash
	}

	status, body, err := c.restDo(ctx, http.MethodPut, c.mergeAsyncPath(pr.Number, ""), request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("interrupted while requesting the merge of pull request %d; "+
				"it may still have started on GitHub, check git spr status", pr.Number)
		}
		return nil, err
	}

	var wire mergeAsyncWire
	decodeErr := json.Unmarshal(body, &wire)

	switch {
	case status == http.StatusOK || status == http.StatusAccepted:
	case status == http.StatusConflict && decodeErr == nil && wire.Details.UUID != "":
		// Already in flight, and the response identifies it, so follow that one.
		log.Debug().Int("number", pr.Number).Msg("merge already in progress, polling existing request")
	case status == http.StatusBadRequest && decodeErr == nil && wire.Status != "":
		return wire.toResult(), nil
	default:
		return nil, restError(status, body)
	}

	if decodeErr != nil {
		return nil, fmt.Errorf("decoding merge response: %w", decodeErr)
	}

	result := wire.toResult()
	if result.Done() {
		return result, nil
	}
	if result.UUID == "" {
		return nil, fmt.Errorf("github did not return a merge id for pull request %d", pr.Number)
	}
	return c.pollMerge(ctx, pr, result.UUID)
}

func (c *client) pollMerge(ctx context.Context, pr *github.PullRequest,
	uuid string) (*github.MergeResult, error) {
	deadline := time.Now().Add(mergePollBudget)
	wait := mergePollInitial

	interrupted := func() error {
		return fmt.Errorf(
			"interrupted while waiting for the merge of pull request %d (id %s); "+
				"it is running on GitHub and will finish without spr", pr.Number, uuid)
	}

	for {
		select {
		case <-ctx.Done():
			return nil, interrupted()
		case <-time.After(wait):
		}

		status, body, err := c.restDo(ctx, http.MethodGet,
			c.mergeAsyncPath(pr.Number, "/"+uuid), nil)
		if err != nil {
			if ctx.Err() != nil {
				return nil, interrupted()
			}
			return nil, err
		}
		if status != http.StatusOK {
			return nil, restError(status, body)
		}

		var wire mergeAsyncWire
		if err := json.Unmarshal(body, &wire); err != nil {
			return nil, fmt.Errorf("decoding merge status: %w", err)
		}
		if result := wire.toResult(); result.Done() {
			return result, nil
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf(
				"timed out waiting for the merge of pull request %d (id %s); "+
					"it may still complete on GitHub", pr.Number, uuid)
		}

		wait = wait * 3 / 2
		if wait > mergePollMax {
			wait = mergePollMax
		}
	}
}
