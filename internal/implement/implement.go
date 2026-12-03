// Package implement runs Phase 3: it hands plan tasks to the agent one at a
// time, verifies them with the technical spec's commands in the feature
// worktree, checkpoints finished tasks, squashes each verified group into one
// commit with SDD trailers and stops for the user's review
// (docs/WORKFLOW.md, Phase 3). Every step is saved in state.json and journaled.
package implement

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/config"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/plan"
	"github.com/darkcarard/quipu-sdd/internal/spec"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/verify"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// Session is one operation on a feature's implementation, run under the feature lock.
type Session struct {
	F      *feature.Feature
	Who    feature.Identity
	Now    time.Time
	Limits config.Limits
	// Profile reads a language profile (nil: .sdd/profiles/<language>.md).
	Profile func(language string) (string, error)
	// Group, when set, is the group the user named (`sdd approve G2`): the
	// review commands fail unless it is the group they would act on.
	Group string
	// Change, when set, is the fix or amendment the session works on instead
	// of the feature's own implementation: its run, worktree and branch.
	Change *state.Change
	// ChangePlan holds the groups of Change (for a fix, its single group);
	// nil means the feature's plan.
	ChangePlan *plan.Plan
}

// run is the implementation the session works on.
func (s *Session) run() *state.Run {
	if s.Change != nil {
		return &s.Change.Run
	}
	return &s.F.State.Run
}

// phase is the phase of the session's run.
func (s *Session) phase() workflow.Phase {
	if s.Change != nil {
		return s.Change.Phase
	}
	return s.F.Phase
}

func (s *Session) setPhase(p workflow.Phase) {
	if s.Change != nil {
		s.Change.Phase = p
		return
	}
	s.F.SetPhase(p)
}

// plan holds the groups of the session's run.
func (s *Session) plan() *plan.Plan {
	if s.ChangePlan != nil {
		return s.ChangePlan
	}
	return s.F.Plan
}

// name keys the run's worktree and branch: the feature, or <feature>-<change>.
func (s *Session) name() string {
	if s.Change != nil {
		return s.F.Name + "-" + s.Change.ID
	}
	return s.F.Name
}

// Errors for the operations a feature's phase does not allow.
var (
	ErrNotImplementing = errors.New("the feature is not being implemented")
	ErrHumanOnly       = feature.ErrHumanOnly
)

func (s *Session) phaseError() error {
	return fmt.Errorf("%w: it is in phase %s (next: %s)", ErrNotImplementing, s.phase(), s.F.Next())
}

func (s *Session) worktreeDir() string { return s.F.Layout.WorktreeDir(s.name()) }

// reviewsDir is where review reports live, relative to the worktree root. They
// stay out of the group's diff and commit; ApproveGroup commits the last one.
func (s *Session) reviewsDir() string {
	return path.Join(".sdd", "features", s.F.Name, path.Dir(GroupReviewFile))
}

// exclude lists what the run's commits, diffs and resets leave alone: the
// feature's records (state, journal, review reports) in its own worktree,
// which approvals and merges commit separately; only the review reports in
// a fix's or amendment's worktree.
func (s *Session) exclude() []string {
	if s.Change != nil {
		return []string{s.reviewsDir()}
	}
	return []string{path.Join(".sdd", "features", s.F.Name)}
}

// CommitRecords commits the feature's specs and records where it lives (see
// state.Layout.Home), with subject, and returns the commit or a note. On the
// feature's own branch it also moves the checkpoint, so that a later reset
// keeps the commit.
func (s *Session) CommitRecords(ctx context.Context, subject string) (sha, note string) {
	name := s.F.Name
	msg := workspace.CommitMessage(subject, workspace.Trailers{Feature: name})
	sha, err := workspace.Git{Dir: s.F.Layout.Home(name)}.CommitPaths(ctx, msg, "specs/"+name, ".sdd/features/"+name)
	switch {
	case errors.Is(err, workspace.ErrNotRepo):
		return "", "not a git repository: the specs and records were not committed"
	case err != nil:
		return "", fmt.Sprintf("the specs and records were not committed (%v): commit specs/%s and .sdd/features/%s yourself", err, name, name)
	}
	if sha != "" && s.Change == nil && s.F.OnBranch() {
		s.F.State.Run.CheckpointSHA = sha
	}
	return sha, ""
}

