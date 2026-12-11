package spr

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/ejoffe/profiletimer"
	"github.com/ejoffe/rake"
	"github.com/ejoffe/spr/config"
	"github.com/ejoffe/spr/config/config_parser"
	"github.com/ejoffe/spr/git"
	"github.com/ejoffe/spr/github"
	"github.com/ejoffe/spr/github/githubclient/gen/genclient"
)

// NewStackedPR constructs and returns a new stackediff instance.
func NewStackedPR(config *config.Config, github github.GitHubInterface, gitcmd git.GitInterface) *stackediff {
	return &stackediff{
		config:       config,
		github:       github,
		gitcmd:       gitcmd,
		profiletimer: profiletimer.StartNoopTimer(),

		output: os.Stdout,
		input:  os.Stdin,
	}
}

type stackediff struct {
	config        *config.Config
	github        github.GitHubInterface
	gitcmd        git.GitInterface
	profiletimer  profiletimer.Timer
	DetailEnabled bool
	TextEnabled   bool

	output       io.Writer
	input        io.Reader
	synchronized bool // When true code is executed without goroutines. Allows test to be deterministic

	// lastStack is remembered so status doesn't look it up a second time.
	stackWarned     bool
	lastStack       *github.Stack
	stackLookupDone bool
}

// AmendCommit enables one to easily amend a commit in the middle of a stack
//
//	of commits. A list of commits is printed and one can be chosen to be amended.
func (sd *stackediff) AmendCommit(ctx context.Context) {
	localCommits := git.GetLocalCommitStack(sd.config, sd.gitcmd)
	if len(localCommits) == 0 {
		fmt.Fprintf(sd.output, "No commits to amend\n")
		return
	}

	for i := len(localCommits) - 1; i >= 0; i-- {
		commit := localCommits[i]
		fmt.Fprintf(sd.output, " %d : %s : %s\n", i+1, commit.CommitID[0:8], commit.Subject)
	}

	if len(localCommits) == 1 {
		fmt.Fprintf(sd.output, "Commit to amend (%d): ", 1)
	} else {
		fmt.Fprintf(sd.output, "Commit to amend (%d-%d): ", 1, len(localCommits))
	}

	reader := bufio.NewReader(sd.input)
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	commitIndex, err := strconv.Atoi(line)
	if err != nil || commitIndex < 1 || commitIndex > len(localCommits) {
		fmt.Fprint(sd.output, "Invalid input\n")
		return
	}
	commitIndex = commitIndex - 1
	check(err)
	sd.gitcmd.MustGit("commit --fixup "+localCommits[commitIndex].CommitHash, nil)

	rebaseCmd := fmt.Sprintf("rebase -i --autosquash --autostash %s/%s",
		sd.config.Repo.GitHubRemote, sd.config.Repo.GitHubBranch)
	sd.gitcmd.MustGit(rebaseCmd, nil)
}

func (sd *stackediff) editStatePath() string {
	return filepath.Join(sd.gitcmd.RootDir(), ".git", "spr_edit_state")
}

func (sd *stackediff) isEditing() bool {
	_, err := os.Stat(sd.editStatePath())
	return err == nil
}

// EditCommit starts an interactive edit session on a commit in the stack.
//
//	The user picks a commit, and the tool starts a rebase with an edit stop
//	at that commit. The user can then edit files and run `git spr edit --done`
//	to amend and restore the stack.
func (sd *stackediff) EditCommit(ctx context.Context) {
	if sd.isEditing() {
		fmt.Fprintf(sd.output, "Already editing a commit.\n")
		fmt.Fprintf(sd.output, "Run 'git spr edit --done' to finish or 'git spr edit --abort' to cancel.\n")
		return
	}

	localCommits := git.GetLocalCommitStack(sd.config, sd.gitcmd)
	if len(localCommits) == 0 {
		fmt.Fprintf(sd.output, "No commits to edit\n")
		return
	}

	for i := len(localCommits) - 1; i >= 0; i-- {
		commit := localCommits[i]
		fmt.Fprintf(sd.output, " %d : %s : %s\n", i+1, commit.CommitID[0:8], commit.Subject)
	}

	if len(localCommits) == 1 {
		fmt.Fprintf(sd.output, "Commit to edit (%d): ", 1)
	} else {
		fmt.Fprintf(sd.output, "Commit to edit (%d-%d): ", 1, len(localCommits))
	}

	reader := bufio.NewReader(sd.input)
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	commitIndex, err := strconv.Atoi(line)
	if err != nil || commitIndex < 1 || commitIndex > len(localCommits) {
		fmt.Fprint(sd.output, "Invalid input\n")
		return
	}
	commitIndex = commitIndex - 1

	targetCommit := localCommits[commitIndex]

	// Write state file so --done knows we're in an edit session
	stateContent := fmt.Sprintf("commit_id=%s\ncommit_subject=%s\n", targetCommit.CommitID, targetCommit.Subject)
	err = os.WriteFile(sd.editStatePath(), []byte(stateContent), 0644)
	check(err)

	// Use the spr binary itself as the sequence editor to rewrite 'pick' to 'edit'
	// for the target commit. Git invokes the editor as: <editor> <todo-file>
	exe, err := os.Executable()
	check(err)
	editorCmd := fmt.Sprintf("%s _edit-sequence %s", exe, targetCommit.CommitHash[:7])

	rebaseCmd := fmt.Sprintf("rebase -i --autostash %s/%s",
		sd.config.Repo.GitHubRemote, sd.config.Repo.GitHubBranch)
	err = sd.gitcmd.GitWithEditor(rebaseCmd, nil, editorCmd)
	if err != nil {
		// Clean up state file on failure
		os.Remove(sd.editStatePath())
		fmt.Fprintf(sd.output, "Failed to start edit session: %s\n", err)
		return
	}

	fmt.Fprintf(sd.output, "\nEditing commit %d: %s\n", commitIndex+1, targetCommit.Subject)
	fmt.Fprintf(sd.output, "Make your changes, then run: git spr edit --done\n")
	fmt.Fprintf(sd.output, "To cancel, run: git spr edit --abort\n")
}

