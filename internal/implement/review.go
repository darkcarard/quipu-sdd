package implement

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// Review is what the user sees before approving a group.
type Review struct {
	Group    GroupView
	Worktree string   // absolute path
	Exclude  []string // paths in the worktree outside the group's changes (review reports)
	Base     string   // the commit the group started from; its changes are Base..worktree
	DiffStat string
	Diff     string // only when requested
	Next     string
}

// ReviewGroup describes the group awaiting review (or, if none, the open one).
func ReviewGroup(ctx context.Context, s *Session, withDiff bool) (Review, error) {
	if s.phase() != workflow.Implementing {
		return Review{}, s.phaseError()
	}
	g, err := s.target()
	if err != nil {
		return Review{}, err
	}
	if g == nil {
		return Review{}, errors.New("every group is approved: nothing to review")
	}
	if g.Status == workflow.GroupPending || g.BaseSHA == "" {
		return Review{}, fmt.Errorf("%s has not started yet", g.ID)
	}
	wt, err := s.worktree(ctx)
	if err != nil {
		return Review{}, err
	}
	out := Review{Group: s.view(g), Worktree: wt.Dir, Exclude: wt.Exclude, Base: g.BaseSHA}
	if out.DiffStat, err = wt.DiffStat(ctx, g.BaseSHA); err != nil {
		return out, err
	}
	if withDiff {
		if out.Diff, err = wt.Diff(ctx, g.BaseSHA); err != nil {
			return out, err
		}
	}
	switch g.Status {
	case workflow.GroupAwaitingReview:
		out.Next = fmt.Sprintf("`/sdd approve %s` to accept it, or `/sdd revise %s <what to change>`; for an expert review first: %s", g.ID, g.ID, feature.Skill("expert-review", g.ID))
	case workflow.GroupFailed:
		out.Next = fmt.Sprintf("%s failed verification: give the agent guidance with `/sdd revise %s <guidance>`", g.ID, g.ID)
	default:
		out.Next = fmt.Sprintf("%s is still in progress; it can be reviewed once the agent has verified it", g.ID)
	}
	return out, nil
}

func (s *Session) human() error {
	if s.Who.Agent != "" {
		return ErrHumanOnly
	}
	return nil
}

// Approved is the result of ApproveGroup.
type Approved struct {
	Group  string
	Last   bool   // every group is now approved
	Review string // the commit of the group's review report, if there was one
	Note   string // a problem committing the report (the approval still stands)
	Next   string
}

// ApproveGroup accepts the group awaiting review. Human-only.
func ApproveGroup(ctx context.Context, s *Session) (Approved, error) {
	if err := s.human(); err != nil {
		return Approved{}, err
	}
	f := s.F
	if s.phase() != workflow.Implementing {
		return Approved{}, s.phaseError()
	}
	g, err := s.target()
	if err != nil {
		return Approved{}, err
	}
	if g == nil || g.Status != workflow.GroupAwaitingReview {
		return Approved{}, errors.New("no group is awaiting review")
	}
	g.Status = workflow.GroupApproved
	s.run().Current = state.Cursor{}
	_ = s.record(journal.Event{Action: "group.approved", Status: journal.Info, IDs: []string{g.ID},
		Detail: fmt.Sprintf("%s approved by %s", short(g.CommitSHA), s.Who)})
	out := Approved{Group: g.ID}
	out.Review, out.Note = s.commitReview(ctx, g.ID)
	if s.active() == nil {
		out.Last = true
		s.setPhase(workflow.Implemented)
		_ = s.record(journal.Event{Action: "implement.done", Status: journal.Info, Detail: "every group approved"})
	}
	if err := s.save(); err != nil {
		return out, err
	}
	out.Next = f.Next()
	return out, nil
}

