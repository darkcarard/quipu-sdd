package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/decide"
	"github.com/darkcarard/quipu-sdd/internal/decision"
	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
)

// decisionsLock serializes every change to the project's decisions.
const decisionsLock = "decisions"

// IsDecisionID reports whether arg names a decision (ADR-012, DAR-003).
func IsDecisionID(arg string) bool { return decision.IsID(arg) }

func (a *App) decisionEnv(ctx context.Context) (decide.Env, error) {
	who, err := a.identity(ctx)
	if err != nil {
		return decide.Env{}, err
	}
	return decide.Env{Layout: a.Layout, Who: who, Now: a.now()}, nil
}

// Decisions loads the project's decisions.
func (a *App) Decisions() (*decision.Set, error) { return decision.Load(a.Layout) }

// NewDecision creates an ADR or a DAR from its template with the next ID.
func (a *App) NewDecision(ctx context.Context, kind, title string, opts decide.NewOptions) (CreatedDecision, error) {
	e, err := a.decisionEnv(ctx)
	if err != nil {
		return CreatedDecision{}, err
	}
	k := decision.Kind(strings.ToUpper(kind))
	var r *decision.Record
	err = a.withLock(decisionsLock, func() error {
		r, err = decide.New(e, k, title, opts)
		return err
	})
	if err != nil {
		return CreatedDecision{}, err
	}
	out := CreatedDecision{Record: r}
	if k == decision.ADR {
		// Say why the number skipped ahead, so nobody wonders where the
		// earlier ones went.
		highest := ""
		for _, id := range decide.InlineADRs(a.Layout) {
			if id < r.ID && id > highest {
				highest = id
			}
		}
		if set, err := decision.Load(a.Layout); err == nil && highest != "" {
			project := "" // the highest project ADR before this one
			for _, o := range set.Records {
				if o.Kind == decision.ADR && o.ID < r.ID && o.ID > project {
					project = o.ID
				}
			}
			if highest > project {
				out.Skipped = highest
			}
		}
	}
	return out, nil
}

// CreatedDecision is a new decision record and, for an ADR numbered after
// the ADRs older technical specs define inline, the highest of those.
type CreatedDecision struct {
	*decision.Record
	Skipped string
}

// ApproveDecision accepts an ADR (human-only).
func (a *App) ApproveDecision(ctx context.Context, id string) (decide.Approved, error) {
	e, err := a.decisionEnv(ctx)
	if err != nil {
		return decide.Approved{}, err
	}
	var r decide.Approved
	err = a.withLock(decisionsLock, func() error {
		r, err = decide.Approve(ctx, e, id)
		return err
	})
	return r, err
}

// FormatDecisionCreated is the result of creating a decision.
func FormatDecisionCreated(r CreatedDecision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "created  %s (%s)\n", r.Rel, r.ID)
	if r.Skipped != "" {
		fmt.Fprintf(&b, "note: numbered after %s, the highest ADR an older technical spec defines inline, so an ID names one decision in the project\n", r.Skipped)
	}
	if r.Kind == decision.ADR {
		fmt.Fprintf(&b, "\nNext: fill in Context, Decision and Consequences; the user accepts it with `/sdd approve %s`.\n", r.ID)
	} else {
		fmt.Fprintf(&b, "\nNext: fill in the analysis, then draft the ADR the user chooses with `dar: %s`.\n", r.ID)
	}
	return b.String()
}

// FormatDecisions lists the decisions and their problems.
func FormatDecisions(s *decision.Set) string {
	if len(s.Records) == 0 {
		return "no decisions (" + decision.RelDir + "/ is empty)\n"
	}
	var b strings.Builder
	for _, r := range s.Records {
		status := r.Status
		if r.Kind == decision.DAR {
			status = "analysis"
			if r.ADR != "" {
				status = "→ " + r.ADR
			}
		}
		if r.Kind == decision.ADR && r.SupersededBy != "" {
			status += " by " + r.SupersededBy
		}
		fmt.Fprintf(&b, "%-8s %-14s %s\n", r.ID, status, r.Title)
	}
	if p := s.Pending(); len(p) > 0 {
		var ids []string
		for _, r := range p {
			ids = append(ids, r.ID)
		}
		fmt.Fprintf(&b, "\nAwaiting your approval: %s (`/sdd approve <ID>`)\n", strings.Join(ids, ", "))
	}
	if ds := s.Check(); len(ds) > 0 {
		b.WriteString("\n")
		for _, d := range ds {
			fmt.Fprintln(&b, d)
		}
		if n, _ := ds.Count(); n > 0 {
			fmt.Fprintf(&b, "%d error(s)\n", n)
		}
	}
	return b.String()
}

// FormatDecisionApproved is the result of accepting an ADR.
func FormatDecisionApproved(r decide.Approved) string {
	var b strings.Builder
	if r.Erratum {
		fmt.Fprintf(&b, "approved %s again (erratum)\n", r.ID)
	} else {
		fmt.Fprintf(&b, "accepted %s\n", r.ID)
	}
	if len(r.Superseded) > 0 {
		fmt.Fprintf(&b, "superseded %s\n", strings.Join(r.Superseded, ", "))
	}
	if r.DAR != "" {
		fmt.Fprintf(&b, "resolved %s → %s\n", r.DAR, r.ID)
	}
	if r.Commit != "" {
		fmt.Fprintf(&b, "committed the decision records (%s)\n", ShortSHA(r.Commit))
	}
	for _, d := range r.Warnings {
		fmt.Fprintln(&b, d)
	}
	if r.Note != "" {
		fmt.Fprintf(&b, "note: %s\n", r.Note)
	}
	if !r.Erratum {
		fmt.Fprintf(&b, "\nNext: technical specs can rely on it: `- %s: %s` under ## Decisions\n", r.ID, r.Title)
	}
	return b.String()
}