// EditCommitDone finishes an edit session by amending the current commit
//
//	and continuing the rebase to restore the full stack.
func (sd *stackediff) EditCommitDone(ctx context.Context, update bool) {
	if !sd.isEditing() {
		fmt.Fprintf(sd.output, "No edit session in progress.\n")
		return
	}

	// Stage modifications and deletions to tracked files only.
	// Using -u instead of -A avoids accidentally staging untracked files.
	sd.gitcmd.MustGit("add -u", nil)

	// Check if we're resolving a rebase conflict or at the initial edit stop.
	// Git creates .git/REBASE_HEAD when a rebase stops due to a conflict,
	// but NOT when it stops at an 'edit' point.
	rebaseHeadPath := filepath.Join(sd.gitcmd.RootDir(), ".git", "REBASE_HEAD")
	_, rebaseHeadErr := os.Stat(rebaseHeadPath)
	isConflictResolution := rebaseHeadErr == nil

	if isConflictResolution {
		// We're resolving a conflict that occurred while replaying commits
		// above the edited commit. Just continue the rebase — git will
		// create the proper commit from the staged conflict resolution.
		// Do NOT amend here, as that would squash this commit's changes
		// into the previous commit.
		err := sd.gitcmd.Git("rebase --continue", nil)
		if err != nil {
			fmt.Fprintf(sd.output, "Rebase conflict detected. Resolve conflicts and run 'git spr edit --done' again.\n")
			return
		}
	} else {
		// We're at the initial edit stop. Amend the target commit with
		// the user's changes, then continue the rebase to replay the
		// remaining commits on top.
		err := sd.gitcmd.Git("commit --amend --no-edit", nil)
		if err != nil {
			fmt.Fprintf(sd.output, "Failed to amend commit: %s\n", err)
			fmt.Fprintf(sd.output, "Resolve any issues and try again.\n")
			return
		}

		err = sd.gitcmd.Git("rebase --continue", nil)
		if err != nil {
			fmt.Fprintf(sd.output, "Rebase conflict detected. Resolve conflicts and run 'git spr edit --done' again.\n")
			return
		}
	}

	// Clean up state file
	os.Remove(sd.editStatePath())
	fmt.Fprintf(sd.output, "Stack restored successfully.\n")

	if update {
		sd.UpdatePullRequests(ctx, nil, nil)
	}
}

// EditCommitAbort aborts the current edit session and restores the original stack.
func (sd *stackediff) EditCommitAbort(ctx context.Context) {
	if !sd.isEditing() {
		fmt.Fprintf(sd.output, "No edit session in progress.\n")
		return
	}

	err := sd.gitcmd.Git("rebase --abort", nil)
	if err != nil {
		fmt.Fprintf(sd.output, "Failed to abort: %s\n", err)
		return
	}

	os.Remove(sd.editStatePath())
	fmt.Fprintf(sd.output, "Edit session aborted.\n")
}

func (sd *stackediff) addReviewers(ctx context.Context,
	pr *github.PullRequest, reviewers []string, assignable []github.RepoAssignee,
) {
	userIDs := make([]string, 0, len(reviewers))
	for _, r := range reviewers {
		found := false
		for _, u := range assignable {
			if strings.EqualFold(r, u.Login) {
				found = true
				userIDs = append(userIDs, u.ID)
				break
			}
		}
		if !found {
			check(fmt.Errorf("unable to add reviewer, user %q not found", r))
		}
	}
	sd.github.AddReviewers(ctx, pr, userIDs)
}

func alignLocalCommits(commits []git.Commit, prs []*github.PullRequest) []git.Commit {
	remoteCommits := map[string]bool{}
	for _, pr := range prs {
		for _, c := range pr.Commits {
			remoteCommits[c.CommitID] = c.CommitID == pr.Commit.CommitID
		}
	}

	var result []git.Commit
	for _, commit := range commits {
		if head, ok := remoteCommits[commit.CommitID]; ok && !head {
			continue
		}

		result = append(result, commit)
	}

	return result
}

