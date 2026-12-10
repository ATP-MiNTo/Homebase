// Package update decides what to do with an app's clone before a start (TECH_SPEC 7.2). It is pure.
package update

// FetchResult is how `git fetch` ended.
type FetchResult int

// Fetch results.
const (
	FetchOK FetchResult = iota
	FetchOffline
	FetchNoAccess
	FetchBlocked // HomeBase's own hardening refused the remote (an SSH origin in a repository with an unlisted config key)
	FetchFailed  // git failed for a reason that is not the network and not access
)

// State is the git state read after the fetch.
type State struct {
	Fetch          FetchResult
	Clean          bool
	Branch         string // current branch, "" when detached
	Target         string // branch named in homebase.json
	Head           string // HEAD commit
	RollbackCommit string // commit checked out by "Run last working version", or ""
	Ahead, Behind  int    // HEAD...origin/<Target>
}

// Outcome is the decision. Reason is set for skips and is also the stored update outcome.
type Outcome string

// Outcomes. The skip values double as the reasons shown on the app card.
const (
	UpToDate        Outcome = "up_to_date"
	FastForward     Outcome = "fast_forward"
	ReturnToBranch  Outcome = "return_to_branch"
	SkipOffline     Outcome = "skip_offline"
	SkipNoAccess    Outcome = "skip_no_access"
	SkipBlocked     Outcome = "skip_blocked"
	SkipFetchFailed Outcome = "skip_fetch_failed"
	SkipLocal       Outcome = "skip_local_changes"
	SkipOtherBranch Outcome = "skip_other_branch"
	SkipDiverged    Outcome = "skip_diverged"
)

// Skipped reports whether o leaves the clone as it is.
func (o Outcome) Skipped() bool {
	switch o {
	case SkipOffline, SkipNoAccess, SkipBlocked, SkipFetchFailed, SkipLocal, SkipOtherBranch, SkipDiverged:
		return true
	}
	return false
}

// Reason is the sentence shown for a skip.
func (o Outcome) Reason() string {
	switch o {
	case SkipOffline:
		return "Update skipped: the origin could not be reached."
	case SkipNoAccess:
		return "Update skipped: no access to the origin."
	case SkipBlocked:
		return "Update skipped: the repository's git config blocks fetching its SSH remote; use an https remote."
	case SkipFetchFailed:
		return "Update skipped: git fetch failed; the HomeBase log has git's message."
	case SkipLocal:
		return "Update skipped: the folder has local changes."
	case SkipOtherBranch:
		return "Update skipped: the folder is not on the app's branch."
	case SkipDiverged:
		return "Update skipped: the folder has commits that are not on the origin."
	case UpToDate:
		return "Up to date."
	case FastForward:
		return "Updated."
	case ReturnToBranch:
		return "Returned to the branch."
	}
	return ""
}

// Decide picks the outcome for s. After ReturnToBranch the caller checks out the branch, reads
// the state again and calls Decide once more for the fast-forward.
func Decide(s State) Outcome {
	switch s.Fetch {
	case FetchOffline:
		return SkipOffline
	case FetchNoAccess:
		return SkipNoAccess
	case FetchBlocked:
		return SkipBlocked
	case FetchFailed:
		return SkipFetchFailed
	}
	if !s.Clean {
		return SkipLocal
	}
	if s.Branch == "" && s.RollbackCommit != "" && s.Head == s.RollbackCommit {
		return ReturnToBranch
	}
	if s.Branch != s.Target {
		return SkipOtherBranch
	}
	switch {
	case s.Behind == 0:
		return UpToDate
	case s.Ahead > 0:
		return SkipDiverged
	default:
		return FastForward
	}
}
