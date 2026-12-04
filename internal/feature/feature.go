// Package feature implements the use cases on one feature: loading its
// artifacts and state, linting, sync checks, creating artifacts from templates
// and approving them. The CLI is a thin layer over this package, and the
// MCP server reaches it through internal/app.
package feature

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/config"
	"github.com/darkcarard/quipu-sdd/internal/decision"
	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/plan"
	"github.com/darkcarard/quipu-sdd/internal/spec"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
)

// ErrNotFound is returned when a feature has neither a spec directory nor state.
var ErrNotFound = errors.New("feature not found")

// FileName returns the file name of an artifact inside specs/<feature>/.
func FileName(a workflow.Artifact) string { return string(a) + ".md" }

// File is the on-disk content of one artifact.
type File struct {
	Path    string // absolute
	Rel     string // relative to the project root, used in diagnostics
	Exists  bool
	Content []byte
	Hash    string // "" when missing
}

// Feature is a loaded feature: state, artifacts and derived statuses.
type Feature struct {
	Name   string
	Layout state.Layout
	Config config.Config

	State state.FeatureState
	// Saved reports whether state.json exists.
	Saved bool

	Files      map[workflow.Artifact]*File
	Functional *spec.Functional // nil when functional.md is missing
	Technical  *spec.Technical  // nil when technical.md is missing
	Plan       *plan.Plan       // nil when plan.md is missing
	parseDiags map[workflow.Artifact]diag.List

	Statuses map[workflow.Artifact]workflow.ArtifactStatus
	// Phase is the effective phase (see workflow.Effective); State.Phase is what was last saved.
	Phase workflow.Phase
	// Restamped lists the artifacts whose source hashes the last Approve of an
	// erratum refreshed (and kept approved).
	Restamped []workflow.Artifact
	// Reworded lists the IDs whose text the last Approve of a functional
	// erratum changed (an erratum may only fix their wording).
	Reworded []string
	// WordingOnly is the user's confirmation (`--erratum`) that a functional
	// erratum that rewords FRs or ACs keeps their meaning.
	WordingOnly bool
}

// DecisionsName is specs/decisions/, the project's ADRs and DARs: not a feature.
const DecisionsName = "decisions"

