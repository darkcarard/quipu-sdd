package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/app"
	"github.com/darkcarard/quipu-sdd/internal/decision"
)

const decisionUsage = `sdd decision new adr|dar "<title>" [--dar DAR-###] [--supersedes ADR-###[,ADR-###]] | list`

// runDecision handles the project's decisions (ADR, DAR). Accepting an ADR is
// `sdd approve ADR-###`, a human-only command.
func (a *App) runDecision(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return a.usageErr(decisionUsage)
	}
	fs := a.newFlagSet("decision " + args[0])
	dar := fs.String("dar", "", "new adr: the DAR it resolves")
	supersedes := fs.String("supersedes", "", "new adr: the accepted ADRs it replaces, comma-separated")
	pos, err := parseArgs(fs, args[1:])
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	switch {
	case args[0] == "new" && len(pos) >= 2 && (strings.EqualFold(pos[0], "adr") || strings.EqualFold(pos[0], "dar")):
		opts := decision.NewOptions{DAR: strings.TrimSpace(*dar)}
		for _, id := range strings.Split(*supersedes, ",") {
			if id = strings.TrimSpace(id); id != "" {
				opts.Supersedes = append(opts.Supersedes, id)
			}
		}
		r, err := p.NewDecision(ctx, pos[0], strings.Join(pos[1:], " "), opts)
		if err != nil {
			return err
		}
		fmt.Fprint(a.Stdout, app.FormatDecisionCreated(r))
	case args[0] == "list" && len(pos) == 0:
		s, err := p.Decisions()
		if err != nil {
			return err
		}
		fmt.Fprint(a.Stdout, app.FormatDecisions(s))
		if n, _ := s.Check().Count(); n > 0 {
			return errFailed
		}
	default:
		return a.usageErr(decisionUsage)
	}
	return nil
}

func (a *App) approveDecision(ctx context.Context, p *app.App, id string) error {
	r, err := p.ApproveDecision(ctx, id)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatDecisionApproved(r))
	return nil
}
