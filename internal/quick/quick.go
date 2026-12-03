// Package quick is the quick lane (docs/design/M10-M13.md, "The quick lane"):
// a small change that no spec describes (a refactor, a dependency bump, a
// config or message change) runs as one verified commit on its own branch,
// is approved by the user, and is merged on approval. sdd checks with numbers
// that it really is small and changes no specified behavior.
package quick

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/adopt"
	"github.com/darkcarard/quipu-sdd/internal/config"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/verify"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// Phases of a quick change.
const (
	InProgress     = "in-progress"
	AwaitingReview = "awaiting-review"
	Failed         = "failed"
	Merged         = "merged"
	Dropped        = "dropped"
)

var (
	// ErrNotFound is returned for an ID with no quick change.
	ErrNotFound = errors.New("no such quick change")
	// ErrHumanOnly is returned when an agent approves, revises or drops.
	ErrHumanOnly = feature.ErrHumanOnly
)

// Change is the record of a quick change, .sdd/quick/<ID>.json.
type Change struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Phase    string `json:"phase"`
	Worktree string `json:"worktree"` // relative to the project root
	Branch   string `json:"branch"`
	BaseSHA  string `json:"base_sha"`
	// CommitSHA is the verified, squashed commit awaiting review or merged.
	CommitSHA    string       `json:"commit_sha,omitempty"`
	Files        []string     `json:"files,omitempty"`
	Attempts     int          `json:"attempts,omitempty"`
	Revisions    int          `json:"revisions,omitempty"`
	Feedback     string       `json:"feedback,omitempty"`
	Verification string       `json:"verification,omitempty"`
	OpenedBy     string       `json:"opened_by"`
	OpenedAt     time.Time    `json:"opened_at"`
	Approved     *state.Stamp `json:"approved,omitempty"`
	Merged       *state.Merge `json:"merged,omitempty"`
	Dropped      *state.Stamp `json:"dropped,omitempty"`
}

// Open reports whether the change is still in progress or under review.
func (c *Change) Open() bool { return c.Merged == nil && c.Dropped == nil }

var idRe = regexp.MustCompile(`^[Qq]([0-9]+)$`)

// IsID reports whether arg names a quick change (Q3).
func IsID(arg string) bool { return idRe.MatchString(arg) }

// Name keys a quick change's worktree and branch: quick-Q3, sdd/quick-Q3.
func Name(id string) string { return "quick-" + id }

// Dir is where quick changes are recorded.
func Dir(l state.Layout) string { return filepath.Join(l.SDDDir(), "quick") }

// JournalFile is the journal of every quick change.
func JournalFile(l state.Layout) string { return filepath.Join(Dir(l), "journal.jsonl") }

func file(l state.Layout, id string) string { return filepath.Join(Dir(l), id+".json") }

func number(id string) int {
	m := idRe.FindStringSubmatch(id)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Load reads one quick change.
func Load(l state.Layout, id string) (*Change, error) {
	id = strings.ToUpper(id)
	b, err := os.ReadFile(file(l, id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	var c Change
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", file(l, id), err)
	}
	return &c, nil
}

// List returns every quick change, by ID.
func List(l state.Layout) ([]*Change, error) {
	entries, err := os.ReadDir(Dir(l))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Change
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name(), ".json")
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || !IsID(id) {
			continue
		}
		c, err := Load(l, id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return number(out[i].ID) < number(out[j].ID) })
	return out, nil
}

func (c *Change) save(l state.Layout) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(l), 0o755); err != nil {
		return err
	}
	return state.WriteFileAtomic(file(l, c.ID), append(b, '\n'), 0o644)
}

// Env is what every operation needs.
type Env struct {
	Layout   state.Layout
	Who      feature.Identity
	Now      time.Time
	Limits   config.Limits
	Commands config.Commands
}

func (e Env) record(action, id, detail string) {
	jr, err := journal.Open(JournalFile(e.Layout))
	if err != nil {
		return
	}
	_, _ = jr.Append(journal.Event{Actor: e.Who.Actor(), Via: e.Who.Via, Action: action, Status: journal.Info, IDs: []string{id}, Detail: detail})
}

func (e Env) human() error {
	if e.Who.Agent != "" {
		return ErrHumanOnly
	}
	return nil
}

func (e Env) worktreeDir(c *Change) string { return e.Layout.WorktreeDir(Name(c.ID)) }

