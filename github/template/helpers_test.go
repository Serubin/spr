package template

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The footer must not warn people off the UI when a native stack enables it.
func TestManualMergeNoticeFollowsStackSupport(t *testing.T) {
	withoutStack := ManualMergeNotice(false)
	require.Contains(t, withoutStack, "Do not merge manually using the UI",
		"without a native stack, merging in the UI does confuse spr")

	withStack := ManualMergeNotice(true)
	require.NotContains(t, withStack, "Do not merge manually",
		"GitHub understands the stack, so merging from the UI is supported")
	require.Contains(t, withStack, "when GitHub shows this pull request in a stack",
		"the footer can't promise a stack that may never have formed")

	for _, notice := range []string{withoutStack, withStack} {
		require.True(t, strings.HasPrefix(notice, "⚠️ *Part of a stack created by [spr]"),
			"both forms keep the spr attribution")
	}
}
