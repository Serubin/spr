package template_stack

import (
	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/template"
)

type StackTemplatizer struct {
	showPrTitlesInStack bool
	githubStack         bool
}

func NewStackTemplatizer(showPrTitlesInStack bool, githubStack bool) *StackTemplatizer {
	return &StackTemplatizer{showPrTitlesInStack: showPrTitlesInStack, githubStack: githubStack}
}

func (t *StackTemplatizer) Title(info *github.GitHubInfo, commit git.Commit) string {
	return commit.Subject
}

func (t *StackTemplatizer) Body(info *github.GitHubInfo, commit git.Commit, pr *github.PullRequest) string {
	body := commit.Body

	body += "\n\n"
	body += "---\n"
	// GitHub's stack map replaces the list.
	if !t.githubStack {
		body += "**Stack**:\n"
		body += template.FormatStackMarkdown(commit, info.PullRequests, t.showPrTitlesInStack)
		body += "---\n"
	}
	body += template.ManualMergeNotice(t.githubStack)
	return body
}