// New opens a quick change: the next ID, its worktree and branch from the
// project checkout's HEAD.
func New(ctx context.Context, e Env, title string) (*Change, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return nil, errors.New("a quick change needs a one-line title")
	}
	all, err := List(e.Layout)
	if err != nil {
		return nil, err
	}
	n := 1
	for _, c := range all {
		if k := number(c.ID); k >= n {
			n = k + 1
		}
	}
	id := fmt.Sprintf("Q%d", n)
	wt, _, err := workspace.Ensure(ctx, e.Layout.Root, e.Layout.WorktreeDir(Name(id)), Name(id))
	if err != nil {
		return nil, err
	}
	head, err := wt.Head(ctx)
	if err != nil {
		return nil, err
	}
	c := &Change{ID: id, Title: title, Phase: InProgress, Worktree: filepath.ToSlash(filepath.Join(".sdd", "worktrees", Name(id))),
		Branch: wt.Branch, BaseSHA: head, OpenedBy: e.Who.Actor(), OpenedAt: e.Now.UTC()}
	if err := c.save(e.Layout); err != nil {
		return nil, err
	}
	e.record("quick.new", id, title)
	return c, nil
}

// Verified is the result of Verify.
type Verified struct {
	ID       string
	Passed   bool
	Problems []string // escalation: why this is not a quick change
	Results  []verify.Result
	Commit   string
	Files    []string
	Next     string
}

var coversLine = regexp.MustCompile(`(?i)covers:`)

// Verify checks that the change is still a quick one (size, no specs or sdd
// records, no specified behavior touched), runs the build, lint and test
// commands, and on success squashes it into one commit that awaits the user.
func Verify(ctx context.Context, e Env, c *Change) (Verified, error) {
	out := Verified{ID: c.ID}
	switch c.Phase {
	case InProgress:
	case AwaitingReview:
		return out, fmt.Errorf("%s is verified and awaits the user's review (`/sdd review %s`)", c.ID, c.ID)
	case Failed:
		return out, fmt.Errorf("%s failed verification %d times: the user decides with `/sdd revise %s <guidance>` or `/sdd drop %s`", c.ID, c.Attempts, c.ID, c.ID)
	default:
		return out, fmt.Errorf("%s is %s", c.ID, c.Phase)
	}
	wt, _, err := workspace.Ensure(ctx, e.Layout.Root, e.worktreeDir(c), Name(c.ID))
	if err != nil {
		return out, err
	}
	changes, err := wt.Changes(ctx, c.BaseSHA, "")
	if err != nil {
		return out, err
	}
	if len(changes) == 0 {
		out.Next = fmt.Sprintf("there are no changes in %s yet: make the change there, then call group_verify with %s", c.Worktree, c.ID)
		return out, nil
	}
	if out.Problems, err = escalation(ctx, e, wt, c.BaseSHA, changes); err != nil {
		return out, err
	}
	if len(out.Problems) > 0 {
		e.record("quick.escalate", c.ID, strings.Join(out.Problems, "; "))
		out.Next = fmt.Sprintf("stop: this is not a quick change. Tell the user why and which route to take instead (`/sdd do` routes it); they can drop %s with `/sdd drop %s`", c.ID, c.ID)
		return out, nil
	}

	steps := []verify.Step{}
	for _, s := range [][2]string{{"build", e.Commands.Build}, {"lint", e.Commands.Lint}, {"test", e.Commands.Test}} {
		if strings.TrimSpace(s[1]) != "" {
			steps = append(steps, verify.Step{Name: s[0], Command: s[1]})
		}
	}
	if len(steps) == 0 {
		return out, errors.New("no verification commands for quick changes: set commands.build, lint and test in sdd.yaml (or approve a technical spec that declares them)")
	}
	out.Results, out.Passed = verify.Run(ctx, wt.Dir, verify.Options{Timeout: e.Limits.CommandTimeout, Tail: e.Limits.OutputTail}, steps...)
	c.Verification = verify.Summary(out.Results)
	if !out.Passed {
		c.Attempts++
		max := e.Limits.MaxFixAttempts
		if max <= 0 {
			max = 3
		}
		out.Next = fmt.Sprintf("fix the failure in %s and call group_verify with %s again", c.Worktree, c.ID)
		if c.Attempts >= max {
			c.Phase = Failed
			out.Next = fmt.Sprintf("stop: %s failed verification %d times; tell the user, who decides with `/sdd revise %s <guidance>` or `/sdd drop %s`", c.ID, c.Attempts, c.ID, c.ID)
		}
		e.record("quick.verify", c.ID, "failed")
		return out, c.save(e.Layout)
	}
	msg := workspace.CommitMessage(fmt.Sprintf("chore(quick): %s %s", c.ID, c.Title), workspace.Trailers{Quick: c.ID})
	if c.CommitSHA, err = wt.Squash(ctx, c.BaseSHA, msg); err != nil {
		return out, err
	}
	c.Files = nil
	for _, ch := range changes {
		c.Files = append(c.Files, ch.Path)
	}
	c.Phase, c.Attempts, c.Feedback = AwaitingReview, 0, ""
	out.Commit, out.Files = c.CommitSHA, c.Files
	out.Next = fmt.Sprintf("stop: %s is committed and awaits the user's review. Tell them: `/sdd review %s` to see it, then `/sdd approve %s` (approves and merges it) or `/sdd revise %s <what to change>`", c.ID, c.ID, c.ID, c.ID)
	e.record("quick.verify", c.ID, "passed; "+short(c.CommitSHA))
	return out, c.save(e.Layout)
}