// DecisionDiags lints every decision (for sync check).
func (a *App) DecisionDiags() (diag.List, error) {
	s, err := decision.Load(a.Layout)
	if err != nil {
		return nil, err
	}
	return s.Check(), nil
}

// decideGuide is the decisions guide followed by the project's decisions, so
// the agent reuses an accepted ADR instead of deciding again.
func (a *App) decideGuide() (string, error) {
	b, err := guides.ReadFile("guides/decide.md")
	if err != nil {
		return "", err
	}
	set, err := decision.Load(a.Layout)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.Write(b)
	sb.WriteString("\n## Project decisions\n\n")
	if len(set.Records) == 0 {
		sb.WriteString("None yet.\n")
	}
	for _, r := range set.Records {
		status := r.Status
		if r.Kind == decision.DAR {
			status = "analysis"
			if r.ADR != "" {
				status += " → " + r.ADR
			}
		}
		fmt.Fprintf(&sb, "- %s (%s): %s\n", r.ID, status, r.Title)
	}
	return sb.String(), nil
}

// FormatPendingDecisions lists the ADRs awaiting the user's approval, for the
// project overview ("" when none).
func FormatPendingDecisions(s *decision.Set) string {
	var sb strings.Builder
	for _, r := range s.Pending() {
		if sb.Len() == 0 {
			sb.WriteString("\nDecisions awaiting your approval:\n")
		}
		what := "proposed"
		if r.Status != decision.Proposed {
			what = "edited after acceptance (erratum)"
		}
		fmt.Fprintf(&sb, "  %-8s %s: %s\n           Next: /sdd approve %s\n", r.ID, what, r.Title, r.ID)
	}
	return sb.String()
}

// TraceDecision follows a project decision: its status and approval, its
// analysis or the ADR it resolved into, the supersession chain, and the
// features whose technical spec references it. Features that still define
// the same ID inline (pre-v0.8) are traced by Trace.
func (a *App) TraceDecision(ctx context.Context, id string) (string, bool, error) {
	set, err := decision.Load(a.Layout)
	if err != nil {
		return "", false, err
	}
	r, ok := set.Get(id)
	if !ok {
		return "", false, nil
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s  %s  (%s)\n", r.ID, r.Title, r.Rel)
	var rows [][2]string
	title := func(id string) string {
		if o, ok := set.Get(id); ok {
			return id + " " + o.Title
		}
		return id + " (missing)"
	}
	if r.Kind == decision.ADR {
		status := r.Status
		if ap, ok := set.State.Approvals[r.ID]; ok {
			status += fmt.Sprintf(", approved by %s on %s", ap.By, ap.At.Format("2006-01-02"))
			if ap.Errata > 0 {
				status += fmt.Sprintf(" (%d errata)", ap.Errata)
			}
		}
		rows = append(rows, [2]string{"status", status})
		if r.DAR != "" {
			rows = append(rows, [2]string{"analysis", title(r.DAR)})
		}
		for _, s := range r.Supersedes {
			rows = append(rows, [2]string{"supersedes", title(s)})
		}
		if r.SupersededBy != "" {
			rows = append(rows, [2]string{"superseded", "by " + title(r.SupersededBy)})
		}
		var uses []string
		names, _ := feature.List(a.Layout)
		for _, n := range names {
			f, err := feature.Load(a.Layout, a.Config, n)
			if err != nil || f.Technical == nil {
				continue
			}
			for _, ref := range f.Technical.ProjectADRs() {
				if ref.ID == r.ID {
					uses = append(uses, fmt.Sprintf("%s (%s:%d)", n, f.Files[workflow.Technical].Rel, ref.Line))
				}
			}
		}
		if len(uses) == 0 {
			uses = []string{"none yet"}
		}
		rows = append(rows, [2]string{"features", strings.Join(uses, ", ")})
	} else {
		resolved := "not yet: no ADR chosen"
		if r.ADR != "" {
			resolved = title(r.ADR)
		}
		rows = append(rows, [2]string{"resolved", resolved})
	}
	for i, row := range rows {
		branch := "├─"
		if i == len(rows)-1 {
			branch = "└─"
		}
		fmt.Fprintf(&sb, "  %s %-11s %s\n", branch, row[0]+":", row[1])
	}
	return sb.String(), true, nil
}

// TraceAny traces a decision ID (with any feature that still defines the same
// ADR inline) or, for any other ID, delegates to Trace.
func (a *App) TraceAny(ctx context.Context, id string) (string, error) {
	if !decision.IsID(id) {
		entries, err := a.Trace(ctx, id)
		return FormatTrace(entries), err
	}
	out, found, err := a.TraceDecision(ctx, id)
	if err != nil {
		return "", err
	}
	entries, terr := a.Trace(ctx, id)
	switch {
	case terr == nil && found:
		return out + "\nDefined inline by older technical specs:\n" + FormatTrace(entries), nil
	case terr == nil:
		return FormatTrace(entries), nil
	case found:
		return out, nil
	}
	return "", fmt.Errorf("%s is not a project decision (%s/) nor defined in any feature spec", id, decision.RelDir)
}

// ProjectStatus is the project overview's tail: open quick changes and the
// decisions awaiting approval.
func (a *App) ProjectStatus() (string, error) {
	qs, err := a.QuickList()
	if err != nil {
		return "", err
	}
	set, err := decision.Load(a.Layout)
	if err != nil {
		return "", err
	}
	return FormatOpenQuick(qs) + FormatPendingDecisions(set), nil
}
