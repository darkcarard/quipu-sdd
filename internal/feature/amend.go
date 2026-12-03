package feature

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/plan"
	"github.com/darkcarard/quipu-sdd/internal/spec"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
)

// Amending returns the feature's open amendment, or nil.
func (f *Feature) Amending() *state.Change {
	if c := f.State.OpenChange(); c != nil && c.Kind == state.Amendment {
		return c
	}
	return nil
}

// OpenAmendment opens amendment A# of a merged feature: it records the IDs and
// plan groups approved so far and appends its section to plan.md. While it is
// open, the specs may add IDs and retire others, and the plan gains the
// amendment's groups; the usual approvals (functional, technical, plan)
// approve the change.
func (f *Feature) OpenAmendment(title string, who Identity, now time.Time) (*state.Change, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, fmt.Errorf("an amendment needs a title: one line that names the change of behavior")
	}
	if err := f.changeable(state.Amendment); err != nil {
		return nil, err
	}
	if f.Plan == nil || f.Functional == nil {
		return nil, fmt.Errorf("%s has no plan or functional spec to amend", f.Name)
	}
	// Edits to the specs may already be made (they become the amendment's
	// delta), but the amendment starts from the approved versions.
	if f.Statuses[workflow.Plan] == workflow.StatusModified {
		return nil, fmt.Errorf("%s has an unapproved edit to plan.md: approve it as an erratum (`%s`) or revert it before opening an amendment",
			f.Name, ApproveCommand(f.Name, workflow.Plan))
	}
	base := f.approvedFunctional()
	if base == nil {
		return nil, fmt.Errorf("the approved version of %s's functional spec is not the last committed one: commit or revert the edits to %s before opening an amendment",
			f.Name, f.Files[workflow.Functional].Rel)
	}
	id := f.State.NextChangeID(state.Amendment)
	file := f.Files[workflow.Plan]
	section := fmt.Sprintf("\n## Amendment %s: %s\n- motivation: <!-- why the behavior changes, and why it is not a fix or a new feature -->\n", id, title)
	content := strings.TrimRight(string(file.Content), "\n") + "\n" + section
	if err := state.WriteFileAtomic(file.Path, []byte(content), 0o644); err != nil {
		return nil, err
	}
	c := state.Change{ID: id, Kind: state.Amendment, Title: title, Phase: workflow.ChangeDrafting,
		OpenedBy: who.String(), OpenedAt: now.UTC(),
		BaseIDs: base.IDs(), BaseActive: base.Active(spec.KindFR, spec.KindNFR, spec.KindAC), Frozen: groupSignatures(f.Plan.Groups),
		BaseTexts: textHashes(base)}
	f.State.Changes = append(f.State.Changes, c)
	if err := f.SaveState(); err != nil {
		return nil, err
	}
	if err := f.reload(); err != nil {
		return nil, err
	}
	_ = f.record(journal.Event{Actor: who.Actor(), Via: who.Via, Phase: string(f.Phase), Action: "amend.open", Status: journal.Info,
		IDs: []string{id}, Detail: title})
	return f.State.Change(id), nil
}

// groupSignatures describes groups by their IDs, tasks and covered IDs, so an
// amendment can check that the groups approved before it did not change.
// Covered IDs in skip (those the amendment retires) are left out: an earlier
// task may stop covering them.
func groupSignatures(groups []plan.Group, skip ...string) []string {
	var out []string
	for _, g := range groups {
		sig := g.ID + ":"
		for _, t := range g.Tasks {
			var covers []string
			for _, id := range t.Covers {
				if !slices.Contains(skip, id) {
					covers = append(covers, id)
				}
			}
			sig += fmt.Sprintf(" %s[%s]", t.ID, strings.Join(covers, ","))
		}
		out = append(out, sig)
	}
	return out
}

// frozenSignatures is c.Frozen without the IDs in skip.
func frozenSignatures(frozen, skip []string) []string {
	var out []string
	for _, sig := range frozen {
		for _, id := range skip {
			sig = strings.NewReplacer("["+id+",", "[", ","+id+",", ",", ","+id+"]", "]", "["+id+"]", "[]").Replace(sig)
		}
		out = append(out, sig)
	}
	return out
}

// AmendmentDelta returns the IDs the open amendment adds to the functional
// spec, the ones it retires and the ones whose text it changes.
func (f *Feature) AmendmentDelta() (added, retired, changed []string) {
	c := f.Amending()
	if c == nil || f.Functional == nil {
		return nil, nil, nil
	}
	retiredNow := map[string]bool{}
	for _, id := range f.Functional.IDs() {
		if !slices.Contains(c.BaseIDs, id) {
			added = append(added, id)
		}
	}
	active := f.Functional.Active(spec.KindFR, spec.KindNFR, spec.KindAC)
	for _, id := range c.BaseActive {
		if !slices.Contains(active, id) {
			retired = append(retired, id)
			retiredNow[id] = true
		}
	}
	for _, id := range changedIDs(f.baseTexts(c), f.Functional) {
		if !retiredNow[id] {
			changed = append(changed, id)
		}
	}
	return added, retired, changed
}

// DeltaText describes the open amendment's delta for approval output.
func (f *Feature) DeltaText() string {
	c := f.Amending()
	if c == nil {
		return ""
	}
	added, retired, changed := f.AmendmentDelta()
	var sb strings.Builder
	sb.WriteString(f.DeltaSummary())
	switch {
	case len(added)+len(retired)+len(changed) == 0:
		sb.WriteString(": no requirement or criterion changes, so this edit is not an amendment")
	case len(added)+len(retired) == 0:
		fmt.Fprintf(&sb, ": it adds and retires no IDs, but the new wording changes what %s requires. If its code already does that, give %s no plan groups: approving the plan closes it as spec-only", f.Name, c.ID)
	default:
		fmt.Fprintf(&sb, ": what %s requires changes. Its plan groups go under \"## Amendment %s\" (none if the code already does it: approving the plan then closes it as spec-only)", f.Name, c.ID)
	}
	fmt.Fprintf(&sb, ". If the meaning should stay the same, it is an erratum, not an amendment: drop %s with `sdd amend drop %s %s` and remove its section from plan.md", c.ID, f.Name, c.ID)
	return sb.String()
}