// reviewFile is the review report of group id, relative to the worktree root.
func (s *Session) reviewFile(id string) string {
	return path.Join(".sdd", "features", s.F.Name, fmt.Sprintf(GroupReviewFile, id))
}

// worktree returns the feature worktree, recreating it from its branch if the
// directory is gone.
func (s *Session) worktree(ctx context.Context) (*workspace.Worktree, error) {
	wt, created, err := workspace.Ensure(ctx, s.F.Layout.Root, s.worktreeDir(), s.name())
	if err != nil {
		return nil, err
	}
	wt.Exclude = s.exclude()
	if created && s.run().Worktree != "" {
		_ = s.record(journal.Event{Action: "worktree.repair", Status: journal.Info, Detail: "recreated " + s.run().Worktree + " from " + wt.Branch})
	}
	return wt, nil
}

func (s *Session) record(ev journal.Event) error {
	if ev.Actor == "" {
		ev.Actor = s.Who.Actor()
	}
	if ev.Via == "" {
		ev.Via = s.Who.Via
	}
	ev.RunID = s.run().RunID
	ev.Phase = string(workflow.Implementing)
	return s.F.Record(ev)
}

func (s *Session) save() error { return s.F.SaveState() }

// group returns the state and plan entry of a group.
func (s *Session) group(id string) (*state.GroupState, plan.Group) {
	pg, _ := s.plan().Group(id)
	for i := range s.run().Groups {
		if s.run().Groups[i].ID == id {
			return &s.run().Groups[i], pg
		}
	}
	return nil, pg
}

// syncGroups aligns the group and task states with the approved plan, keeping
// the progress of groups and tasks that still exist.
func (s *Session) syncGroups() {
	old := map[string]state.GroupState{}
	for _, g := range s.run().Groups {
		old[g.ID] = g
	}
	var groups []state.GroupState
	for _, pg := range s.plan().Groups {
		g, ok := old[pg.ID]
		if !ok {
			g = state.GroupState{ID: pg.ID, Status: workflow.GroupPending}
		}
		tasks := map[string]state.TaskState{}
		for _, t := range g.Tasks {
			tasks[t.ID] = t
		}
		g.Tasks = nil
		for _, pt := range pg.Tasks {
			t, ok := tasks[pt.ID]
			if !ok {
				t = state.TaskState{ID: pt.ID, Status: workflow.TaskPending}
			}
			g.Tasks = append(g.Tasks, t)
		}
		groups = append(groups, g)
	}
	s.run().Groups = groups
}

// target returns the active group for a review command, checking it against
// the group the user named.
func (s *Session) target() (*state.GroupState, error) {
	g := s.active()
	if s.Group == "" || (g != nil && strings.EqualFold(g.ID, s.Group)) {
		return g, nil
	}
	for _, o := range s.run().Groups {
		if strings.EqualFold(o.ID, s.Group) {
			cur := "every group is approved"
			if g != nil {
				cur = fmt.Sprintf("the current group is %s (%s)", g.ID, g.Status)
			}
			return nil, fmt.Errorf("%s is %s; %s", o.ID, o.Status, cur)
		}
	}
	return nil, fmt.Errorf("%s has no group %s", s.F.Name, s.Group)
}

// active returns the first group that is not approved, or nil when all are.
func (s *Session) active() *state.GroupState {
	for i := range s.run().Groups {
		if s.run().Groups[i].Status != workflow.GroupApproved {
			return &s.run().Groups[i]
		}
	}
	return nil
}