// UpdatePullRequests implements a stacked diff workflow on top of github.
//
//	Each time it's called it compares the local branch unmerged commits
//	 with currently open pull requests in github.
//	It will create a new pull request for all new commits, and update the
//	 pull request if a commit has been amended.
//	In the case where commits are reordered, the corresponding pull requests
//	 will also be reordered to match the commit stack order.
func (sd *stackediff) UpdatePullRequests(ctx context.Context, reviewers []string, count *uint) {
	sd.profiletimer.Step("UpdatePullRequests::Start")
	reviewers = append(sd.config.Repo.DefaultReviewers, reviewers...)
	githubInfo := sd.fetchAndGetGitHubInfo(ctx)
	if githubInfo == nil {
		return
	}
	sd.profiletimer.Step("UpdatePullRequests::FetchAndGetGitHubInfo")
	localCommits := alignLocalCommits(git.GetLocalCommitStack(sd.config, sd.gitcmd), githubInfo.PullRequests)
	sd.profiletimer.Step("UpdatePullRequests::GetLocalCommitStack")

	// close prs for deleted commits
	var validPullRequests []*github.PullRequest
	var closingPullRequests []*github.PullRequest
	localCommitMap := map[string]*git.Commit{}
	for _, commit := range localCommits {
		localCommitMap[commit.CommitID] = &commit
	}
	for _, pr := range githubInfo.PullRequests {
		if _, found := localCommitMap[pr.Commit.CommitID]; !found {
			closingPullRequests = append(closingPullRequests, pr)
		} else {
			validPullRequests = append(validPullRequests, pr)
		}
	}

	reordered := commitsReordered(localCommits, validPullRequests)

	// GitHub refuses to change the base branch of a stacked pull request, and a
	// closed one stays behind as a dead member. Both are about to happen.
	if len(closingPullRequests) > 0 || reordered {
		if err := sd.dissolveStack(ctx, githubInfo.PullRequests); err != nil {
			check(fmt.Errorf("%w; stopped before changing any pull request, run git spr update again to retry", err))
		}
	}

	for _, pr := range closingPullRequests {
		sd.github.CommentPullRequest(ctx, pr, "Closing pull request: commit has gone away")
		sd.github.ClosePullRequest(ctx, pr)
	}
	githubInfo.PullRequests = validPullRequests

	if reordered {
		wg := new(sync.WaitGroup)
		wg.Add(len(githubInfo.PullRequests))

		// if commits have been reordered :
		//   first - rebase all pull requests to target branch
		//   then - update all pull requests
		for i := range githubInfo.PullRequests {
			fn := func(i int) {
				pr := githubInfo.PullRequests[i]
				sd.github.UpdatePullRequest(ctx, sd.gitcmd, githubInfo, githubInfo.PullRequests, pr, pr.Commit, nil)
				wg.Done()
			}
			if sd.synchronized {
				fn(i)
			} else {
				go fn(i)
			}
		}

		wg.Wait()
		sd.profiletimer.Step("UpdatePullRequests::ReparentPullRequestsToMaster")
	}

	if !sd.syncCommitStackToGitHub(ctx, localCommits, githubInfo) {
		return
	}
	sd.profiletimer.Step("UpdatePullRequests::SyncCommitStackToGithub")

	type prUpdate struct {
		pr         *github.PullRequest
		commit     git.Commit
		prevCommit *git.Commit
	}

	updateQueue := make([]prUpdate, 0)
	var assignable []github.RepoAssignee

	// iterate through local_commits and update pull_requests
	var prevCommit *git.Commit
	for commitIndex, c := range localCommits {
		if c.WIP {
			break
		}
		prFound := false
		for _, pr := range githubInfo.PullRequests {
			if c.CommitID == pr.Commit.CommitID {
				prFound = true
				updateQueue = append(updateQueue, prUpdate{pr, c, prevCommit})
				pr.Commit = c
				if len(reviewers) != 0 {
					fmt.Fprintf(sd.output, "warning: not updating reviewers for PR #%d\n", pr.Number)
				}
				prevCommit = &localCommits[commitIndex]
				break
			}
		}
		if !prFound {
			// if pull request is not found for this commit_id it means the commit
			//  is new and we need to create a new pull request
			pr := sd.github.CreatePullRequest(ctx, sd.gitcmd, githubInfo, c, prevCommit)
			githubInfo.PullRequests = append(githubInfo.PullRequests, pr)
			updateQueue = append(updateQueue, prUpdate{pr, c, prevCommit})
			if len(reviewers) != 0 {
				if assignable == nil {
					assignable = sd.github.GetAssignableUsers(ctx)
				}
				sd.addReviewers(ctx, pr, reviewers, assignable)
			}
			prevCommit = &localCommits[commitIndex]
		}

		if count != nil && (commitIndex+1) == int(*count) {
			break
		}
	}
	sd.profiletimer.Step("UpdatePullRequests::updatePullRequests")

	wg := new(sync.WaitGroup)
	wg.Add(len(updateQueue))
	var failedUpdates atomic.Int32

	// Sort the PR stack by the local commit order, in case some commits were reordered
	sortedPullRequests := sortPullRequestsByLocalCommitOrder(githubInfo.PullRequests, localCommits)
	for i := range updateQueue {
		fn := func(i int) {
			pr := updateQueue[i]
			if err := sd.github.UpdatePullRequest(ctx, sd.gitcmd, githubInfo, sortedPullRequests, pr.pr, pr.commit, pr.prevCommit); err != nil {
				failedUpdates.Add(1)
			}
			wg.Done()
		}
		if sd.synchronized {
			fn(i)
		} else {
			go fn(i)
		}
	}

	wg.Wait()

	if reordered {
		queued := make(map[*github.PullRequest]bool, len(updateQueue))
		for _, update := range updateQueue {
			queued[update.pr] = true
		}
		failedUpdates.Add(int32(sd.restoreUnqueuedBases(ctx, localCommits, githubInfo.PullRequests, queued)))
	}

	sd.profiletimer.Step("UpdatePullRequests::commitUpdateQueue")

	sd.reconcileStack(ctx, desiredStack(localCommits, githubInfo.PullRequests))
	sd.profiletimer.Step("UpdatePullRequests::reconcileStack")

	sd.StatusPullRequests(ctx)

	if n := failedUpdates.Load(); n > 0 {
		check(fmt.Errorf("%d pull request update(s) failed%s; run git spr update again to retry",
			n, sd.stackHint()))
	}
}