// List returns the names of every feature in the project (from specs/ and
// .sdd/features/, and the features that live in their worktree), sorted.
func List(l state.Layout) ([]string, error) {
	seen := map[string]bool{}
	for _, dir := range []string{l.SpecsDir(), l.FeaturesDir()} {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != DecisionsName {
				seen[e.Name()] = true
			}
		}
	}
	for _, n := range l.BranchFeatures() {
		seen[n] = true
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// Load reads the state and artifacts of a feature and derives their statuses.
func Load(l state.Layout, cfg config.Config, name string) (*Feature, error) {
	if err := ValidName(name); err != nil {
		return nil, err
	}
	f := &Feature{Name: name, Layout: l, Config: cfg}
	st, err := l.Load(name)
	switch {
	case err == nil:
		f.State, f.Saved = st, true
	case errors.Is(err, state.ErrNoFeature):
		if _, serr := os.Stat(l.SpecDir(name)); serr != nil {
			return nil, fmt.Errorf("%w: %s (create it with `sdd spec new %s`)", ErrNotFound, name, name)
		}
		f.State = state.NewFeatureState(name)
	default:
		return nil, err
	}
	if err := f.reload(); err != nil {
		return nil, err
	}
	return f, nil
}

// rel is path relative to the project root, slash-separated: specs/<f>/…, or
// .sdd/worktrees/<f>/specs/<f>/… for a feature that lives on its branch.
func (f *Feature) rel(path string) string {
	if r, err := filepath.Rel(f.Layout.Root, path); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(path)
}

// SpecRel is the feature's specs directory relative to the project root.
func (f *Feature) SpecRel() string { return f.rel(f.Layout.SpecDir(f.Name)) }

// OnBranch reports whether the feature lives on its branch sdd/<feature>
// (in its worktree) until it is merged.
func (f *Feature) OnBranch() bool { return f.Layout.OnBranch(f.Name) }

// reload re-reads the artifacts and recomputes statuses and the effective phase.
func (f *Feature) reload() error {
	f.Files = map[workflow.Artifact]*File{}
	f.parseDiags = map[workflow.Artifact]diag.List{}
	f.Functional, f.Technical, f.Plan = nil, nil, nil
	current := map[workflow.Artifact]string{}
	for _, a := range workflow.Artifacts() {
		path := filepath.Join(f.Layout.SpecDir(f.Name), FileName(a))
		file := &File{Path: path, Rel: f.rel(path)}
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			file.Exists, file.Content, file.Hash = true, b, workflow.Hash(b)
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("reading %s: %w", file.Rel, err)
		}
		f.Files[a] = file
		current[a] = file.Hash
		if !file.Exists {
			continue
		}
		var ds diag.List
		switch a {
		case workflow.Functional:
			f.Functional, ds = spec.ParseFunctional(b)
		case workflow.Technical:
			f.Technical, ds = spec.ParseTechnical(b)
		case workflow.Plan:
			f.Plan, ds = plan.Parse(b)
		}
		f.parseDiags[a] = ds.InFile(file.Rel)
	}
	f.Statuses = workflow.Evaluate(f.State.Approvals, current)
	f.Phase = workflow.EffectiveFor(f.State.Phase, f.Statuses, f.Baseline())
	if f.Merged() {
		// A merged feature stays validated: an edited spec is an erratum (see Approve).
		f.Phase = workflow.Validated
		return nil
	}
	if f.Phase == workflow.PlanApproved {
		if p, ok := f.implementationPhase(); ok {
			f.Phase = p
		}
	}
	return nil
}

// Merged reports whether the feature's branch was merged with `sdd merge`.
func (f *Feature) Merged() bool { return f.State.Merged != nil && !f.Baseline() }

// WorktreeExists reports whether the feature's worktree directory exists.
func (f *Feature) WorktreeExists() bool {
	_, err := os.Stat(f.Layout.WorktreeDir(f.Name))
	return err == nil
}

// BranchExists reports whether the feature's branch sdd/<feature> exists in
// the project repository (false outside a git repository).
func (f *Feature) BranchExists() bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/sdd/"+f.Name)
	cmd.Dir = f.Layout.Root
	return cmd.Run() == nil
}

// Errata returns the artifacts of a merged feature that wait for the user to
// approve them as errata: edited after their approval, or stale with every
// source approved (left so by an older sdd).
func (f *Feature) Errata() []workflow.Artifact {
	if !f.Merged() {
		return nil
	}
	var out []workflow.Artifact
	for _, a := range workflow.Artifacts() {
		switch f.Statuses[a] {
		case workflow.StatusModified:
			out = append(out, a)
		case workflow.StatusStale:
			// Stale only because of a pending erratum: approving that one restamps it.
			pending := false
			for _, src := range workflow.Sources(a) {
				pending = pending || f.Statuses[src] != workflow.StatusApproved
			}
			if !pending {
				out = append(out, a)
			}
		}
	}
	return out
}

// implementationPhase is the phase an unmerged feature whose implementation
// already started returns to once its plan is approved again (a spec edit
// reopens a drafting phase, which overwrites the stored implementing or
// implemented phase): implemented when every group of the approved plan is
// approved, implementing otherwise. ok is false when no group has started.
func (f *Feature) implementationPhase() (workflow.Phase, bool) {
	if f.Plan == nil || f.State.Merged != nil {
		return "", false
	}
	status := map[string]workflow.GroupStatus{}
	started := false
	for _, g := range f.State.Groups {
		status[g.ID] = g.Status
		started = started || g.BaseSHA != ""
	}
	if !started {
		return "", false
	}
	for _, pg := range f.Plan.Groups {
		if status[pg.ID] != workflow.GroupApproved {
			return workflow.Implementing, true
		}
	}
	return workflow.Implemented, true
}

