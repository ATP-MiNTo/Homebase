package update

import "testing"

func TestDecide(t *testing.T) {
	on := State{Clean: true, Branch: "main", Target: "main", Head: "a"}
	with := func(f func(*State)) State { s := on; f(&s); return s }
	cases := []struct {
		name string
		in   State
		want Outcome
	}{
		{"offline", with(func(s *State) { s.Fetch = FetchOffline }), SkipOffline},
		{"no access", with(func(s *State) { s.Fetch = FetchNoAccess }), SkipNoAccess},
		{"blocked", with(func(s *State) { s.Fetch = FetchBlocked; s.Clean = false }), SkipBlocked},
		{"fetch failed", with(func(s *State) { s.Fetch = FetchFailed; s.Behind = 1 }), SkipFetchFailed},
		{"dirty", with(func(s *State) { s.Clean = false; s.Behind = 2 }), SkipLocal},
		{"dirty rollback", with(func(s *State) { s.Clean = false; s.Branch = ""; s.RollbackCommit = "a" }), SkipLocal},
		{"rollback", with(func(s *State) { s.Branch = ""; s.RollbackCommit = "a" }), ReturnToBranch},
		{"detached elsewhere", with(func(s *State) { s.Branch = ""; s.RollbackCommit = "b" }), SkipOtherBranch},
		{"detached no rollback", with(func(s *State) { s.Branch = "" }), SkipOtherBranch},
		{"other branch", with(func(s *State) { s.Branch = "dev" }), SkipOtherBranch},
		{"up to date", on, UpToDate},
		{"ahead only", with(func(s *State) { s.Ahead = 1 }), UpToDate},
		{"diverged", with(func(s *State) { s.Ahead = 1; s.Behind = 1 }), SkipDiverged},
		{"behind", with(func(s *State) { s.Behind = 3 }), FastForward},
	}
	for _, c := range cases {
		if got := Decide(c.in); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestOutcomeText(t *testing.T) {
	all := []Outcome{UpToDate, FastForward, ReturnToBranch, SkipOffline, SkipNoAccess, SkipBlocked, SkipFetchFailed, SkipLocal, SkipOtherBranch, SkipDiverged}
	skips := 0
	for _, o := range all {
		if o.Reason() == "" {
			t.Errorf("%s has no reason", o)
		}
		if o.Skipped() {
			skips++
		}
	}
	if skips != 7 || Outcome("x").Reason() != "" || Outcome("x").Skipped() {
		t.Fatal("skip set")
	}
}