// MergePullRequests will go through all the current pull requests
//
//	and merge all requests that are mergeable.
//
// For a pull request to be mergeable it has to:
//   - have at least one approver
//   - pass all checks
//   - have no merge conflicts
//   - not be on top of another unmergable request
//   - pass merge checks (using 'spr check') if configured
//
// In order to merge a stack of pull requests without generating conflicts
//
//	and other pr issues. We find the top mergeable pull request in the stack,
//	than we change this pull request's base to be master and then merge the
//	pull request. This one merge in effect merges all the commits in the stack.
//	We than close all the pull requests which are below the merged request, as
//	their commits have already been merged.
func (sd *stackediff) MergePullRequests(ctx context.Context, count *uint) {
	sd.profiletimer.Step("MergePullRequests::Start")
	githubInfo := sd.github.GetInfo(ctx, sd.gitcmd)
	sd.profiletimer.Step("MergePullRequests::getGitHubInfo")

	// MergeCheck
	if sd.config.Repo.MergeCheck != "" {
		localCommits := git.GetLocalCommitStack(sd.config, sd.gitcmd)
		if len(localCommits) > 0 {
			lastCommit := localCommits[len(localCommits)-1]
			checkedCommit, found := sd.config.State.MergeCheckCommit[githubInfo.Key()]

			if !found {
				check(errors.New("need to run merge check 'spr check' before merging"))
			} else if checkedCommit != "SKIP" && lastCommit.CommitHash != checkedCommit {
				check(errors.New("need to run merge check 'spr check' before merging"))
			}
		}
	}

	// Figure out top most pr in the stack that is mergeable
	var prIndex int
	for prIndex = 0; prIndex < len(githubInfo.PullRequests); prIndex++ {
		pr := githubInfo.PullRequests[prIndex]
		if !pr.Mergeable(sd.config) {
			prIndex--
			break
		}
		if count != nil && (prIndex+1) == int(*count) {
			break
		}
	}
	if prIndex == len(githubInfo.PullRequests) {
		prIndex--
	}
	if prIndex == -1 {
		check(errors.New("no mergeable pull requests found in the stack"))
		return
	}
	prToMerge := githubInfo.PullRequests[prIndex]

	mergeMethod, err := sd.config.MergeMethod()
	check(err)

	// A native stack lands everything up to prToMerge as one atomic operation,
	// each genuinely merged rather than closed.
	if sd.nativeMergeStack(ctx, githubInfo, prIndex) != nil {
		sd.mergeStackNatively(ctx, githubInfo, prIndex, mergeMethod)
		sd.profiletimer.Step("MergePullRequests::End")
		return
	}

	// Merging it while it still points at the branch below would land it there.
	if prToMerge.ToBranch != sd.config.Repo.GitHubBranch {
		// GitHub refuses to change the base of a stacked pull request.
		if err := sd.dissolveStack(ctx, githubInfo.PullRequests[:prIndex+1]); err != nil {
			check(fmt.Errorf("%w; nothing was merged", err))
		}
		err := sd.github.UpdatePullRequest(ctx, sd.gitcmd, githubInfo, githubInfo.PullRequests, prToMerge, prToMerge.Commit, nil)
		if err != nil {
			check(fmt.Errorf("%w%s; nothing was merged, since pull request #%d still targets %s",
				err, sd.stackHint(), prToMerge.Number, prToMerge.ToBranch))
		}
	}
	sd.profiletimer.Step("MergePullRequests::update pr base")

	// Merge pull request
	sd.github.MergePullRequest(ctx, prToMerge, mergeMethod)
	if sd.config.User.DeleteMergedBranches {
		sd.gitcmd.DeleteRemoteBranch(ctx, prToMerge.FromBranch)
	}

	// Close all the pull requests in the stack below the merged pr
	//  Before closing add a review comment with the pr that merged the commit.
	for i := 0; i < prIndex; i++ {
		pr := githubInfo.PullRequests[i]
		comment := fmt.Sprintf(
			"✓ Commit merged in pull request [#%d](https://%s/%s/%s/pull/%d)",
			prToMerge.Number, sd.config.Repo.GitHubHost, sd.config.Repo.GitHubRepoOwner, sd.config.Repo.GitHubRepoName, prToMerge.Number)
		sd.github.CommentPullRequest(ctx, pr, comment)
		sd.github.ClosePullRequest(ctx, pr)
		if sd.config.User.DeleteMergedBranches {
			sd.gitcmd.DeleteRemoteBranch(ctx, pr.FromBranch)
		}
	}
	sd.profiletimer.Step("MergePullRequests::close prs")

	for i := 0; i <= prIndex; i++ {
		pr := githubInfo.PullRequests[i]
		pr.Merged = true
		fmt.Fprintf(sd.output, "%s\n", pr.String(sd.config))
	}

	sd.profiletimer.Step("MergePullRequests::End")
}