// Lint returns the deterministic diagnostics of one artifact (parse errors plus
// guardrails). The plan is also checked for coverage when functional.md exists.
func (f *Feature) Lint(a workflow.Artifact) diag.List {
	file := f.Files[a]
	if !file.Exists {
		return nil
	}
	ds := append(diag.List(nil), f.parseDiags[a]...)
	opts := spec.LintOptions{Feature: f.Name, PreviousIDs: f.State.Approvals[a].IDs, OtherFeatures: f.otherFeatures()}
	var more diag.List
	switch a {
	case workflow.Functional:
		more = spec.LintFunctional(f.Functional, opts)
	case workflow.Technical:
		opts.ProfileExists = func(lang string) bool {
			_, err := os.Stat(filepath.Join(f.Layout.ProfilesDir(), lang+".md"))
			return err == nil
		}
		opts.Decisions = f.ProjectDecisions()
		more = spec.LintTechnical(f.Technical, opts)
	case workflow.Plan:
		more = plan.Validate(f.Plan, plan.Options{Feature: f.Name, MaxFilesPerTask: f.Config.Limits.MaxFilesPerTask})
		if f.Functional != nil {
			more = append(more, plan.CheckCoverage(f.Plan, f.Functional)...)
		}
		if f.Technical != nil {
			more = append(more, plan.CheckLayers(f.Plan, f.Technical.Architecture)...)
		}
		more = append(more, f.lintAmendment()...)
	}
	return append(ds, more.InFile(file.Rel)...)
}

// Sync runs the spec↔spec and spec↔plan checks (docs/WORKFLOW.md, Phase 4):
// recorded source hashes, ID mappings and coverage, approval staleness and
// cross-feature dependencies.
func (f *Feature) Sync() diag.List {
	var ds diag.List
	fn, tech, pl := f.Files[workflow.Functional], f.Files[workflow.Technical], f.Files[workflow.Plan]

	if f.Functional != nil {
		for _, dep := range f.Functional.Meta.DependsOn {
			if _, err := os.Stat(f.Layout.SpecDir(dep)); err != nil {
				ds = append(ds, diag.Diagnostic{Severity: diag.Error, File: fn.Rel, Line: 1,
					Message: fmt.Sprintf("depends_on: feature %q does not exist in specs/", dep)})
				continue
			}
			if dep == f.Name || ValidName(dep) != nil {
				continue
			}
			d, err := Load(f.Layout, f.Config, dep)
			switch {
			case err != nil:
			case d.Baseline() && d.Phase != workflow.Baselined:
				ds = append(ds, diag.Diagnostic{Severity: diag.Warning, File: fn.Rel, Line: 1,
					Message: fmt.Sprintf("depends_on: baseline %q is not approved yet (phase %s)", dep, d.Phase)})
			case !d.Baseline() && d.Statuses[workflow.Functional] != workflow.StatusApproved:
				ds = append(ds, diag.Diagnostic{Severity: diag.Warning, File: fn.Rel, Line: 1,
					Message: fmt.Sprintf("depends_on: feature %q has no approved functional spec yet", dep)})
			}
		}
	}
	if f.Baseline() && f.Files[workflow.Plan].Exists {
		ds = append(ds, errAt(f.Files[workflow.Plan].Rel, "a baseline feature has no plan: it documents code that already exists (remove plan.md, or create a new feature for new work)"))
	}
	if f.Technical != nil {
		if f.Functional == nil {
			ds = append(ds, errAt(tech.Rel, "technical.md exists but functional.md is missing"))
		} else {
			if f.Statuses[workflow.Technical] != workflow.StatusStale { // stale already explains a mismatch
				ds = append(ds, sourceHash(tech.Rel, "functional_hash", f.Technical.FunctionalHash, fn.Hash)...)
			}
			ds = append(ds, spec.CheckTechnical(f.Functional, f.Technical, f.otherFeatures()...).InFile(tech.Rel)...)
		}
	}
	if f.Plan != nil {
		if f.Functional == nil || f.Technical == nil {
			ds = append(ds, errAt(pl.Rel, "plan.md exists but functional.md or technical.md is missing"))
		} else {
			if f.Statuses[workflow.Plan] != workflow.StatusStale {
				ds = append(ds, sourceHash(pl.Rel, "functional_hash", f.Plan.FunctionalHash, fn.Hash)...)
				ds = append(ds, sourceHash(pl.Rel, "technical_hash", f.Plan.TechnicalHash, tech.Hash)...)
			}
		}
		if f.Functional != nil {
			ds = append(ds, plan.CheckCoverage(f.Plan, f.Functional).InFile(pl.Rel)...)
		}
	}
	ds = append(ds, f.checkCrossRefs()...)
	ds = append(ds, f.checkDecisions()...)
	for _, a := range workflow.Artifacts() {
		file := f.Files[a]
		switch f.Statuses[a] {
		case workflow.StatusModified:
			ds = append(ds, errAt(file.Rel, fmt.Sprintf("%s was edited after it was approved: review it and run `%s`", FileName(a), ApproveCommand(f.Name, a))))
		case workflow.StatusStale:
			ds = append(ds, errAt(file.Rel, fmt.Sprintf("%s is stale: %s changed after it was approved; reconcile it and run `%s`",
				FileName(a), f.changedSources(a), ApproveCommand(f.Name, a))))
		}
	}
	return ds
}

