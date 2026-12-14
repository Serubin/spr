![logo](docs/git_spr_logo.png)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Build](https://github.com/ejoffe/spr/actions/workflows/ci.yml/badge.svg)](https://github.com/ejoffe/spr/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/release/ejoffe/spr.svg)](https://GitHub.com/ejoffe/spr/releases/)

**Each commit becomes a pull request. Stop juggling branches.**

`git spr` manages stacked pull requests on GitHub so you don't have to. Write commits on a single branch, and spr turns each one into its own pull request -- kept in sync, correctly ordered, and ready to merge.

![terminal cast](docs/git_spr_cast.gif)

## Why stacked PRs?

- **Small PRs get reviewed faster.** A 50-line change gets meaningful feedback; a 500-line change gets "looks good."
- **No more branch gymnastics.** Stop creating `feature-part-1`, `feature-part-2`, rebasing one onto the other, and resolving conflicts between them.
- **Ship incrementally.** Land the database migration today, the API tomorrow, the UI the day after -- each reviewed and merged independently.
- **Works with native GitHub.** No extra services, no custom merge bots. Just pull requests and branches, managed for you.

## Quick Start

Install via brew, nix, or [download a binary](https://github.com/ejoffe/spr/releases):

```shell
brew install ejoffe/tap/spr        # macOS/Linux
nix profile install github:ejoffe/spr   # Nix
```

Then use it like normal git -- just replace `git push` + manual PR creation with `git spr update`:

```shell
git commit -m "Add user authentication"
git commit -m "Add login page"
git commit -m "Add session management"

git spr update   # creates 3 pull requests, stacked in order
git spr status   # show status of your stack
git spr merge    # merge everything that's ready
```

That's it. Each commit is a PR. Amend a commit and run `git spr update` again to sync changes.

## Commands

| Command | Aliases | Description |
|---------|---------|-------------|
| `git spr update`  | `u`, `up` | Create and update pull requests for commits in the stack |
| `git spr status`  | `s`, `st` | Show status of open pull requests |
| `git spr merge`   |           | Merge all mergeable pull requests |
| `git spr amend`   | `a`       | Amend a commit in the stack |
| `git spr edit`    | `e`       | Edit a commit in the stack (interactive rebase) |
| `git spr sync`    |           | Synchronize local stack with remote |
| `git spr check`   |           | Run pre-merge checks (configured by `mergeCheck`) |
| `git spr version` |           | Show version info |

**Global flags:** `--detail` (show status bit headers), `--verbose` (log git commands and GitHub API calls), `--debug`, `--profile`

## Installation

### Brew
```shell
brew tap ejoffe/homebrew-tap
brew install ejoffe/tap/spr
```

### Nix
```shell
nix profile install github:ejoffe/spr
```
Or run without installing:
```shell
nix run github:ejoffe/spr
```

### Apt
```shell
echo "deb [trusted=yes] https://apt.fury.io/inigolabs/ /" | sudo tee /etc/apt/sources.list.d/inigolabs.list
sudo apt update
sudo apt install spr
```

### Binary
Download pre-compiled binaries from the [releases page](https://github.com/ejoffe/spr/releases).

### From source
```shell
make bin   # requires goreleaser; binaries output to dist/
```

## Usage Guide

### Workflow

Commit your changes to a branch as you normally do. Every commit becomes a pull request.

```shell
git add feature_1.go
git commit -m "Feature 1"
git add feature_2.go
git commit -m "Feature 2"
git add feature_3.go
git commit -m "Feature 3"

git spr update
```

The commit subject becomes the PR title; the commit body becomes the PR description. There's no need to create branches or call `git push` -- `git spr update` handles everything.

**Work in progress:** Prefix a commit message with **WIP** to skip PR creation for that commit. Remove the prefix when you're ready.

### Updating pull requests

Run `git spr update` to sync your entire stack. New commits get new PRs; amended commits update existing PRs automatically.

```shell
> git spr update
[⌛❌✅❌] 60: Feature 3
[✅✅✅✅] 59: Feature 2
[✅✅✅✅] 58: Feature 1
```

| Flag | Alias | Description |
|------|-------|-------------|
| `--count`     | `-c` | Update a specific number of PRs from the bottom of the stack |
| `--reviewer`  | `-r` | Add reviewers to newly created pull requests |
| `--no-rebase` | `--nr` | Disable rebasing (also supports `SPR_NOREBASE` env var) |
| `--stack`     |      | Register the pull requests as a GitHub stack for this run |
| `--no-stack`  | `--ns` | Don't register the pull requests as a GitHub stack for this run |

### Amending commits

Stage your changes, then use `git spr amend` to pick which commit to amend:

```shell
> git add feature_2.go
> git spr amend
 3 : 5cba235d : Feature 3
 2 : 4dc2c5b2 : Feature 2
 1 : 9d1b8193 : Feature 1
Commit to amend [1-3]: 2
```

Use `--update` (`-u`) to automatically run `git spr update` after amending.

### Editing commits

Use `git spr edit` to start an interactive rebase session on a specific commit:

```shell
> git spr edit
 3 : 5cba235d : Feature 3
 2 : 4dc2c5b2 : Feature 2
 1 : 9d1b8193 : Feature 1
Commit to edit [1-3]: 2
```

Finish with `git spr edit --done` (add `-u` to also update). Cancel with `git spr edit --abort`.

### Syncing

Use `git spr sync` to pull remote changes into your local stack. Useful after PRs have been merged or updated on GitHub.

### GitHub native stacks

GitHub shipped [stacked pull requests](https://docs.github.com/en/pull-requests/how-tos/stacked-pull-requests)
in public preview in July 2026. With `githubStack: true` in `.spr.yml`,
`git spr update` registers your pull requests as a native stack, so GitHub shows
the stack map in the merge box, the layer numbers on each pull request, and the
**Merge stack** button. spr then leaves its own **Stack** list out of the pull
request descriptions, since GitHub's stack map shows the same thing. It's off
by default while the feature is in preview.

Nothing about the local workflow changes -- it's still one commit per pull
request. spr keeps its own branches and calls GitHub's stacks API directly, so
there's no dependency on the `gh` CLI or its `gh stack` extension. Others can
still run `gh stack checkout <number>` to pull your stack down.

`git spr status` shows the stack it belongs to:

```
stack #7 → main (3 pull requests)
[✅✅✅✅] 60: Feature 3
[✅✅✅✅] 59: Feature 2
[✅✅✅✅] 58: Feature 1
```

To try it for a single run without changing the config, pass `--stack` to
`git spr update` or `git spr merge`; `--no-stack` does the opposite. If the API isn't
available -- GitHub Enterprise Server, or a repository without the preview -- spr
warns once per run and otherwise works as it does without stacks. The pull
request description is written before spr knows whether a stack can form, so
it still has no **Stack** list and its footer still mentions **Merge stack**;
turn `githubStack` off for that repository to get the list back.

**A stack is rebuilt, not edited, when you reorder or drop a commit.** GitHub
rejects base branch changes on a stacked pull request, so spr takes the stack
apart before rewriting the chain and puts it back afterwards. That mints a new
stack number, which reviewers can see. Adding a commit on top, or amending one,
leaves the number alone. If the stack can't be taken apart, spr stops before
changing any pull request; run `git spr update` again to retry.

Commits marked **WIP** stop the stack there: spr doesn't update pull requests
from a WIP commit up, so it won't include them. After a reorder it only puts
their base branches back.

### Merging

Use `git spr merge` instead of the GitHub UI to merge in the correct order:

```shell
> git spr merge
MERGED #58 Feature 1
MERGED #59 Feature 2
MERGED #60 Feature 3
[✅❌✅✅] 61: Feature 4
```

With native stacks enabled, spr hands the whole merge to GitHub: every pull
request up to the top mergeable one lands as a single all-or-nothing operation,
and each one shows as **Merged** rather than closed. GitHub then re-targets and
rebases whatever is left of the stack.

Use `--count N` to merge only the bottom N pull requests.

If the pull requests aren't registered as a stack -- the default, a merge
queue, or an unsupported host -- spr falls back to its original behavior:
it finds the top mergeable PR, retargets it to the base branch so that one merge
carries every commit below it, merges it, and closes the intermediate PRs. That
avoids redundant CI runs, but the lower PRs show as **Closed**, not merged. If
the pull requests are in a GitHub stack, spr takes the whole stack apart first,
since GitHub won't retarget a stacked pull request; the next `git spr update`
stacks whatever is left under a new number.

Turning `githubStack` off doesn't unstack pull requests that are already
stacked, and GitHub then refuses spr's base changes. Run once with `--stack`
to let spr take the stack apart.

Two things worth knowing about the native merge:

- **Ctrl-C doesn't cancel it.** The merge runs on GitHub; interrupting spr only
  stops it from waiting. Re-run `git spr status` to see where it landed.
- A merge queue reports the stack as *queued*, not merged. spr says so rather
  than claiming the code has landed.

### Merge status bits

Each PR shows four status bits:

```
[✅❌✅✅] 61: Feature 4
 │  │  │  └─ stack: all PRs below are ready
 │  │  └──── conflicts: no merge conflicts
 │  └─────── approval: PR is approved
 └────────── checks: CI checks pass
```

| Bit | ⌛ | ❌ | ✅ | ➖ |
|-----|---|---|---|---|
| Checks   | pending | failed       | pass       | not required |
| Approval | --      | not approved | approved   | not required |
| Conflicts| --      | has conflicts| no conflicts| --          |
| Stack    | --      | blocked below| all clear  | --           |

Configure check and approval requirements with `requireChecks`, `requiredChecks`, and `requireApproval` in `.spr.yml`. When `requiredChecks` lists specific check names, only those checks are evaluated -- all others are ignored. This is useful when optional checks (e.g. linters, deploy previews) would otherwise cause the status to show as failed.

### Starting a new stack

Create a new branch from the latest pushed state:

```shell
git checkout -b new_stack @{push}
```

## Configuration

Configuration is created automatically on first run. Repository config lives in `.spr.yml` at the repo root; user config lives in `~/.spr.yml`.

<details>
<summary><strong>Repository configuration</strong> (.spr.yml)</summary>

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `githubStack` | bool | `false` | Register the pull requests as a GitHub native stack, so the stack appears in the GitHub UI and can be merged there |
| `requireChecks` | bool | `true` | Require checks to pass in order to merge |
| `requiredChecks` | list | | List of check names that must pass. When set, only these checks are evaluated; all others are ignored |
| `requireApproval` | bool | `true` | Require PR approval in order to merge |
| `githubRepoOwner` | str | | GitHub owner (auto-detected from git remote) |
| `githubRepoName` | str | | GitHub repository name (auto-detected from git remote) |
| `githubRemote` | str | `origin` | Git remote name to use |
| `githubBranch` | str | `main` | Target branch for pull requests |
| `githubHost` | str | `github.com` | GitHub host (update for GitHub Enterprise) |
| `mergeMethod` | str | `rebase` | Merge method: `rebase`, `squash`, or `merge` |
| `mergeQueue` | bool | `false` | Use GitHub merge queue |
| `prTemplateType` | str | `stack` | PR template: `stack`, `basic`, `why_what`, or `custom` |
| `prTemplatePath` | str | | Path to custom PR template file (auto-sets type to `custom`) |
| `prTemplateInsertStart` | str | | Marker in custom template for commit body insertion start |
| `prTemplateInsertEnd` | str | | Marker in custom template for commit body insertion end |
| `mergeCheck` | str | | Command to run with `git spr check` before merging |
| `forceFetchTags` | bool | `false` | Fetch tags during `git spr update` |
| `showPrTitlesInStack` | bool | `false` | Show PR titles in stack description within PR body |
| `branchPushIndividually` | bool | `false` | Push branches one at a time instead of atomically |
| `defaultReviewers` | list | | Reviewers to add to every new pull request |

Example `.spr.yml`:

```yaml
requireChecks: true
requiredChecks:
  - "ci/test"
  - "ci/build"
requireApproval: true
mergeMethod: squash
defaultReviewers:
  - teammate
```

</details>

<details>
<summary><strong>User configuration</strong> (~/.spr.yml)</summary>

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `showPRLink` | bool | `true` | Show full pull request URL |
| `shortPRLink` | bool | `false` | Show clickable `PR-<number>` instead of full URL |
| `showCommitID` | bool | `false` | Show first 8 characters of commit hash |
| `logGitCommands` | bool | `false` | Log git commands to stdout |
| `logGitHubCalls` | bool | `false` | Log GitHub API calls to stdout |
| `statusBitsHeader` | bool | `true` | Show status bit type headers |
| `statusBitsEmojis` | bool | `true` | Use emoji status bits |
| `createDraftPRs` | bool | `false` | Create new PRs as drafts |
| `preserveTitleAndBody` | bool | `false` | Don't overwrite PR title and body on update |
| `noRebase` | bool | `false` | Skip rebasing on `git spr update` |
| `deleteMergedBranches` | bool | `false` | Delete branches after PRs are merged |
| `branchPrefix` | str | `spr` | Prefix for spr-managed branch names |

</details>

## How it compares

spr is similar to [Graphite](https://graphite.dev), [ghstack](https://github.com/ezyang/ghstack), and [Gerrit](https://www.gerritcodereview.com/)'s stacked review model -- but works purely with GitHub's native pull requests. No extra service, no custom merge bot, no lock-in.

## Contributing

Found a bug? [Open an issue.](https://github.com/ejoffe/spr/issues) Pull requests are welcome.

If you find spr useful, a star helps others discover it.

## License

[MIT License](LICENSE)