// StatusPullRequests fetches all the users pull requests from github and
//
//	prints out the status of each. It does not make any updates locally or
//	remotely on github.
func (sd *stackediff) StatusPullRequests(ctx context.Context) {
	sd.profiletimer.Step("StatusPullRequests::Start")
	githubInfo := sd.github.GetInfo(ctx, sd.gitcmd)

	if sd.TextEnabled {
		for i := len(githubInfo.PullRequests) - 1; i >= 0; i-- {
			pr := githubInfo.PullRequests[i]
			fmt.Fprintf(sd.output, "%s\n", pr.TextString(sd.config))
		}
	} else if len(githubInfo.PullRequests) == 0 {
		fmt.Fprintf(sd.output, "pull request stack is empty\n")
	} else {
		if sd.DetailEnabled {
			fmt.Fprint(sd.output, header(sd.config))
		}
		if stack := sd.stackForStatus(ctx, githubInfo); stack != nil {
			fmt.Fprintf(sd.output, "stack #%d → %s (%d pull requests)\n",
				stack.Number, stack.BaseRef, len(stack.LiveNumbers()))
		}
		for i := len(githubInfo.PullRequests) - 1; i >= 0; i-- {
			pr := githubInfo.PullRequests[i]
			fmt.Fprintf(sd.output, "%s\n", pr.String(sd.config))
		}
	}
	sd.profiletimer.Step("StatusPullRequests::End")
}

// stackForStatus returns the stack to show above the pull requests. An update
// already looked it up while reconciling, so only a standalone status fetches.
func (sd *stackediff) stackForStatus(ctx context.Context, info *github.GitHubInfo) *github.Stack {
	if !sd.config.Repo.GitHubStack || len(info.PullRequests) < 2 {
		return nil
	}
	if sd.stackLookupDone {
		return sd.lastStack
	}

	sd.stackLookupDone = true
	stacks, err := sd.distinctStacks(ctx, info.PullRequests)
	if err != nil {
		sd.warnStack(err)
		return nil
	}
	if len(stacks) == 1 {
		sd.lastStack = stacks[0]
	}
	return sd.lastStack
}

// SyncStack synchronizes your local stack with remote's
func (sd *stackediff) SyncStack(ctx context.Context) {
	sd.profiletimer.Step("SyncStack::Start")
	defer sd.profiletimer.Step("SyncStack::End")

	githubInfo := sd.github.GetInfo(ctx, sd.gitcmd)

	if len(githubInfo.PullRequests) == 0 {
		fmt.Fprintf(sd.output, "pull request stack is empty\n")
		return
	}

	lastPR := githubInfo.PullRequests[len(githubInfo.PullRequests)-1]
	syncCommand := fmt.Sprintf("cherry-pick ..%s", lastPR.Commit.CommitHash)
	err := sd.gitcmd.Git(syncCommand, nil)
	check(err)
}