func newRunID(now time.Time) string {
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// Started is the result of Start.
type Started struct {
	Worktree string // relative to the project root
	Branch   string
	Created  bool
	RunID    string
	Group    *GroupView // the group to work on, if any
	Message  string
}

// Start begins (or continues) the implementation: it creates or repairs the
// worktree, aligns the group states with the approved plan and moves the
// feature to implementing. Only the first pending group is started, and only
// when no other group is open.
func Start(ctx context.Context, s *Session) (Started, error) {
	f := s.F
	switch s.phase() {
	case workflow.PlanApproved, workflow.ChangeApproved, workflow.Implementing:
	case workflow.Implemented:
		return Started{Message: "every group is approved; next: " + f.Next()}, nil
	default:
		return Started{}, s.phaseError()
	}
	wt, created, err := workspace.Ensure(ctx, f.Layout.Root, s.worktreeDir(), s.name())
	if err != nil {
		return Started{}, err
	}
	first := s.phase() == workflow.PlanApproved || s.phase() == workflow.ChangeApproved
	if first || s.run().RunID == "" {
		s.run().RunID = newRunID(s.Now)
	}
	s.run().Worktree = filepath.ToSlash(filepath.Join(".sdd", "worktrees", s.name()))
	s.run().Branch = wt.Branch
	s.syncGroups()
	s.setPhase(workflow.Implementing)
	if first {
		ev := journal.Event{Action: "implement.start", Status: journal.Info,
			Detail: fmt.Sprintf("worktree %s on branch %s", s.run().Worktree, wt.Branch)}
		if s.Change != nil {
			ev.Action, ev.IDs = "change.start", []string{s.Change.ID}
		} else {
			ev.Hashes = map[string]string{"plan": f.Files[workflow.Plan].Hash}
		}
		_ = s.record(ev)
	}
	out := Started{Worktree: s.run().Worktree, Branch: wt.Branch, Created: created, RunID: s.run().RunID}
	g, msg, err := s.openGroup(ctx, wt)
	if err != nil {
		return out, err
	}
	out.Message = msg
	if g != nil {
		v := s.view(g)
		out.Group = &v
	}
	return out, s.save()
}

// openGroup returns the group to work on, starting the next pending one when
// no other group is open; msg explains why there is none.
func (s *Session) openGroup(ctx context.Context, wt *workspace.Worktree) (*state.GroupState, string, error) {
	g := s.active()
	if g == nil {
		s.setPhase(workflow.Implemented)
		_ = s.record(journal.Event{Action: "implement.done", Status: journal.Info, Detail: "every group approved"})
		return nil, "every group is approved; next: " + s.F.Next(), nil
	}
	switch g.Status {
	case workflow.GroupAwaitingReview:
		return nil, fmt.Sprintf("%s awaits the user's review: stop and ask the user to run `/sdd review %s`", g.ID, g.ID), nil
	case workflow.GroupFailed:
		return nil, fmt.Sprintf("%s failed verification %d times: stop and ask the user to inspect it and run `/sdd revise %s <guidance>`",
			g.ID, g.Attempts, g.ID), nil
	case workflow.GroupPending:
		head, err := wt.Head(ctx)
		if err != nil {
			return nil, "", err
		}
		g.Status, g.BaseSHA = workflow.GroupInProgress, head
		s.run().Current = state.Cursor{Group: g.ID}
		_, pg := s.group(g.ID)
		_ = s.record(journal.Event{Action: "group.start", Status: journal.Info, IDs: []string{g.ID}, Detail: pg.Title})
	}
	return g, "", nil
}

// GroupView describes a group and its progress.
type GroupView struct {
	ID, Title, Layer, Goal string
	Status                 string
	Tasks                  []TaskView
	Commit                 string
	Attempts               int
	Revisions              int
	Feedback               string
	Verification           string
}

// TaskView describes a task and its progress.
type TaskView struct {
	ID, Title, Status string
	Covers            []string
	Files             []string
	Summary           string
	Undeclared        []string
	Checkpoint        string
}

func (s *Session) view(g *state.GroupState) GroupView {
	_, pg := s.group(g.ID)
	v := GroupView{ID: g.ID, Title: pg.Title, Layer: pg.Layer, Goal: pg.Goal, Status: string(g.Status),
		Commit: g.CommitSHA, Attempts: g.Attempts, Revisions: g.Revisions, Feedback: g.Feedback, Verification: g.Verification}
	for _, t := range g.Tasks {
		pt, _, _ := s.plan().Task(t.ID)
		v.Tasks = append(v.Tasks, TaskView{ID: t.ID, Title: pt.Title, Status: string(t.Status), Covers: pt.Covers,
			Files: pt.Files, Summary: t.Summary, Undeclared: t.Undeclared, Checkpoint: t.CheckpointSHA})
	}
	return v
}

// Progress returns the view of every group, for status displays.
func Progress(f *feature.Feature) []GroupView {
	if f.Plan == nil {
		return nil
	}
	s := &Session{F: f}
	var out []GroupView
	for i := range s.run().Groups {
		out = append(out, s.view(&s.run().Groups[i]))
	}
	return out
}

// ProgressOf returns the view of every group of the session's run (a
// change's, when the session has one).
func ProgressOf(s *Session) []GroupView {
	if s.plan() == nil {
		return nil
	}
	var out []GroupView
	for i := range s.run().Groups {
		out = append(out, s.view(&s.run().Groups[i]))
	}
	return out
}

// Kinds of Next results.
const (
	NextTask     = "task"     // implement Task
	NextRevision = "revision" // address the user's feedback, then call group_verify
	NextVerify   = "verify"   // every task is done: call group_verify
	NextStop     = "stop"     // the user must act (review, failed group, nothing left)
)

// Next is what the agent should do now.
type Next struct {
	Kind     string
	Group    *GroupView
	Task     *Brief
	Resumed  bool     // the task was already in progress (e.g. after an interruption)
	Dirty    []string // uncommitted files in the worktree
	DiffStat string   // for revisions: the group's changes so far
	Feedback string
	Message  string
	Worktree string // absolute path
}

// Brief is everything the agent needs to implement one task.
type Brief struct {
	ID, Title, Description string
	Files                  []string
	DoneWhen, Verify       string
	Covers                 []Covered
	Language               string
	ProfilePath            string
	Profile                string // empty when the agent already got it with an earlier task
	Commands               spec.Commands
}

// Covered is one spec ID a task covers, with its text and technical mapping.
type Covered struct {
	ID        string
	Parent    string   // the FR of an AC
	Text      string   // requirement statement or criterion
	Technical []string // components (FR/NFR) or test levels (AC)
}

// TaskNext returns the next step for the agent: the task in progress (after an
// interruption), the next pending task, the user's revision feedback, the
// group verification, or a reason to stop. Starting a task or the next group
// is recorded.
func TaskNext(ctx context.Context, s *Session) (Next, error) {
	if s.phase() != workflow.Implementing {
		return Next{}, s.phaseError()
	}
	wt, err := s.worktree(ctx)
	if err != nil {
		return Next{}, err
	}
	s.syncGroups()
	out := Next{Worktree: wt.Dir}
	g, msg, err := s.openGroup(ctx, wt)
	if err != nil {
		return out, err
	}
	if g == nil {
		out.Kind, out.Message = NextStop, msg
		return out, s.save()
	}
	v := s.view(g)
	out.Group = &v
	dirty, err := wt.Changed(ctx)
	if err != nil {
		return out, err
	}
	out.Dirty = dirty

	for i := range g.Tasks {
		t := &g.Tasks[i]
		switch t.Status {
		case workflow.TaskInProgress, workflow.TaskInterrupted, workflow.TaskFailed:
			t.Status = workflow.TaskInProgress
			out.Kind, out.Resumed = NextTask, true
		case workflow.TaskPending:
			t.Status = workflow.TaskInProgress
			out.Kind = NextTask
			_ = s.record(journal.Event{Action: "task.start", Status: journal.Info, IDs: []string{t.ID}})
		default:
			continue
		}
		s.run().Current = state.Cursor{Group: g.ID, Task: t.ID}
		// The language profile goes with the group's first task and with a
		// resumed task (a new session); other tasks get only its path.
		brief, err := s.brief(t.ID, i == 0 || out.Resumed)
		if err != nil {
			return out, err
		}
		out.Task = &brief
		out.Message = "implement this task in the worktree, then call task_done with a one-line summary"
		if out.Resumed {
			out.Message = "this task is already in progress: continue it, then call task_done with a one-line summary"
			if len(dirty) > 0 {
				out.Message = "this task was already in progress; the uncommitted changes listed are from that attempt: continue from them, then call task_done"
			}
		}
		return out, s.save()
	}

	s.run().Current = state.Cursor{Group: g.ID}
	if g.Feedback != "" {
		out.Kind, out.Feedback = NextRevision, g.Feedback
		out.DiffStat, _ = wt.DiffStat(ctx, g.BaseSHA)
		out.Message = "the user asked for changes to this group: address the feedback in the worktree, then call group_verify"
	} else {
		out.Kind = NextVerify
		out.Message = "every task of this group is done: call group_verify"
	}
	return out, s.save()
}

func (s *Session) brief(taskID string, withProfile bool) (Brief, error) {
	f := s.F
	pt, _, ok := s.plan().Task(taskID)
	if !ok {
		return Brief{}, fmt.Errorf("task %s is not in the plan", taskID)
	}
	b := Brief{ID: pt.ID, Title: pt.Title, Description: pt.Description, Files: pt.Files, DoneWhen: pt.DoneWhen, Verify: pt.Verify}
	for _, id := range pt.Covers {
		c := Covered{ID: id}
		if f.Functional != nil {
			if r, ok := f.Functional.Requirement(id); ok {
				c.Text = strings.TrimSpace(strings.TrimSpace(r.Title+". ") + " " + r.Text)
			} else if ac, ok := f.Functional.Criterion(id); ok {
				c.Text, c.Parent = ac.Text, ac.RequirementID
			}
		}
		if f.Technical != nil {
			if spec.KindOf(id) == spec.KindAC {
				c.Technical = f.Technical.TestLevels(id)
			} else {
				c.Technical = f.Technical.Components(id)
			}
		}
		b.Covers = append(b.Covers, c)
	}
	if f.Technical != nil {
		b.Commands = f.Technical.Commands
		if lang := f.Technical.Language; lang != "" {
			b.Language = lang
			b.ProfilePath = filepath.ToSlash(filepath.Join(".sdd", "profiles", lang+".md"))
			read := s.Profile
			if read == nil {
				read = func(l string) (string, error) {
					data, err := os.ReadFile(filepath.Join(f.Layout.ProfilesDir(), l+".md"))
					return string(data), err
				}
			}
			if p, err := read(lang); err == nil && withProfile {
				b.Profile = p
			}
		}
	}
	return b, nil
}

// current returns the in-progress group and task.
func (s *Session) current() (*state.GroupState, *state.TaskState, error) {
	g := s.active()
	if g == nil || g.Status != workflow.GroupInProgress {
		return g, nil, nil
	}
	for i := range g.Tasks {
		if g.Tasks[i].Status == workflow.TaskInProgress || g.Tasks[i].Status == workflow.TaskInterrupted {
			return g, &g.Tasks[i], nil
		}
	}
	return g, nil, nil
}

func (s *Session) verifyOptions() verify.Options {
	return verify.Options{Timeout: s.Limits.CommandTimeout, Tail: s.Limits.OutputTail}
}

func (s *Session) steps(names ...string) []verify.Step {
	c := s.F.Technical.Commands
	all := map[string]string{"build": c.Build, "lint": c.Lint, "test": c.Test, "integration": c.Integration}
	var out []verify.Step
	for _, n := range names {
		out = append(out, verify.Step{Name: n, Command: all[n]})
	}
	return out
}

// Done is the result of TaskDone.
type Done struct {
	Task       string
	Passed     bool
	Commit     string
	Undeclared []string
	NoChanges  bool
	Results    []verify.Result
	Next       string
}

// TaskDone verifies the task in progress with the build command. On success it
// makes a WIP checkpoint commit, marks the task done and reports changed files
// the plan did not declare for it. On failure the task stays in progress.
func TaskDone(ctx context.Context, s *Session, summary string) (Done, error) {
	f := s.F
	if s.phase() != workflow.Implementing {
		return Done{}, s.phaseError()
	}
	if f.Technical == nil {
		return Done{}, errors.New("technical.md is missing")
	}
	wt, err := s.worktree(ctx)
	if err != nil {
		return Done{}, err
	}
	g, t, err := s.current()
	if err != nil {
		return Done{}, err
	}
	if t == nil {
		return Done{}, errors.New("no task is in progress: call task_next first")
	}
	pt, _, _ := s.plan().Task(t.ID)
	out := Done{Task: t.ID}

	jr, err := f.Journal()
	if err != nil {
		return out, err
	}
	started, err := jr.Start(journal.Event{Actor: s.Who.Actor(), Via: s.Who.Via, RunID: s.run().RunID, Phase: string(workflow.Implementing),
		Action: "task.verify", IDs: []string{t.ID}})
	if err != nil {
		return out, err
	}
	results, ok := verify.Run(ctx, wt.Dir, s.verifyOptions(), s.steps("build")...)
	out.Results, out.Passed = results, ok
	if !ok {
		t.Attempts++
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: lastLine(results)})
		_ = f.RenderLog()
		out.Next = "fix the build in the worktree, then call task_done again"
		return out, s.save()
	}

	changed, err := wt.Changed(ctx)
	if err != nil {
		return out, err
	}
	out.NoChanges = len(changed) == 0
	for _, c := range changed {
		if len(pt.Files) > 0 && !slices.Contains(pt.Files, c) { // a fix's task declares no files
			out.Undeclared = append(out.Undeclared, c)
		}
	}
	sha, err := wt.Checkpoint(ctx, fmt.Sprintf("wip(%s): %s %s", f.Name, t.ID, pt.Title))
	if err != nil {
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
		return out, err
	}
	out.Commit = sha
	t.Status, t.CheckpointSHA, t.Summary, t.Undeclared = workflow.TaskDone, sha, strings.TrimSpace(summary), out.Undeclared
	s.run().CheckpointSHA = sha
	s.run().Current = state.Cursor{Group: g.ID}
	detail := "checkpoint " + short(sha)
	if len(out.Undeclared) > 0 {
		detail += "; undeclared files: " + strings.Join(out.Undeclared, ", ")
	}
	if _, err := jr.End(started, journal.Completed, journal.Event{IDs: append([]string{t.ID}, pt.Covers...), Detail: detail}); err != nil {
		return out, err
	}
	_ = f.RenderLog()
	out.Next = "call task_next"
	return out, s.save()
}