// ProjectDecisions returns the project's ADRs (specs/decisions/ in the
// project checkout) as lint sees them. A directory that cannot be read gives
// an empty map: every reference is then reported as unknown.
func (f *Feature) ProjectDecisions() map[string]spec.ProjectDecision {
	out := map[string]spec.ProjectDecision{}
	set, err := decision.Load(f.Layout)
	if err != nil {
		return out
	}
	for _, r := range set.Records {
		if r.Kind != decision.ADR {
			continue
		}
		_, approved := set.State.Approvals[r.ID]
		out[r.ID] = spec.ProjectDecision{Status: r.Status, SupersededBy: r.SupersededBy, Approved: approved}
	}
	return out
}

// checkDecisions reports the project ADRs an approved technical spec relies on
// that were superseded or deprecated since: its design should follow.
func (f *Feature) checkDecisions() diag.List {
	if f.Technical == nil {
		return nil
	}
	refs := f.Technical.ProjectADRs()
	if len(refs) == 0 {
		return nil
	}
	var ds diag.List
	file := f.Files[workflow.Technical].Rel
	decisions := f.ProjectDecisions()
	for _, r := range refs {
		pd, ok := decisions[r.ID]
		switch {
		case !ok:
			ds = append(ds, diag.Diagnostic{Severity: diag.Error, File: file, Line: r.Line,
				Message: fmt.Sprintf("%s is not a project decision (specs/decisions/)", r.ID)})
		case pd.Status == decision.Superseded || pd.Status == decision.Deprecated:
			msg := fmt.Sprintf("%s is %s", r.ID, pd.Status)
			if pd.SupersededBy != "" {
				msg += " by " + pd.SupersededBy
			}
			ds = append(ds, diag.Diagnostic{Severity: diag.Warning, File: file, Line: r.Line,
				Message: msg + ": review whether this design still holds and update the reference"})
		}
	}
	return ds
}

