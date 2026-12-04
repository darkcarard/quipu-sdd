package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/decide"
	"github.com/darkcarard/quipu-sdd/internal/decision"
	"github.com/darkcarard/quipu-sdd/internal/diag"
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
func (a *App) NewDecision(ctx context.Context, kind, title string, opts decide.NewOptions) (*decision.Record, error) {
	e, err := a.decisionEnv(ctx)
	if err != nil {
		return nil, err
	}
	k := decision.Kind(strings.ToUpper(kind))
	var r *decision.Record
	err = a.withLock(decisionsLock, func() error {
		r, err = decide.New(e, k, title, opts)
		return err
	})
	return r, err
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
func FormatDecisionCreated(r *decision.Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "created  %s (%s)\n", r.Rel, r.ID)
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