// Verified is the result of GroupVerify.
type Verified struct {
	Group    string
	Passed   bool
	Failed   bool // the group reached the fix-attempt limit
	Attempts int
	Commit   string
	Subject  string
	Results  []verify.Result
	// Problems are failed checks besides the commands: those of a fix (specs
	// untouched, regression test, size) and `covers:` lines moved from
	// another feature's tests without its qualifier.
	Problems []string
	Next     string
}

// GroupVerify runs build, lint and test on the group in progress once all its
// tasks are done. On success it squashes the group's work into one commit with
// SDD trailers and moves the group to awaiting-review; on failure it counts a
// fix attempt, and after limits.max_fix_attempts marks the group failed.
func GroupVerify(ctx context.Context, s *Session) (Verified, error) {
	f := s.F
	if s.phase() != workflow.Implementing {
		return Verified{}, s.phaseError()
	}
	if f.Technical == nil {
		return Verified{}, errors.New("technical.md is missing")
	}
	wt, err := s.worktree(ctx)
	if err != nil {
		return Verified{}, err
	}
	g, t, err := s.current()
	if err != nil {
		return Verified{}, err
	}
	if g == nil || g.Status != workflow.GroupInProgress {
		return Verified{}, errors.New("no group is in progress: call task_next")
	}
	if t != nil {
		return Verified{}, fmt.Errorf("%s is still in progress: finish it with task_done first", t.ID)
	}
	for _, task := range g.Tasks {
		if task.Status != workflow.TaskDone {
			return Verified{}, fmt.Errorf("%s is not done yet: call task_next", task.ID)
		}
	}
	_, pg := s.group(g.ID)
	out := Verified{Group: g.ID}

	jr, err := f.Journal()
	if err != nil {
		return out, err
	}
	started, err := jr.Start(journal.Event{Actor: s.Who.Actor(), Via: s.Who.Via, RunID: s.run().RunID, Phase: string(workflow.Implementing),
		Action: "group.verify", IDs: []string{g.ID}})
	if err != nil {
		return out, err
	}
	results, ok := verify.Run(ctx, wt.Dir, s.verifyOptions(), s.steps("build", "lint", "test")...)
	if s.fixing() {
		if out.Problems, err = s.fixProblems(ctx, wt, g.BaseSHA); err != nil {
			_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
			return out, err
		}
	}
	moved, err := s.movedCovers(ctx, wt, g.BaseSHA)
	if err != nil {
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
		return out, err
	}
	out.Problems = append(out.Problems, moved...)
	out.Results, out.Passed = results, ok && len(out.Problems) == 0
	g.Verification = verify.Summary(results)
	if len(out.Problems) > 0 {
		g.Verification += "\n" + strings.Join(out.Problems, "\n")
	}
	if !out.Passed {
		g.Attempts++
		out.Attempts = g.Attempts
		detail := fmt.Sprintf("attempt %d: %s", g.Attempts, lastLine(results))
		if len(out.Problems) > 0 {
			detail = fmt.Sprintf("attempt %d: %s", g.Attempts, strings.Join(out.Problems, "; "))
		}
		if s.Limits.MaxFixAttempts > 0 && g.Attempts >= s.Limits.MaxFixAttempts {
			g.Status, out.Failed = workflow.GroupFailed, true
			out.Next = fmt.Sprintf("stop: %s failed verification %d times; tell the user, who decides with `/sdd revise %s <guidance>`",
				g.ID, g.Attempts, g.ID)
		} else {
			out.Next = fmt.Sprintf("fix the failures in the worktree, then call group_verify again (attempt %d of %d)", g.Attempts+1, s.Limits.MaxFixAttempts)
		}
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: detail})
		_ = f.RenderLog()
		return out, s.save()
	}

	var tasks, covers []string
	for _, task := range g.Tasks {
		tasks = append(tasks, task.ID)
		pt, _, _ := s.plan().Task(task.ID)
		for _, id := range pt.Covers {
			if !slices.Contains(covers, id) {
				covers = append(covers, id)
			}
		}
	}
	spec.SortIDs(covers)
	out.Subject = fmt.Sprintf("feat(%s): %s %s", f.Name, g.ID, pg.Title)
	trailers := workspace.Trailers{Feature: f.Name, Group: g.ID, Tasks: tasks, Covers: covers, RunID: s.run().RunID}
	switch {
	case s.fixing():
		out.Subject = fmt.Sprintf("fix(%s): %s %s", f.Name, g.ID, pg.Title)
		trailers = workspace.Trailers{Feature: f.Name, Fix: g.ID, Covers: covers, RunID: s.run().RunID}
	case s.Change != nil:
		trailers.Amendment = s.Change.ID
	}
	msg := workspace.CommitMessage(out.Subject, trailers)
	if s.Change == nil && s.F.OnBranch() {
		// An approval while the group was open (an erratum, a re-approved
		// plan) committed records after its base: keep them out of its commit.
		base, err := wt.Hoist(ctx, g.BaseSHA, "sdd("+f.Name+"): ")
		if err != nil {
			_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
			return out, err
		}
		g.BaseSHA = base
	}
	sha, err := wt.Squash(ctx, g.BaseSHA, msg)
	if err != nil {
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
		return out, err
	}
	out.Commit = sha
	g.Status, g.CommitSHA, g.Attempts, g.Feedback = workflow.GroupAwaitingReview, sha, 0, ""
	s.run().CheckpointSHA = sha
	s.run().Current = state.Cursor{Group: g.ID}
	if _, err := jr.End(started, journal.Completed, journal.Event{IDs: append([]string{g.ID}, covers...), Detail: "passed"}); err != nil {
		return out, err
	}
	_ = s.record(journal.Event{Action: "group.committed", Status: journal.Info, IDs: append([]string{g.ID}, tasks...),
		Detail: short(sha) + " " + out.Subject})
	out.Next = fmt.Sprintf("stop: %s is committed and awaits the user's review; ask the user to run `/sdd review %s` (optionally %s first, for an expert review)", g.ID, g.ID, feature.Skill("expert-review", g.ID))
	return out, s.save()
}

func lastLine(results []verify.Result) string {
	if len(results) == 0 {
		return ""
	}
	r := results[len(results)-1]
	if r.Passed {
		return "passed"
	}
	return fmt.Sprintf("%s failed (exit %d)", r.Name, r.ExitCode)
}

func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}