// escalation lists why a change is not a quick one, with the route to take.
func escalation(ctx context.Context, e Env, wt *workspace.Worktree, base string, changes []workspace.Change) ([]string, error) {
	var probs []string
	for _, ch := range changes {
		if strings.HasPrefix(ch.Path, "specs/") || strings.HasPrefix(ch.Path, ".sdd/") {
			probs = append(probs, fmt.Sprintf("it changes %s: specs and sdd records change through a feature, a fix, an amendment or an erratum", ch.Path))
		}
	}
	diff, err := wt.Diff(ctx, base)
	if err != nil {
		return nil, err
	}
	var current string
	reported := map[string]bool{}
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			if i := strings.LastIndex(line, " b/"); i >= 0 {
				current = line[i+3:]
			}
			continue
		}
		if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") && coversLine.MatchString(line) && !reported[current] {
			reported[current] = true
			probs = append(probs, fmt.Sprintf("it edits or removes a `covers:` line in %s: a specified behavior is changing, so it is a fix, an amendment or a feature (adding new tests is fine)", current))
		}
	}
	stats, err := wt.NumStat(ctx, base)
	if err != nil {
		return nil, err
	}
	maxFiles, maxLines := e.Limits.QuickMaxFiles, e.Limits.QuickMaxLines
	if maxFiles <= 0 {
		maxFiles = 5
	}
	if maxLines <= 0 {
		maxLines = 150
	}
	files, lines := 0, 0
	for _, st := range stats {
		if isTest(wt.Dir, st.Path) {
			continue
		}
		files++
		lines += st.Added + st.Deleted
	}
	if files > maxFiles || lines > maxLines {
		probs = append(probs, fmt.Sprintf("it is too big for a quick change: %d files and %d lines changed outside tests (limits: %d and %d, limits.quick_max_files/quick_max_lines in sdd.yaml); make it a feature, or split it",
			files, lines, maxFiles, maxLines))
	}
	return probs, nil
}

// isTest reports whether a changed file is a test: by its name or directory,
// or because it references a criterion.
func isTest(dir, rel string) bool {
	if adopt.IsTestPath(rel) {
		return true
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil && coversLine.Match(data)
}

// Approved is the result of Approve.
type Approved struct {
	ID      string
	Into    string
	SHA     string
	FF      bool
	Removed bool
	// BranchDeleted: the branch, merged, was deleted with the worktree.
	BranchDeleted bool
	Warning       string
}

// Approve accepts a verified quick change and merges its branch into the
// branch checked out in the project (fast-forward, else a merge commit; a
// conflicting merge is aborted), then removes its worktree. Human-only.
func Approve(ctx context.Context, e Env, c *Change) (Approved, error) {
	out := Approved{ID: c.ID}
	if err := e.human(); err != nil {
		return out, err
	}
	if c.Phase != AwaitingReview {
		return out, fmt.Errorf("%s is %s: only a verified change awaiting review can be approved", c.ID, c.Phase)
	}
	repo := workspace.Git{Dir: e.Layout.Root}
	into, err := repo.CurrentBranch(ctx)
	if err != nil {
		return out, err
	}
	out.Into = into
	head, err := repo.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+c.Branch)
	if err != nil {
		return out, fmt.Errorf("branch %s not found", c.Branch)
	}
	if head != c.CommitSHA {
		return out, fmt.Errorf("%s moved since it was verified (%s, now %s): it must be verified again", c.Branch, short(c.CommitSHA), short(head))
	}
	wt := workspace.Open(e.worktreeDir(c), c.Branch)
	if wt.Exists() {
		dirty, err := wt.Changed(ctx)
		if err != nil {
			return out, err
		}
		if len(dirty) > 0 {
			return out, fmt.Errorf("the worktree of %s has uncommitted changes (%s): they are not part of the verified commit; revise it (`/sdd revise %s …`) or remove them", c.ID, strings.Join(dirty, ", "), c.ID)
		}
	}
	if out.FF, err = repo.Merge(ctx, c.Branch, fmt.Sprintf("Merge %s: %s %s", c.Branch, c.ID, c.Title)); err != nil {
		return out, fmt.Errorf("could not merge %s into %s, nothing was changed: %w", c.Branch, into, err)
	}
	if out.SHA, err = repo.Run(ctx, "rev-parse", "HEAD"); err != nil {
		return out, err
	}
	c.Approved = &state.Stamp{By: e.Who.String(), At: e.Now.UTC()}
	c.Merged = &state.Merge{Into: into, SHA: out.SHA, FF: out.FF, By: e.Who.Actor(), At: e.Now.UTC()}
	c.Phase = Merged
	e.record("quick.approve", c.ID, fmt.Sprintf("%s merged into %s at %s", c.Branch, into, short(out.SHA)))
	if wt.Exists() {
		if err := workspace.Remove(ctx, e.Layout.Root, wt.Dir, false); err != nil {
			out.Warning = fmt.Sprintf("the worktree was kept: %v", err)
		} else {
			out.Removed = true
		}
	}
	if !wt.Exists() {
		// Its commit is in the project's branch now: `branch -d` refuses otherwise.
		if _, err := repo.Run(ctx, "branch", "-d", c.Branch); err == nil {
			out.BranchDeleted = true
		}
	}
	return out, c.save(e.Layout)
}