// decisionGate blocks the approval of a technical spec while an ADR it
// references is not accepted by a person.
func (f *Feature) decisionGate() diag.List {
	var ds diag.List
	decisions := f.ProjectDecisions()
	for _, r := range f.Technical.ProjectADRs() {
		pd, ok := decisions[r.ID]
		if !ok {
			continue // reported by lint
		}
		if pd.Status != decision.Accepted || !pd.Approved {
			status := pd.Status
			if pd.Status == decision.Accepted {
				status = "marked accepted but was never approved"
			}
			ds.Errorf(r.Line, "%s is %s: a technical spec is approved only when every ADR it references is accepted (`/sdd approve %s`)", r.ID, status, r.ID)
		}
	}
	return ds
}

// otherFeatures returns the names of the project's other features.
func (f *Feature) otherFeatures() []string {
	names, _ := List(f.Layout)
	return slices.DeleteFunc(names, func(n string) bool { return n == f.Name })
}

// checkCrossRefs checks the <feature>/<ID> references of both specs: the
// feature must exist and define the ID.
func (f *Feature) checkCrossRefs() diag.List {
	var ds diag.List
	loaded := map[string]*Feature{}
	check := func(file string, xs []spec.CrossRef) {
		for _, x := range xs {
			if x.Feature == f.Name {
				continue // a self-qualified ID is checked like any other
			}
			o, ok := loaded[x.Feature]
			if !ok {
				if ValidName(x.Feature) == nil {
					o, _ = Load(f.Layout, f.Config, x.Feature)
				}
				loaded[x.Feature] = o
			}
			var found bool
			switch {
			case o == nil:
				ds = append(ds, diag.Diagnostic{Severity: diag.Warning, File: file, Line: x.Line,
					Message: fmt.Sprintf("%s/%s: feature %q does not exist", x.Feature, x.ID, x.Feature)})
				continue
			case spec.KindOf(x.ID) == spec.KindADR:
				found = o.Technical != nil && slices.Contains(o.Technical.IDs(), x.ID)
			default:
				_, found = lookup(o.Functional, x.ID)
			}
			if !found {
				ds = append(ds, diag.Diagnostic{Severity: diag.Warning, File: file, Line: x.Line,
					Message: fmt.Sprintf("%s/%s: %s is not defined in specs/%s", x.Feature, x.ID, x.ID, x.Feature)})
			}
		}
	}
	if f.Functional != nil {
		check(f.Files[workflow.Functional].Rel, f.Functional.CrossRefs())
	}
	if f.Technical != nil {
		check(f.Files[workflow.Technical].Rel, f.Technical.CrossRefs())
	}
	return ds
}

func lookup(fn *spec.Functional, id string) (spec.Definition, bool) {
	if fn == nil {
		return spec.Definition{}, false
	}
	return fn.Lookup(id)
}

func (f *Feature) changedSources(a workflow.Artifact) string {
	var names []string
	for _, src := range workflow.Sources(a) {
		if f.State.Approvals[a].SourceHashes[src] != f.Files[src].Hash {
			names = append(names, FileName(src))
		}
	}
	return strings.Join(names, " and ")
}

func errAt(file, msg string) diag.Diagnostic {
	return diag.Diagnostic{Severity: diag.Error, File: file, Line: 1, Message: msg}
}

func sourceHash(file, key, recorded, current string) diag.List {
	switch {
	case recorded == "":
		return diag.List{{Severity: diag.Warning, File: file, Line: 1,
			Message: fmt.Sprintf("%s is not set yet; it is filled in on approval", key)}}
	case recorded != current:
		return diag.List{{Severity: diag.Error, File: file, Line: 1,
			Message: fmt.Sprintf("%s does not match the current %s: it was written against an older version; reconcile and re-approve",
				key, strings.TrimSuffix(key, "_hash")+".md")}}
	}
	return nil
}

// OriginExisting marks a baseline feature.
const OriginExisting = "existing"

// Baseline reports whether the feature documents code that already exists
// (adopted from a brownfield project): it has specs but no plan and no
// implementation.
func (f *Feature) Baseline() bool {
	return f.State.Origin == OriginExisting || (f.Functional != nil && f.Functional.Meta.Origin == OriginExisting)
}

