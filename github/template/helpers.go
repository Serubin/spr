package template

import (
	"bytes"
	"fmt"

	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/github"
)

/*
func AddManualMergeNotice(body string) string {
	return body + "\n\n" +
		"⚠️ *Part of a stack created by [spr](https://github.com/ejoffe/spr). " +
		"Do not merge manually using the UI - doing so may have unexpected results.*"
}
*/

// ManualMergeNotice is the footer added to every pull request body. Merging
// from the UI only confuses spr when GitHub doesn't know about the stack.
func ManualMergeNotice(githubStack bool) string {
	// The footer is rendered before the stack exists, and the stack may never form.
	if githubStack {
		return "⚠️ *Part of a stack created by [spr](https://github.com/ejoffe/spr). " +
			"Merge with `git spr merge`, or with **Merge stack** when GitHub shows this pull request in a stack - " +
			"merging from the UI otherwise may have unexpected results.*"
	}
	return "⚠️ *Part of a stack created by [spr](https://github.com/ejoffe/spr). " +
		"Do not merge manually using the UI - doing so may have unexpected results.*"
}

func FormatStackMarkdown(commit git.Commit, stack []*github.PullRequest, showPrTitlesInStack bool) string {
	var buf bytes.Buffer
	for i := len(stack) - 1; i >= 0; i-- {
		isCurrent := stack[i].Commit == commit
		var suffix string
		if isCurrent {
			suffix = " ⬅"
		} else {
			suffix = ""
		}
		var prTitle string
		if showPrTitlesInStack {
			prTitle = fmt.Sprintf("%s ", stack[i].Title)
		} else {
			prTitle = ""
		}

		buf.WriteString(fmt.Sprintf("- %s#%d%s\n", prTitle, stack[i].Number, suffix))
	}

	return buf.String()
}