func (sd *stackediff) RunMergeCheck(ctx context.Context) {
	sd.profiletimer.Step("RunMergeCheck::Start")
	defer sd.profiletimer.Step("RunMergeCheck::End")

	if sd.config.Repo.MergeCheck == "" {
		fmt.Println("use MergeCheck to configure a pre merge check command to run")
		return
	}

	localCommits := git.GetLocalCommitStack(sd.config, sd.gitcmd)
	if len(localCommits) == 0 {
		fmt.Println("no local commits - nothing to check")
		return
	}

	githubInfo := sd.github.GetInfo(ctx, sd.gitcmd)

	sigch := make(chan os.Signal, 1)
	signal.Notify(sigch, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigch)

	var cmd *exec.Cmd
	splitCmd := strings.Split(sd.config.Repo.MergeCheck, " ")
	if len(splitCmd) == 1 {
		cmd = exec.Command(splitCmd[0])
	} else {
		cmd = exec.Command(splitCmd[0], splitCmd[1:]...)
	}
	cmd.Env = os.Environ()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Start()
	check(err)

	go func() {
		_, ok := <-sigch
		if ok {
			err := cmd.Process.Signal(syscall.SIGKILL)
			check(err)
		}
	}()

	err = cmd.Wait()
	if err != nil {
		sd.config.State.MergeCheckCommit[githubInfo.Key()] = ""
		rake.LoadSources(sd.config.State,
			rake.YamlFileWriter(config_parser.InternalConfigFilePath()))
		fmt.Printf("MergeCheck FAILED: %s\n", err)
		return
	}

	lastCommit := localCommits[len(localCommits)-1]
	sd.config.State.MergeCheckCommit[githubInfo.Key()] = lastCommit.CommitHash
	rake.LoadSources(sd.config.State,
		rake.YamlFileWriter(config_parser.InternalConfigFilePath()))
	fmt.Println("MergeCheck PASSED")
}

// ProfilingEnable enables stopwatch profiling
func (sd *stackediff) ProfilingEnable() {
	sd.profiletimer = profiletimer.StartProfileTimer()
}

// ProfilingSummary prints profiling info to stdout
func (sd *stackediff) ProfilingSummary() {
	err := sd.profiletimer.ShowResults()
	check(err)
}

func commitsReordered(localCommits []git.Commit, pullRequests []*github.PullRequest) bool {
	for i := 0; i < len(pullRequests); i++ {
		// Fewer local commits than pull requests means the mapping changed.
		if i >= len(localCommits) {
			return true
		}
		if localCommits[i].CommitID != pullRequests[i].Commit.CommitID {
			return true
		}
	}
	return false
}

// desiredStack returns the pull requests making up the stack, bottom first. It
// stops at the first WIP commit, above which the base refs no longer form the
// unbroken chain GitHub requires.
func desiredStack(localCommits []git.Commit, pullRequests []*github.PullRequest) []*github.PullRequest {
	byCommitID := make(map[string]*github.PullRequest, len(pullRequests))
	for _, pr := range pullRequests {
		byCommitID[pr.Commit.CommitID] = pr
	}

	var desired []*github.PullRequest
	for _, commit := range localCommits {
		if commit.WIP {
			break
		}
		if pr, ok := byCommitID[commit.CommitID]; ok {
			desired = append(desired, pr)
		}
	}
	return desired
}

func pullRequestNumbers(prs []*github.PullRequest) []int {
	numbers := make([]int, 0, len(prs))
	for _, pr := range prs {
		numbers = append(numbers, pr.Number)
	}
	return numbers
}

func isPrefix(prefix []int, numbers []int) bool {
	if len(prefix) > len(numbers) {
		return false
	}
	for i, n := range prefix {
		if numbers[i] != n {
			return false
		}
	}
	return true
}

// warnStack reports a stack problem once per run. Nothing here is worth
// failing a run over.
func (sd *stackediff) warnStack(err error) {
	if sd.stackWarned {
		return
	}
	sd.stackWarned = true
	fmt.Fprintf(sd.output, "warning: github stack not updated: %s\n", err)
}

// distinctStacks returns the stacks the pull requests belong to, first seen
// order.
func (sd *stackediff) distinctStacks(ctx context.Context,
	prs []*github.PullRequest) ([]*github.Stack, error) {
	found, err := sd.github.GetStacks(ctx, prs)
	if err != nil {
		return nil, err
	}

	var stacks []*github.Stack
	seen := map[int]bool{}
	for _, pr := range prs {
		stack, ok := found[pr.Number]
		if !ok || seen[stack.Number] {
			continue
		}
		seen[stack.Number] = true
		stacks = append(stacks, stack)
	}
	return stacks, nil
}

// nativeMergeStack returns the stack that can land everything up to prIndex
// atomically, or nil to fall back. Merging a pull request that isn't stacked
// would merge it into the branch below rather than the target branch.
func (sd *stackediff) nativeMergeStack(ctx context.Context,
	info *github.GitHubInfo, prIndex int) *github.Stack {
	if !sd.config.Repo.GitHubStack {
		return nil
	}
	// A merge queue is driven through auto merge, a different thing.
	if sd.config.Repo.MergeQueue {
		return nil
	}

	prs := info.PullRequests[:prIndex+1]
	if len(prs) < 2 {
		// A lone pull request already targets the target branch.
		return nil
	}

	stacks, err := sd.distinctStacks(ctx, prs)
	if err != nil {
		sd.warnStack(err)
		return nil
	}
	if len(stacks) != 1 {
		return nil
	}
	// Everything merged has to sit at the bottom of that stack, in order.
	if !isPrefix(pullRequestNumbers(prs), stacks[0].LiveNumbers()) {
		return nil
	}
	return stacks[0]
}