// Revise sends a verified (or failed) quick change back to the agent with the
// user's feedback. Human-only.
func Revise(e Env, c *Change, feedback string) error {
	if err := e.human(); err != nil {
		return err
	}
	if c.Phase != AwaitingReview && c.Phase != Failed {
		return fmt.Errorf("%s is %s: only a change awaiting review (or one that failed) can be revised", c.ID, c.Phase)
	}
	c.Phase, c.Feedback, c.Attempts = InProgress, strings.TrimSpace(feedback), 0
	c.Revisions++
	e.record("quick.revise", c.ID, c.Feedback)
	return c.save(e.Layout)
}

// Drop closes a quick change without merging it: its worktree is removed
// (uncommitted changes block it unless force is set) and its branch kept.
// Human-only.
func Drop(ctx context.Context, e Env, c *Change, force bool) (string, error) {
	if err := e.human(); err != nil {
		return "", err
	}
	if !c.Open() {
		return "", fmt.Errorf("%s is %s", c.ID, c.Phase)
	}
	msg := "dropped quick change " + c.ID
	if wt := workspace.Open(e.worktreeDir(c), c.Branch); wt.Exists() {
		if !force {
			dirty, err := wt.Changed(ctx)
			if err != nil {
				return "", err
			}
			if len(dirty) > 0 {
				return "", fmt.Errorf("the worktree of %s has %s: to discard them too, type `/sdd drop %s --force`", c.ID, workspace.Uncommitted(dirty), c.ID)
			}
		}
		if err := workspace.Remove(ctx, e.Layout.Root, wt.Dir, force); err != nil {
			return "", err
		}
		msg += fmt.Sprintf("; removed its worktree, branch %s is kept", c.Branch)
	}
	c.Dropped = &state.Stamp{By: e.Who.String(), At: e.Now.UTC()}
	c.Phase = Dropped
	e.record("quick.drop", c.ID, c.Title)
	return msg, c.save(e.Layout)
}

// Next is what to do with a quick change, as `sdd status` says.
func (c *Change) Next() string {
	switch c.Phase {
	case InProgress:
		if c.Feedback != "" {
			return fmt.Sprintf("the agent addresses your feedback in %s and verifies it again (`/sdd quick %s`)", c.Worktree, c.ID)
		}
		return fmt.Sprintf("the agent makes the change in %s and verifies it (`/sdd quick %s`)", c.Worktree, c.ID)
	case AwaitingReview:
		return fmt.Sprintf("review it with `/sdd review %s`, then `/sdd approve %s` (approves and merges it) or `/sdd revise %s <what to change>`", c.ID, c.ID, c.ID)
	case Failed:
		return fmt.Sprintf("it failed verification: give the agent guidance with `/sdd revise %s <guidance>`, or `/sdd drop %s`", c.ID, c.ID)
	case Merged:
		return fmt.Sprintf("nothing: merged into %s", c.Merged.Into)
	}
	return "nothing"
}

func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}