// baseTexts returns the text hashes the amendment started from. Amendments
// opened before they were recorded fall back to the approved functional spec
// while the amendment has not approved its own version yet.
func (f *Feature) baseTexts(c *state.Change) map[string]string {
	if c.BaseTexts != nil {
		return c.BaseTexts
	}
	if f.Statuses[workflow.Functional] != workflow.StatusApproved {
		return f.approvedTexts()
	}
	return nil
}

// DeltaSummary is "amendment A1 changes FR-001 and adds AC-004", or "".
func (f *Feature) DeltaSummary() string {
	c := f.Amending()
	if c == nil {
		return ""
	}
	added, retired, changed := f.AmendmentDelta()
	var parts []string
	if len(changed) > 0 {
		parts = append(parts, "rewords "+strings.Join(changed, ", "))
	}
	if len(added) > 0 {
		parts = append(parts, "adds "+strings.Join(added, ", "))
	}
	if len(retired) > 0 {
		parts = append(parts, "retires "+strings.Join(retired, ", "))
	}
	if len(parts) == 0 {
		parts = append(parts, "rewords, adds and retires no IDs")
	}
	return fmt.Sprintf("amendment %s %s", c.ID, strings.Join(parts, " and "))
}

// lintAmendment checks the plan of an open amendment: the groups approved
// before it are unchanged, it has between one and limits.amend_max_groups
// groups, every ID it adds is covered by one of its tasks, and every ID it
// retires is listed in some task's `retires:` (a warning).
func (f *Feature) lintAmendment() diag.List {
	c := f.Amending()
	if c == nil || f.Plan == nil {
		return nil
	}
	var ds diag.List
	var before, mine []plan.Group
	for _, g := range f.Plan.Groups {
		if g.Amendment == c.ID {
			mine = append(mine, g)
		} else {
			before = append(before, g)
		}
	}
	if !slices.Contains(amendmentIDs(f.Plan), c.ID) {
		ds.Errorf(0, "the section \"## Amendment %s: %s\" is missing: the amendment's groups go under it", c.ID, c.Title)
		return ds
	}
	added, retired, _ := f.AmendmentDelta()
	if sig, frozen := groupSignatures(before, retired...), frozenSignatures(c.Frozen, retired); !slices.Equal(sig, frozen) {
		ds.Errorf(0, "the groups approved before amendment %s changed: an amendment only adds groups under its own section, and may only drop the IDs it retires from earlier tasks' covers (approved: %s; now: %s)",
			c.ID, strings.Join(frozen, ";"), strings.Join(sig, ";"))
	}
	limit := f.Config.Limits.AmendMaxGroups
	if limit == 0 {
		limit = 2
	}
	switch {
	case len(mine) == 0:
		ds.Warnf(0, "amendment %s has no groups: approving the plan closes it as spec-only, which says the code already does what the specs now say. If the code must change, add its groups under its section, numbered after the last group", c.ID)
	case len(mine) > limit:
		ds.Errorf(0, "amendment %s has %d groups (limit %d, limits.amend_max_groups): too big for an amendment; make it a new feature with `depends_on: [%s]`",
			c.ID, len(mine), limit, f.Name)
	}
	covered := (&plan.Plan{Groups: mine}).Covered()
	for _, id := range added {
		if k := spec.KindOf(id); (k == spec.KindFR || k == spec.KindAC) && len(covered[id]) == 0 {
			ds.Errorf(0, "%s is added by amendment %s but none of its tasks covers it", id, c.ID)
		}
	}
	retiredBy := map[string]bool{}
	for _, g := range mine {
		for _, t := range g.Tasks {
			for _, id := range t.Retires {
				retiredBy[id] = true
			}
		}
	}
	for _, id := range retired {
		if !retiredBy[id] {
			ds.Warnf(0, "%s is retired by amendment %s but no task lists it in `retires:`: its code and tests stay as they are", id, c.ID)
		}
	}
	return ds
}

func amendmentIDs(p *plan.Plan) []string {
	var out []string
	for _, a := range p.Amendments {
		out = append(out, a.ID)
	}
	return out
}

// AmendmentPlan returns the groups of amendment id, as a plan.
func (f *Feature) AmendmentPlan(id string) *plan.Plan {
	p := &plan.Plan{}
	if f.Plan == nil {
		return p
	}
	for _, g := range f.Plan.Groups {
		if g.Amendment == id {
			p.Groups = append(p.Groups, g)
		}
	}
	return p
}

// amendmentNext is the next step of an amendment being drafted.
func (f *Feature) amendmentNext(c *state.Change) string {
	var pending []string
	for _, a := range workflow.Artifacts() {
		if f.Statuses[a] != workflow.StatusApproved {
			pending = append(pending, "`"+ApproveCommand(f.Name, a)+"`")
		}
	}
	msg := fmt.Sprintf("amendment %s: describe the change in the specs (changed text, new IDs, retired ones struck through with ~~) and add its groups under \"## Amendment %s\" in specs/%s/plan.md (none if the code already does it: a spec-only amendment), with your agent (%s)",
		c.ID, c.ID, f.Name, Skill("sdd-change", f.Name))
	if len(pending) > 0 {
		msg += "; then the user approves, in order: " + strings.Join(pending, ", ")
	}
	return msg
}
