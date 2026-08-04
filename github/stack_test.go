package github

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// mergedBottomStack mirrors the state after natively merging the bottom two
// pull requests of a four deep stack: the merged ones stay members forever.
func mergedBottomStack() *Stack {
	return &Stack{
		Number:  8,
		BaseRef: "main",
		Open:    true,
		Entries: []StackEntry{
			{Number: 5, State: "closed", Merged: true, HeadRef: "s1"},
			{Number: 6, State: "closed", Merged: true, HeadRef: "s2"},
			{Number: 7, State: "open", HeadRef: "s3"},
			{Number: 9, State: "open", HeadRef: "s4"},
		},
	}
}

func TestStackLiveNumbersSkipsMergedAndClosed(t *testing.T) {
	stack := mergedBottomStack()
	require.Equal(t, []int{7, 9}, stack.LiveNumbers())
	require.True(t, stack.HasLive())

	// A pull request closed because its commit went away is still a member.
	stack.Entries = append(stack.Entries, StackEntry{Number: 11, State: "closed"})
	require.Equal(t, []int{7, 9}, stack.LiveNumbers())
}

func TestStackContainsIncludesMergedMembers(t *testing.T) {
	stack := mergedBottomStack()
	require.True(t, stack.Contains(5), "merged members can't be unstacked, so they still count")
	require.True(t, stack.Contains(9))
	require.False(t, stack.Contains(99))
}

func TestStackPositionIsOverLiveMembers(t *testing.T) {
	stack := mergedBottomStack()
	require.Equal(t, 1, stack.Position(7))
	require.Equal(t, 2, stack.Position(9))
	require.Equal(t, 0, stack.Position(5), "a merged member has no live position")
	require.Equal(t, 0, stack.Position(99))
}

func TestStackHasLiveFalseWhenAllMerged(t *testing.T) {
	stack := &Stack{
		Number: 4,
		Open:   false,
		Entries: []StackEntry{
			{Number: 1, State: "closed", Merged: true},
		},
	}
	require.False(t, stack.HasLive())
	require.Empty(t, stack.LiveNumbers())
}

func TestMergeResultDoneAndMerged(t *testing.T) {
	tests := []struct {
		status string
		done   bool
		merged bool
	}{
		{MergeStatusPending, false, false},
		{MergeStatusMerged, true, true},
		// Enqueued is terminal for spr's purposes, but the pull requests have
		// not landed - the merge queue still has to process them.
		{MergeStatusEnqueued, true, false},
		{MergeStatusFailed, true, false},
	}
	for _, tc := range tests {
		result := &MergeResult{Status: tc.status}
		require.Equal(t, tc.done, result.Done(), "Done for %q", tc.status)
		require.Equal(t, tc.merged, result.Merged(), "Merged for %q", tc.status)
	}
}