// ApproveCommand returns the command that approves an artifact.
func ApproveCommand(feature string, a workflow.Artifact) string {
	word := map[workflow.Artifact]string{workflow.Functional: "spec", workflow.Technical: "tech", workflow.Plan: "plan"}[a]
	return "/sdd approve " + word + " " + feature
}

// Journal opens the feature journal.
func (f *Feature) Journal() (*journal.Journal, error) {
	if err := os.MkdirAll(f.Layout.FeatureDir(f.Name), 0o755); err != nil {
		return nil, err
	}
	return journal.Open(f.Layout.JournalFile(f.Name))
}

// RenderLog regenerates log.md from journal.jsonl.
func (f *Feature) RenderLog() error {
	events, err := journal.Read(f.Layout.JournalFile(f.Name))
	if err != nil {
		return err
	}
	return state.WriteFileAtomic(f.Layout.LogFile(f.Name), []byte(journal.RenderLog(f.Name, events)), 0o644)
}

// Skill names an agent command: `/name args` in Claude Code and Antigravity,
// `$name args` in Codex.
func Skill(sub, args string) string {
	if args != "" {
		args = " " + args
	}
	return fmt.Sprintf("`/sdd %s%s`", sub, args)
}

// Next returns the next command (or action) for the feature, as shown by `sdd status`.
func (f *Feature) Next() string {
	n := f.Name
	edit := func(a workflow.Artifact) string {
		switch f.Statuses[a] {
		case workflow.StatusStale:
			return fmt.Sprintf("reconcile %s with %s, then the user re-approves it with `%s`", f.Files[a].Rel, f.changedSources(a), ApproveCommand(n, a))
		case workflow.StatusModified:
			return fmt.Sprintf("review the edits to %s, then the user re-approves it with `%s`", f.Files[a].Rel, ApproveCommand(n, a))
		}
		return fmt.Sprintf("edit %s until `sdd spec lint %s` passes, then the user approves it with `%s`", f.Files[a].Rel, n, ApproveCommand(n, a))
	}
	switch f.Phase {
	case workflow.FunctionalDrafting:
		if f.Baseline() && f.Files[workflow.Functional].Exists && f.Statuses[workflow.Functional] == workflow.StatusDraft {
			return fmt.Sprintf("document the existing behavior in specs/%s/functional.md with your agent (%s), then the user approves it with `%s`", n, Skill("adopt", ""), ApproveCommand(n, workflow.Functional))
		}
		if !f.Files[workflow.Functional].Exists {
			return fmt.Sprintf("draft the functional spec with your agent (%s) or create it with `sdd spec new %s`", Skill("spec", n), n)
		}
		return edit(workflow.Functional)
	case workflow.FunctionalApproved:
		return fmt.Sprintf("draft the technical spec with your agent (%s) or create it with `sdd spec new %s --technical`", Skill("tech", n), n)
	case workflow.TechnicalDrafting:
		return edit(workflow.Technical)
	case workflow.TechnicalApproved:
		if f.Baseline() {
			return fmt.Sprintf("re-approve the technical spec with `%s`", ApproveCommand(n, workflow.Technical))
		}
		return fmt.Sprintf("draft the plan with your agent (%s) or create it with `sdd plan new %s`", Skill("plan", n), n)
	case workflow.PlanDrafting:
		return edit(workflow.Plan)
	case workflow.PlanApproved:
		return fmt.Sprintf("start implementing with %s (creates the worktree and branch sdd/%s)", Skill("implement", n), n)
	case workflow.Implementing:
		return groupsNext(n, n, f.State.Groups)
	case workflow.Implemented:
		return fmt.Sprintf("run `/sdd validate %s` (integration tests and every consistency check; writes report.md)", n)
	case workflow.Baselined:
		if c := f.State.OpenChange(); c != nil {
			return f.changeNext(c)
		}
		return fmt.Sprintf("nothing: the baseline is approved. New features that build on this code declare `depends_on: [%s]`; to fix a defect against one of its criteria, use %s", n, Skill("change", n))
	case workflow.Validated:
		if c := f.State.OpenChange(); c != nil && f.Merged() {
			return f.changeNext(c)
		}
		if m := f.State.Merged; m != nil {
			if errata := f.Errata(); len(errata) > 0 {
				a := errata[0]
				return fmt.Sprintf("specs/%s/%s was edited after the merge: review the erratum, then the user approves it with `%s` (the feature stays validated; derived artifacts are restamped, not re-approved)", n, FileName(a), ApproveCommand(n, a))
			}
			var todo []string
			if f.WorktreeExists() {
				todo = append(todo, fmt.Sprintf("remove the leftover worktree with `/sdd clean %s`", n))
			}
			if f.BranchExists() {
				todo = append(todo, fmt.Sprintf("delete the branch with `git branch -d sdd/%s` once you no longer need it", n))
			}
			change := fmt.Sprintf(". To fix or change it, use %s", Skill("change", n))
			if len(todo) == 0 {
				return fmt.Sprintf("nothing: sdd/%s was merged into %s%s", n, m.Into, change)
			}
			return fmt.Sprintf("nothing: sdd/%s was merged into %s; %s%s", n, m.Into, strings.Join(todo, ", and "), change)
		}
		return fmt.Sprintf("merge it with `/sdd merge %s` (into the branch checked out in the project, from any directory; removes the worktree), or merge sdd/%s your own way (PR, rebase) and then run `/sdd merge %s` to record it", n, n, n)
	}
	return ""
}