func (sd *stackediff) mergeStackNatively(ctx context.Context, info *github.GitHubInfo,
	prIndex int, mergeMethod genclient.PullRequestMergeMethod) {
	prToMerge := info.PullRequests[prIndex]

	// Ctrl-C ends the wait with an explanation; the merge itself runs on GitHub.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	result, err := sd.github.MergePullRequestAsync(ctx, prToMerge, mergeMethod)
	check(err)

	if !result.Merged() {
		if result.Status == github.MergeStatusEnqueued {
			// Terminal, but not landed: the queue still has to process them.
			fmt.Fprintf(sd.output, "queued for merge #%d %s\n", prToMerge.Number, prToMerge.Title)
			return
		}
		message := result.Message
		if message == "" {
			message = result.Status
		}
		check(fmt.Errorf("unable to merge pull request #%d: %s", prToMerge.Number, message))
	}

	for i := 0; i <= prIndex; i++ {
		pr := info.PullRequests[i]
		pr.Merged = true
		fmt.Fprintf(sd.output, "%s\n", pr.String(sd.config))
	}

	// Only once merged: GitHub re-targets the rest of the stack as part of it.
	if sd.config.User.DeleteMergedBranches {
		for i := 0; i <= prIndex; i++ {
			sd.gitcmd.DeleteRemoteBranch(ctx, info.PullRequests[i].FromBranch)
		}
	}
}