// commitReview commits the group's review report, if the reviewer wrote one,
// on the feature branch: one commit with only the report, outside the group's
// commit (which was squashed before the review). It returns the commit, or a
// note when it could not be made.
func (s *Session) commitReview(ctx context.Context, id string) (sha, note string) {
	wt, err := s.worktree(ctx)
	if err != nil {
		return "", "the review report was not committed: " + err.Error()
	}
	rel := s.reviewFile(id)
	if _, err := os.Stat(filepath.Join(wt.Dir, filepath.FromSlash(rel))); err != nil {
		return "", ""
	}
	msg := workspace.CommitMessage(fmt.Sprintf("sdd(%s): review %s", s.F.Name, id), workspace.Trailers{
		Feature: s.F.Name, Review: id, RunID: s.run().RunID,
	})
	sha, err = workspace.Git{Dir: wt.Dir}.CommitPaths(ctx, msg, rel)
	if err != nil {
		return "", fmt.Sprintf("the review report %s was not committed: %v", rel, err)
	}
	if sha != "" {
		s.run().CheckpointSHA = sha
		_ = s.record(journal.Event{Action: "review.committed", Status: journal.Info, IDs: []string{id}, Detail: short(sha) + " " + rel})
	}
	return sha, ""
}

// ReviseGroup sends the group under review (or a failed group) back to the
// agent with the user's feedback, resetting its fix attempts. Human-only.
func ReviseGroup(ctx context.Context, s *Session, feedback string) (GroupView, error) {
	if err := s.human(); err != nil {
		return GroupView{}, err
	}
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return GroupView{}, errors.New("feedback is required: say what the agent should change")
	}
	switch s.phase() {
	case workflow.Implementing:
	case workflow.Implemented, workflow.Validated:
		return GroupView{}, s.tooLateToRevise()
	default:
		return GroupView{}, s.phaseError()
	}
	g, err := s.target()
	if err != nil {
		return GroupView{}, err
	}
	if g == nil || (g.Status != workflow.GroupAwaitingReview && g.Status != workflow.GroupFailed) {
		return GroupView{}, errors.New("no group is awaiting review or failed")
	}
	g.Status, g.Feedback, g.Attempts = workflow.GroupInProgress, feedback, 0
	g.Revisions++
	s.run().Current = state.Cursor{Group: g.ID}
	_ = s.record(journal.Event{Action: "group.revise", Status: journal.Info, IDs: []string{g.ID}, Detail: feedback})
	return s.view(g), s.save()
}

// tooLateToRevise explains why a feature whose groups are all approved cannot
// be revised, and what to do instead.
func (s *Session) tooLateToRevise() error {
	f := s.F
	if c := s.Change; c != nil {
		return fmt.Errorf("%w: %s %s cannot be revised: its work is approved (next: %s)", ErrNotImplementing, c.Kind, c.ID, f.Next())
	}
	state := "every group is approved"
	if f.Merged() {
		state = "it is merged"
	} else if s.phase() == workflow.Validated {
		state = "it is validated"
	}
	msg := fmt.Sprintf("%s cannot be revised: %s, and a group can only be revised before its approval.", f.Name, state)
	if f.Merged() {
		msg += fmt.Sprintf(" To change it, use %s: a fix if the code does not meet an approved acceptance criterion (`sdd fix new %s <AC-###> --title \"<defect>\"`),"+
			" an amendment for a small change of behavior (`sdd amend %s --title \"<change>\"`), or a new feature with `depends_on: [%s]`."+
			" To correct the wording of its specs or plan, edit them and approve the erratum (same IDs).", feature.Skill("change", f.Name), f.Name, f.Name, f.Name)
		return fmt.Errorf("%w: %s", ErrNotImplementing, msg)
	}
	msg += fmt.Sprintf(" Next for it: %s.", f.Next())
	return fmt.Errorf("%w: %s", ErrNotImplementing, msg+" For new or changed behavior, start a new feature with `sdd spec new <feature>`")
}

// Resumed is the result of Resume.
type Resumed struct {
	Reconciled []string // interrupted actions closed
	Recreated  bool
	Discarded  []string // uncommitted files thrown away
	Kept       []string // uncommitted files kept for the agent
	Warnings   []string
	Next       string
}

