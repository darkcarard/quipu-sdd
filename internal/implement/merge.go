package implement

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// Merged is the result of Merge.
type Merged struct {
	Branch  string // sdd/<feature>
	Into    string // the branch of the project checkout
	SHA     string // its HEAD after the merge
	FF      bool
	Already bool   // the branch had been merged outside sdd: only recorded
	Removed bool   // the worktree was removed
	Warning string // why the worktree was kept, if it was
	Next    string
}

// Merge merges a validated feature's branch into the branch checked out in the
// project (not the worktree, wherever the command runs from): a fast-forward
// when possible, otherwise a merge commit; a conflicting merge is aborted.
// A branch already merged outside sdd (even if since deleted) is only
// recorded. Then it removes the worktree (the branch is kept). Human-only.
func Merge(ctx context.Context, s *Session) (Merged, error) {
	if err := s.human(); err != nil {
		return Merged{}, err
	}
	f := s.F
	out := Merged{Branch: workspace.Branch(s.name())}
	if s.run().Merged != nil {
		return out, fmt.Errorf("%s was already merged into %s (%s)", f.Name, s.run().Merged.Into, short(s.run().Merged.SHA))
	}
	if s.phase() != workflow.Validated {
		return out, fmt.Errorf("%s is in phase %s: only a validated feature can be merged (next: %s)", f.Name, s.phase(), f.Next())
	}
	repo := workspace.Git{Dir: f.Layout.Root}
	into, err := repo.CurrentBranch(ctx)
	if err != nil {
		return out, err
	}
	out.Into = into
	// target is the validated work: the branch head, or, once the branch is
	// gone, the validated commit (the last group commit for older states).
	target := s.run().ValidatedSHA
	if target == "" && len(s.run().Groups) > 0 {
		target = s.run().Groups[len(s.run().Groups)-1].CommitSHA
	}
	head, berr := repo.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+out.Branch)
	if berr == nil {
		if v := s.run().ValidatedSHA; v != "" && v != head {
			return out, fmt.Errorf("%s moved since it was validated (%s, now %s): run `/sdd validate %s` again", out.Branch, short(v), short(head), f.Name)
		}
		target = head
	}
	if target == "" {
		return out, fmt.Errorf("branch %s not found", out.Branch)
	}
	_, aerr := repo.Run(ctx, "merge-base", "--is-ancestor", target, "HEAD")
	out.Already = aerr == nil
	if berr != nil && !out.Already {
		return out, fmt.Errorf("branch %s not found, and its validated commit %s is not in %s: check out the branch it was merged into, or restore the branch with `git branch %s %s`", out.Branch, short(target), into, out.Branch, short(target))
	}
	wt := workspace.Open(s.worktreeDir(), out.Branch)
	wt.Exclude = s.exclude()
	if !wt.Exists() {
		_, _ = repo.Run(ctx, "worktree", "prune") // forget a worktree whose directory is gone
	} else {
		dirty, err := wt.Changed(ctx)
		if err != nil {
			return out, err
		}
		if len(dirty) > 0 {
			return out, fmt.Errorf("the worktree has uncommitted changes (%s): they are not part of the validated branch; remove them or use `/sdd clean %s --force`", strings.Join(dirty, ", "), f.Name)
		}
	}

	if !out.Already && s.Change == nil && f.OnBranch() {
		// The specs and records travel with the branch: commit their last
		// state there, so the merge brings them into the project.
		if err := s.save(); err != nil {
			return out, err
		}
		if _, note := s.CommitRecords(ctx, fmt.Sprintf("sdd(%s): records before the merge", f.Name)); note != "" {
			return out, fmt.Errorf("could not commit the records on %s before merging: %s", out.Branch, note)
		}
	}
	if !out.Already {
		msg := fmt.Sprintf("Merge %s: %s", out.Branch, f.Title())
		if out.FF, err = repo.Merge(ctx, out.Branch, msg); err != nil {
			return out, fmt.Errorf("could not merge %s into %s, nothing was changed: %w\nResolve it by hand (e.g. `git -C %s merge %s`), then run `/sdd merge %s` again to record it", out.Branch, into, err, f.Layout.Root, out.Branch, f.Name)
		}
	}
	if out.SHA, err = repo.Run(ctx, "rev-parse", "HEAD"); err != nil {
		return out, err
	}
	how := "merge commit"
	switch {
	case out.Already:
		how = "merged outside sdd; recorded"
	case out.FF:
		how = "fast-forward"
	}
	s.run().Merged = &state.Merge{Into: into, SHA: out.SHA, FF: out.FF, Outside: out.Already, By: s.Who.Actor(), At: s.Now}
	action := "feature.merge"
	if c := s.Change; c != nil {
		c.Phase, action = workflow.ChangeMerged, "change.merge"
		if c.Kind == state.Amendment {
			// The amendment's groups are now part of the feature's implementation.
			f.State.Groups = append(f.State.Groups, c.Groups...)
		}
	}
	_ = f.Record(journal.Event{Actor: s.Who.Actor(), Via: s.Who.Via, RunID: s.run().RunID, Phase: string(f.Phase), Action: action,
		Status: journal.Info, Detail: fmt.Sprintf("%s merged into %s at %s (%s)", out.Branch, into, short(out.SHA), how)})

	if wt.Exists() {
		if err := workspace.Remove(ctx, f.Layout.Root, wt.Dir, false); err != nil {
			out.Warning = fmt.Sprintf("the worktree was kept: %v", err)
		} else {
			out.Removed = true
			_ = f.Record(journal.Event{Actor: s.Who.Actor(), Via: s.Who.Via, RunID: s.run().RunID, Phase: string(f.Phase), Action: "worktree.clean",
				Status: journal.Info, Detail: "removed " + s.run().Worktree})
		}
	}
	if err := s.save(); err != nil {
		return out, err
	}
	out.Next = f.Next()
	return out, nil
}