// dissolveStack runs before spr rewrites base branches, which GitHub rejects
// while a pull request is stacked. An error means some bases can't be changed.
func (sd *stackediff) dissolveStack(ctx context.Context, prs []*github.PullRequest) error {
	if !sd.config.Repo.GitHubStack || len(prs) == 0 {
		return nil
	}

	stacks, err := sd.distinctStacks(ctx, prs)
	if errors.Is(err, github.ErrStacksUnavailable) {
		// Nothing can be stacked here, so nothing blocks a base change.
		sd.warnStack(err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up the github stack: %w", err)
	}
	for _, stack := range stacks {
		if _, err := sd.github.Unstack(ctx, stack); err != nil {
			return fmt.Errorf("removing the pull requests from github stack #%d: %w", stack.Number, err)
		}
	}
	return nil
}

// stackHint explains a refused base change on pull requests stacked while
// githubStack was on, which spr no longer unstacks once it's off.
func (sd *stackediff) stackHint() string {
	if sd.config.Repo.GitHubStack {
		return ""
	}
	return " (if the pull requests are still in a GitHub stack, run with --stack so spr can unstack them)"
}

// restoreUnqueuedBases re-parents what the reorder pass flattened but the update
// queue didn't reach: pull requests from the first WIP commit up, or past --count.
// It returns how many failed.
func (sd *stackediff) restoreUnqueuedBases(ctx context.Context, localCommits []git.Commit,
	prs []*github.PullRequest, queued map[*github.PullRequest]bool) int {
	// Keyed by commit id, which survives an amend even when the hash is stale.
	prByCommitID := make(map[string]*github.PullRequest, len(prs))
	for _, pr := range prs {
		prByCommitID[pr.Commit.CommitID] = pr
	}

	failed := 0
	var prevCommit *git.Commit
	for i := range localCommits {
		commit := &localCommits[i]
		pr := prByCommitID[commit.CommitID]
		if pr == nil {
			continue
		}
		if !queued[pr] {
			if err := sd.github.UpdatePullRequestBase(ctx, pr, prevCommit); err != nil {
				fmt.Fprintf(sd.output, "warning: %s\n", err)
				failed++
			}
		}
		prevCommit = commit
	}
	return failed
}

// reconcileStack brings the GitHub stack in line with the local commit stack.
// Rebuilding mints a new stack number, so it only happens when membership
// actually diverged.
func (sd *stackediff) reconcileStack(ctx context.Context, desired []*github.PullRequest) {
	if !sd.config.Repo.GitHubStack {
		return
	}

	sd.stackLookupDone = true

	stacks, err := sd.distinctStacks(ctx, desired)
	if err != nil {
		sd.warnStack(err)
		return
	}
	if len(stacks) == 1 {
		sd.lastStack = stacks[0]
	}

	// GitHub needs at least two pull requests to form a stack.
	if len(desired) < 2 {
		for _, stack := range stacks {
			if _, err := sd.github.Unstack(ctx, stack); err != nil {
				sd.warnStack(err)
			}
		}
		sd.lastStack = nil
		return
	}

	create := func() {
		stack, err := sd.github.CreateStack(ctx, desired)
		if err != nil {
			sd.warnStack(err)
			sd.lastStack = nil
			return
		}
		sd.lastStack = stack
	}

	if len(stacks) == 0 {
		create()
		return
	}

	// Can't be repaired in place: a pull request belongs to one stack only.
	if len(stacks) > 1 {
		for _, stack := range stacks {
			if _, err := sd.github.Unstack(ctx, stack); err != nil {
				sd.warnStack(err)
				return
			}
		}
		create()
		return
	}

	existing := stacks[0]
	live := existing.LiveNumbers()
	want := pullRequestNumbers(desired)

	switch {
	case isPrefix(want, live) && len(want) == len(live):

	case isPrefix(live, want):
		// New pull requests on top; append just those.
		updated, err := sd.github.AddToStack(ctx, existing, desired[len(live):])
		if err != nil {
			sd.warnStack(err)
			break
		}
		sd.lastStack = updated

	case isPrefix(want, live):
		// The run only touched part of the stack; the rest is still chained.

	default:
		// Reordered or a member went away; membership can't be rewritten.
		if _, err := sd.github.Unstack(ctx, existing); err != nil {
			sd.warnStack(err)
			return
		}
		create()
	}
}

func sortPullRequestsByLocalCommitOrder(pullRequests []*github.PullRequest, localCommits []git.Commit) []*github.PullRequest {
	pullRequestMap := map[string]*github.PullRequest{}
	for _, pullRequest := range pullRequests {
		pullRequestMap[pullRequest.Commit.CommitID] = pullRequest
	}

	var sortedPullRequests []*github.PullRequest
	for _, commit := range localCommits {
		if !commit.WIP && pullRequestMap[commit.CommitID] != nil {
			sortedPullRequests = append(sortedPullRequests, pullRequestMap[commit.CommitID])
		}
	}
	return sortedPullRequests
}

func (sd *stackediff) fetchAndGetGitHubInfo(ctx context.Context) *github.GitHubInfo {
	if sd.config.Repo.ForceFetchTags {
		sd.gitcmd.MustGit("fetch --tags --force", nil)
	} else {
		sd.gitcmd.MustGit("fetch", nil)
	}
	rebaseCommand := fmt.Sprintf("rebase %s/%s --autostash",
		sd.config.Repo.GitHubRemote, sd.config.Repo.GitHubBranch)
	err := sd.gitcmd.Git(rebaseCommand, nil)
	if err != nil {
		return nil
	}
	info := sd.github.GetInfo(ctx, sd.gitcmd)
	if git.BranchNameRegex(sd.config.User.BranchPrefix).FindString(info.LocalBranch) != "" {
		fmt.Printf("error: don't run spr in a remote pr branch\n")
		fmt.Printf(" this could lead to weird duplicate pull requests getting created\n")
		fmt.Printf(" in general there is no need to checkout remote branches used for prs\n")
		fmt.Printf(" instead use local branches and run spr update to sync your commit stack\n")
		fmt.Printf("  with your pull requests on github\n")
		fmt.Printf("branch name: %s\n", info.LocalBranch)
		return nil
	}

	return info
}

// syncCommitStackToGitHub gets all the local commits in the given branch
//
//	which are new (on top of remote branch) and creates a corresponding
//	branch on github for each commit.
func (sd *stackediff) syncCommitStackToGitHub(ctx context.Context,
	commits []git.Commit, info *github.GitHubInfo,
) bool {
	var output string
	sd.gitcmd.MustGit("status --porcelain --untracked-files=no", &output)
	if output != "" {
		err := sd.gitcmd.Git("stash", nil)
		if err != nil {
			return false
		}
		defer sd.gitcmd.MustGit("stash pop", nil)
	}

	commitUpdated := func(c git.Commit, info *github.GitHubInfo) bool {
		for _, pr := range info.PullRequests {
			if pr.Commit.CommitID == c.CommitID {
				return pr.Commit.CommitHash != c.CommitHash
			}
		}
		return true
	}

	var updatedCommits []git.Commit
	for _, commit := range commits {
		if commit.WIP {
			break
		}
		if commitUpdated(commit, info) {
			updatedCommits = append(updatedCommits, commit)
		}
	}

	var refNames []string
	for _, commit := range updatedCommits {
		branchName := git.BranchNameFromCommit(sd.config, commit)
		refNames = append(refNames,
			commit.CommitHash+":refs/heads/"+branchName)
	}

	if len(updatedCommits) > 0 {
		if sd.config.Repo.BranchPushIndividually {
			for _, refName := range refNames {
				pushCommand := fmt.Sprintf("push --force %s %s", sd.config.Repo.GitHubRemote, refName)
				sd.gitcmd.MustGit(pushCommand, nil)
			}
		} else {
			pushCommand := fmt.Sprintf("push --force --atomic %s ", sd.config.Repo.GitHubRemote)
			pushCommand += strings.Join(refNames, " ")
			sd.gitcmd.MustGit(pushCommand, nil)
		}
	}
	sd.profiletimer.Step("SyncCommitStack::PushBranches")
	return true
}

func check(err error) {
	if err != nil {
		if os.Getenv("SPR_DEBUG") == "1" {
			panic(err)
		}
		fmt.Printf("error: %s\n", err)
		os.Exit(1)
	}
}

func header(config *config.Config) string {
	if config.User.StatusBitsEmojis {
		return `
 ┌─ github checks pass
 │ ┌── pull request approved
 │ │ ┌─── no merge conflicts
 │ │ │ ┌──── stack check
 │ │ │ │
`
	} else {
		return `
 ┌─ github checks pass
 │┌── pull request approved
 ││┌─── no merge conflicts
 │││┌──── stack check
 ││││
`
	}
}