// Resume repairs the implementation after an interruption: it closes
// journal actions that never finished, recreates a missing worktree and either
// keeps the interrupted task's uncommitted changes (the default; task_next
// hands them to the agent) or discards them back to the last checkpoint.
func Resume(ctx context.Context, s *Session, discard bool) (Resumed, error) {
	f := s.F
	var out Resumed
	events, err := journal.Read(f.Layout.JournalFile(f.Name))
	if err != nil {
		return out, err
	}
	if open := journal.Interrupted(events); len(open) > 0 {
		jr, err := f.Journal()
		if err != nil {
			return out, err
		}
		for _, ev := range open {
			if _, err := jr.End(ev, journal.Failed, journal.Event{Actor: s.Who.Actor(), Via: s.Who.Via, Detail: "interrupted; closed by sdd resume"}); err != nil {
				return out, err
			}
			out.Reconciled = append(out.Reconciled, fmt.Sprintf("#%d %s", ev.Seq, ev.Action))
		}
		_ = f.RenderLog()
	}
	if s.phase() != workflow.Implementing {
		out.Next = f.Next()
		return out, nil
	}
	existed := workspace.Open(s.worktreeDir(), workspace.Branch(s.name())).Exists()
	wt, err := s.worktree(ctx)
	if err != nil {
		return out, err
	}
	out.Recreated = !existed
	if head, err := wt.Head(ctx); err == nil && s.run().CheckpointSHA != "" && head != s.run().CheckpointSHA {
		out.Warnings = append(out.Warnings, fmt.Sprintf("the worktree HEAD (%s) is not the last checkpoint (%s): commits were made outside sdd", short(head), short(s.run().CheckpointSHA)))
	}
	dirty, err := wt.Changed(ctx)
	if err != nil {
		return out, err
	}
	if len(dirty) > 0 {
		if discard {
			target := s.run().CheckpointSHA
			if target == "" {
				if g := s.active(); g != nil {
					target = g.BaseSHA
				}
			}
			if target == "" {
				return out, errors.New("no checkpoint to reset to")
			}
			if err := wt.Reset(ctx, target); err != nil {
				return out, err
			}
			out.Discarded = dirty
		} else {
			out.Kept = dirty
		}
	}
	_ = s.record(journal.Event{Action: "implement.resume", Status: journal.Info,
		Detail: fmt.Sprintf("reconciled %d, discarded %d, kept %d", len(out.Reconciled), len(out.Discarded), len(out.Kept))})
	if err := s.save(); err != nil {
		return out, err
	}
	out.Next = f.Next()
	return out, nil
}

// Clean removes the feature's worktree; the branch and its commits are kept.
// Uncommitted changes block it unless force is set.
func Clean(ctx context.Context, s *Session, force bool) (string, error) {
	f := s.F
	if s.Change == nil && f.OnBranch() {
		return "", fmt.Errorf("%s lives in its worktree until it is merged (its specs and records are there): it cannot be removed. To repair it use `/sdd resume %s`; to abandon the feature, remove the worktree and the branch with git", f.Name, f.Name)
	}
	wt := workspace.Open(s.worktreeDir(), workspace.Branch(s.name()))
	if !wt.Exists() {
		_, _ = workspace.Git{Dir: f.Layout.Root}.Run(ctx, "worktree", "prune")
		return fmt.Sprintf("there is no worktree at %s: nothing to remove", s.worktreeDir()), nil
	}
	if !force {
		dirty, err := wt.Changed(ctx)
		if err != nil {
			return "", err
		}
		if len(dirty) > 0 {
			return "", fmt.Errorf("the worktree has uncommitted changes (%s): commit them through the workflow or use --force", strings.Join(dirty, ", "))
		}
	}
	if err := workspace.Remove(ctx, f.Layout.Root, wt.Dir, force); err != nil {
		return "", err
	}
	_ = s.record(journal.Event{Action: "worktree.clean", Status: journal.Info, Detail: "removed " + s.run().Worktree})
	return fmt.Sprintf("removed %s; branch %s is kept", s.run().Worktree, wt.Branch), nil
}