// groupsNext is the next step of a run whose groups are being implemented;
// worktree names its directory under .sdd/worktrees.
func groupsNext(feature, worktree string, groups []state.GroupState) string {
	for _, g := range groups {
		switch g.Status {
		case workflow.GroupApproved:
			continue
		case workflow.GroupAwaitingReview:
			return fmt.Sprintf("review %s with `/sdd review %s`, then `/sdd approve %s` or `/sdd revise %s <what to change>`", g.ID, g.ID, g.ID, g.ID)
		case workflow.GroupFailed:
			return fmt.Sprintf("%s failed verification: inspect .sdd/worktrees/%s, then give the agent guidance with `/sdd revise %s <guidance>`", g.ID, worktree, g.ID)
		case workflow.GroupInProgress:
			return fmt.Sprintf("continue %s with your agent (%s)", g.ID, Skill("implement", feature))
		}
		return fmt.Sprintf("start %s with your agent (%s)", g.ID, Skill("implement", feature))
	}
	return fmt.Sprintf("continue with your agent (%s)", Skill("implement", feature))
}

// changeNext is the next step of the feature's open fix or amendment.
func (f *Feature) changeNext(c *state.Change) string {
	n := f.Name
	switch c.Phase {
	case workflow.ChangeDrafting:
		if c.Kind == state.Fix {
			return fmt.Sprintf("review %s, then the user approves the fix with `/sdd approve %s`", FixRel(n, c.ID), c.ID)
		}
		return f.amendmentNext(c)
	case workflow.ChangeApproved:
		return fmt.Sprintf("start %s with %s (creates the worktree and branch sdd/%s-%s)", c.ID, Skill("implement", n), n, c.ID)
	case workflow.Implementing:
		return groupsNext(n, n+"-"+c.ID, c.Groups)
	case workflow.Implemented:
		return fmt.Sprintf("run `/sdd validate %s` (validates %s: integration tests and every consistency check)", n, c.ID)
	case workflow.Validated:
		return fmt.Sprintf("merge %s with `/sdd merge %s` (into the branch checked out in the project; removes its worktree)", c.ID, n)
	}
	return fmt.Sprintf("%s %s is %s", c.Kind, c.ID, c.Phase)
}
