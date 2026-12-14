package github

import "errors"

// ErrStacksUnavailable matches errors meaning the stacks API can't be used for
// this repository at all, as opposed to a request that failed.
var ErrStacksUnavailable = errors.New("github stacks are not available for this repository")

// Stack is a GitHub native stack of pull requests, ordered bottom first.
type Stack struct {
	Number  int
	BaseRef string

	// Open is false once every remaining member has merged or closed.
	Open bool

	Entries []StackEntry
}

// StackEntry is a single pull request's membership in a stack.
type StackEntry struct {
	Number  int
	State   string // "open" or "closed"
	Draft   bool
	Merged  bool
	HeadRef string
	HeadSHA string
}

// Live reports whether the entry is still an open, unmerged pull request.
// Merged and closed members stay in the stack, so they have to be ignored when
// comparing it against the local commit stack.
func (e StackEntry) Live() bool {
	return !e.Merged && e.State == "open"
}

// LiveNumbers returns the open, unmerged pull requests in stack order.
func (s *Stack) LiveNumbers() []int {
	var numbers []int
	for _, entry := range s.Entries {
		if entry.Live() {
			numbers = append(numbers, entry.Number)
		}
	}
	return numbers
}

// HasLive reports whether any member is still open and unmerged.
func (s *Stack) HasLive() bool {
	for _, entry := range s.Entries {
		if entry.Live() {
			return true
		}
	}
	return false
}

// Contains reports whether the pull request is a member, merged ones included.
func (s *Stack) Contains(number int) bool {
	for _, entry := range s.Entries {
		if entry.Number == number {
			return true
		}
	}
	return false
}

// Position returns the one based position of a pull request among the live
// members, or zero when it isn't one.
func (s *Stack) Position(number int) int {
	for i, n := range s.LiveNumbers() {
		if n == number {
			return i + 1
		}
	}
	return 0
}

const (
	MergeStatusPending  = "pending"
	MergeStatusMerged   = "merged"
	MergeStatusEnqueued = "enqueued"
	MergeStatusFailed   = "failed"
)

// MergeResult is the outcome of an asynchronous merge.
type MergeResult struct {
	Status  string
	Message string
	UUID    string
}

// Done reports whether the merge reached a terminal state. Enqueued is terminal
// but does not mean the pull requests have landed.
func (r *MergeResult) Done() bool {
	switch r.Status {
	case MergeStatusMerged, MergeStatusEnqueued, MergeStatusFailed:
		return true
	}
	return false
}

// Merged reports whether the pull requests actually landed.
func (r *MergeResult) Merged() bool {
	return r.Status == MergeStatusMerged
}
