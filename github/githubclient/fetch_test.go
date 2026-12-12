package githubclient

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ejoffe/spr/config"
	"github.com/ejoffe/spr/github/githubclient/fezzik_types"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
	"github.com/stretchr/testify/require"
)

// pagedGenClient serves PullRequests pages keyed by the cursor it is asked for.
type pagedGenClient struct {
	genclient.Client
	pages   map[string]string
	cursors []string
}

func (f *pagedGenClient) PullRequests(ctx context.Context,
	repoOwner string, repoName string, cursor *string) (*genclient.PullRequestsResponse, error) {
	key := ""
	if cursor != nil {
		key = *cursor
	}
	f.cursors = append(f.cursors, key)

	var conn fezzik_types.PullRequestConnection
	if err := json.Unmarshal([]byte(f.pages[key]), &conn); err != nil {
		return nil, err
	}
	return &genclient.PullRequestsResponse{
		Viewer:     genclient.PullRequestsViewer{Login: "me"},
		Repository: &genclient.PullRequestsRepository{Id: "R1", PullRequests: conn},
	}, nil
}

func TestFetchOpenPullRequestsPagesAndFiltersByAuthor(t *testing.T) {
	api := &pagedGenClient{pages: map[string]string{
		"": `{
			"pageInfo": {"hasNextPage": true, "endCursor": "c1"},
			"nodes": [
				{"id": "a", "number": 1, "author": {"login": "me"}},
				{"id": "b", "number": 2, "author": {"login": "someone-else"}},
				null
			]
		}`,
		"c1": `{
			"pageInfo": {"hasNextPage": false, "endCursor": "c2"},
			"nodes": [
				{"id": "c", "number": 3, "author": null},
				{"id": "d", "number": 4, "author": {"login": "me"}}
			]
		}`,
	}}
	c := &client{config: config.EmptyConfig(), api: api}

	login, repoID, conn := c.fetchOpenPullRequests(context.Background())

	require.Equal(t, "me", login)
	require.Equal(t, "R1", repoID)
	require.Equal(t, []string{"", "c1"}, api.cursors)
	var numbers []int
	for _, node := range *conn.Nodes {
		numbers = append(numbers, node.Number)
	}
	require.Equal(t, []int{1, 4}, numbers)
}
