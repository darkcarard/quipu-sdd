package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/implement"
)

// FixCreated is the result of NewFix.
type FixCreated struct {
	Feature string   `json:"feature"`
	ID      string   `json:"id"`
	File    string   `json:"file"`
	Anchors []string `json:"anchors"`
	Next    string   `json:"next"`
}

// NewFix opens a fix of a merged or baseline feature, anchored to the
// acceptance criteria the code does not meet, and writes its record.
func (a *App) NewFix(ctx context.Context, arg string, anchors []string, title string) (FixCreated, error) {
	name, err := a.Resolve(arg)
	if err != nil {
		return FixCreated{}, err
	}
	who, err := a.identity(ctx)
	if err != nil {
		return FixCreated{}, err
	}
	var out FixCreated
	err = a.withLock(name, func() error {
		f, err := feature.Load(a.Layout, a.Config, name)
		if err != nil {
			return err
		}
		c, rel, err := f.NewFix(anchors, title, who, a.now())
		if err != nil {
			return err
		}
		out = FixCreated{Feature: name, ID: c.ID, File: rel, Anchors: c.Anchors,
			Next: fmt.Sprintf("fill in Observed, Cause and Regression test in %s; then the user approves the fix with `sdd fix approve %s %s`", rel, name, c.ID)}
		return nil
	})
	return out, err
}

// Opened is the result of OpenAmendment.
type Opened struct {
	Feature string `json:"feature"`
	ID      string `json:"id"`
	Next    string `json:"next"`
}

// OpenAmendment opens an amendment of a merged feature and appends its
// section to the plan.
func (a *App) OpenAmendment(ctx context.Context, arg, title string) (Opened, error) {
	name, err := a.Resolve(arg)
	if err != nil {
		return Opened{}, err
	}
	who, err := a.identity(ctx)
	if err != nil {
		return Opened{}, err
	}
	var out Opened
	err = a.withLock(name, func() error {
		f, err := feature.Load(a.Layout, a.Config, name)
		if err != nil {
			return err
		}
		c, err := f.OpenAmendment(title, who, a.now())
		if err != nil {
			return err
		}
		out = Opened{Feature: name, ID: c.ID, Next: f.Next()}
		return nil
	})
	return out, err
}

// FixApproved is the result of ApproveFix.
type FixApproved struct {
	Feature         string
	ID              string
	File            string
	Anchors         []string
	Diagnostics     Report
	AlreadyApproved bool
	Commit          string // the commit of the records
	CommitNote      string // why they were not committed
	Next            string
}

// ApproveFix approves a fix record, and with it the classification of the
// change as a fix (human-only), and commits the feature's records.
func (a *App) ApproveFix(ctx context.Context, arg, id string) (FixApproved, error) {
	name, err := a.Resolve(arg)
	if err != nil {
		return FixApproved{}, err
	}
	who, err := a.identity(ctx)
	if err != nil {
		return FixApproved{}, err
	}
	id = strings.ToUpper(id)
	out := FixApproved{Feature: name, ID: id, File: feature.FixRel(name, id)}
	err = a.withLock(name, func() error {
		f, err := feature.Load(a.Layout, a.Config, name)
		if err != nil {
			return err
		}
		fx, ds, err := f.ApproveFix(id, who, a.now())
		out.Diagnostics = newReport(1, 1, ds)
		switch {
		case errors.Is(err, feature.ErrAlreadyApproved):
			out.AlreadyApproved = true
			return nil
		case err != nil:
			return err
		}
		out.Anchors, out.Next = fx.Anchors, f.Next()
		out.Commit, out.CommitNote = a.commitRecords(ctx, name, fmt.Sprintf("sdd(%s): approve fix %s", name, id))
		return nil
	})
	return out, err
}

// DropChange closes the feature's open fix or amendment id without merging
// it (human-only) and commits the feature's records.
func (a *App) DropChange(ctx context.Context, arg, kind, id string, force bool) (string, error) {
	name, err := a.Resolve(arg)
	if err != nil {
		return "", err
	}
	var msg string
	err = a.session(ctx, name, "", func(s *implement.Session) error {
		c := s.F.State.Change(id)
		if c == nil || c.Kind != kind || !c.Open() {
			return fmt.Errorf("%w: %s has no %s %s in progress", feature.ErrNoChange, name, kind, strings.ToUpper(id))
		}
		s.Change = c
		var err error
		if msg, err = implement.Drop(ctx, s, force); err != nil {
			return err
		}
		sha, note := a.commitRecords(ctx, name, fmt.Sprintf("sdd(%s): drop %s %s", name, kind, c.ID))
		msg += "\n" + strings.TrimSuffix(FormatRecords(sha, note), "\n")
		return nil
	})
	return msg, err
}
