// Package decide creates and accepts the project's decisions (package
// decision reads them): the agent drafts ADRs and DARs, and a person accepts
// an ADR.
package decide

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/decision"
	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/markdown"
	"github.com/darkcarard/quipu-sdd/internal/spec"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/templates"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

var (
	// ErrHumanOnly is returned when an agent approves.
	ErrHumanOnly = feature.ErrHumanOnly
	// ErrAlreadyApproved is returned for an accepted ADR unchanged since.
	ErrAlreadyApproved = feature.ErrAlreadyApproved
	// ErrBlocked is returned when the ADR or its links have errors.
	ErrBlocked = feature.ErrBlocked
)

// Env is what every operation needs.
type Env struct {
	Layout state.Layout
	Who    feature.Identity
	Now    time.Time
}

func (e Env) record(action string, ids []string, detail string) {
	jr, err := journal.Open(decision.JournalFile(e.Layout))
	if err != nil {
		return
	}
	_, _ = jr.Append(journal.Event{Actor: e.Who.Actor(), Via: e.Who.Via, Action: action, Status: journal.Info, IDs: ids, Detail: detail})
}

// NewOptions are the links of a new
type NewOptions struct {
	// DAR is the analysis a new ADR resolves (ADR only).
	DAR string
	// Supersedes lists the accepted ADRs a new ADR replaces (ADR only).
	Supersedes []string
}

// New creates a decision file from its template with the next ID. Anyone,
// the agent included, may create one: an ADR starts as proposed.
func New(e Env, kind decision.Kind, title string, opts NewOptions) (*decision.Record, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return nil, errors.New("a decision needs a one-line title")
	}
	if kind != decision.ADR && kind != decision.DAR {
		return nil, fmt.Errorf("unknown decision kind %q: adr or dar", kind)
	}
	s, err := decision.Load(e.Layout)
	if err != nil {
		return nil, err
	}
	if kind == decision.DAR && (opts.DAR != "" || len(opts.Supersedes) > 0) {
		return nil, errors.New("dar and supersedes belong to an ADR")
	}
	if opts.DAR != "" {
		d, ok := s.Get(opts.DAR)
		if !ok || d.Kind != decision.DAR {
			return nil, fmt.Errorf("%w: %s", decision.ErrNotFound, opts.DAR)
		}
		if d.ADR != "" {
			return nil, fmt.Errorf("%s already resolved into %s", d.ID, d.ADR)
		}
	}
	for _, id := range opts.Supersedes {
		o, ok := s.Get(id)
		if !ok || o.Kind != decision.ADR {
			return nil, fmt.Errorf("%w: %s", decision.ErrNotFound, id)
		}
		if o.Status != decision.Accepted {
			return nil, fmt.Errorf("%s is %s: only an accepted ADR can be superseded", id, o.Status)
		}
	}
	id := s.Next(kind, InlineADRs(e.Layout)...)
	slug, err := feature.Slugify(title)
	if err != nil {
		slug = strings.ToLower(string(kind))
	}
	name := templates.ADR
	if kind == decision.DAR {
		name = templates.DAR
	}
	tpl, err := template(e.Layout, name)
	if err != nil {
		return nil, err
	}
	content := templates.Render(tpl, map[string]string{
		"id": id, "title": title, "date": e.Now.Format("2006-01-02"),
		"dar": opts.DAR, "supersedes": strings.Join(opts.Supersedes, ", "),
	})
	rel := decision.RelDir + "/" + id + "-" + slug + ".md"
	path := filepath.Join(e.Layout.Root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("%s already exists", rel)
	}
	if err := state.WriteFileAtomic(path, []byte(content), 0o644); err != nil {
		return nil, err
	}
	e.record("decision.new", []string{id}, title)
	r := decision.Parse(rel, []byte(content))
	r.Path = path
	return r, nil
}

func template(l state.Layout, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(l.TemplatesDir(), name))
	if err == nil {
		return string(b), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return templates.Get(name)
}

// Approved is the result of Approve.
type Approved struct {
	ID    string
	Title string
	// Erratum: an accepted ADR approved again after a wording fix (or a
	// deprecation).
	Erratum bool
	// Superseded are the ADRs this one replaced, now marked superseded.
	Superseded []string
	// DAR is the analysis now marked as resolved into this ADR.
	DAR string
	// Commit is the commit of the records on the checkout's branch ("" if none).
	Commit string
	// Note explains a commit that could not be made; the approval stands.
	Note     string
	Warnings diag.List
}

// Approve accepts an ADR: a person's  It refuses while the ADR or its
// links have errors, marks the ADRs it supersedes and its DAR, records the
// approval with the file's hash, and commits the decision files and records on
// the checkout's branch. An accepted ADR edited since its approval is approved
// again as an erratum. Human-only.
func Approve(ctx context.Context, e Env, id string) (Approved, error) {
	out := Approved{ID: id}
	if e.Who.Agent != "" {
		return out, ErrHumanOnly
	}
	s, err := decision.Load(e.Layout)
	if err != nil {
		return out, err
	}
	r, ok := s.Get(id)
	if !ok {
		return out, fmt.Errorf("%w: %s (decisions live in %s)", decision.ErrNotFound, id, decision.RelDir)
	}
	if r.Kind == decision.DAR {
		return out, fmt.Errorf("%s is an analysis and is not approved: approve the ADR it resolves into", id)
	}
	prev, approved := s.State.Approvals[id]
	switch {
	case approved && prev.Hash == r.Hash:
		return out, fmt.Errorf("%w: %s is %s", ErrAlreadyApproved, id, r.Status)
	case approved && r.Status != decision.Accepted && r.Status != decision.Deprecated:
		return out, fmt.Errorf("%s is %s: only an accepted ADR may be corrected (or deprecated)", id, r.Status)
	case !approved && r.Status != decision.Proposed:
		return out, fmt.Errorf("%s is %s: only a proposed ADR can be accepted; set its status back to proposed", id, r.Status)
	}
	out.Erratum, out.Title = approved, r.Title

	// Accept in memory first, so the checks see the result.
	content := r.Content
	if !approved {
		if content, err = markdown.SetFrontmatter(content, "status", decision.Accepted); err != nil {
			return out, fmt.Errorf("%s: %w", r.Rel, err)
		}
	}
	changed := map[string][]byte{r.ID: content}
	if !approved {
		for _, sid := range r.Supersedes {
			o, ok := s.Get(sid)
			if !ok || o.Kind != decision.ADR {
				continue // reported by the checks below
			}
			if o.Status != decision.Accepted {
				return out, fmt.Errorf("%s supersedes %s, which is %s: only an accepted ADR can be superseded", id, sid, o.Status)
			}
			c, err := markdown.SetFrontmatter(o.Content, "status", decision.Superseded)
			if err == nil {
				c, err = markdown.SetFrontmatter(c, "superseded_by", id)
			}
			if err != nil {
				return out, fmt.Errorf("%s: %w", o.Rel, err)
			}
			changed[o.ID] = c
			out.Superseded = append(out.Superseded, sid)
		}
		if d, ok := s.Get(r.DAR); ok && d.Kind == decision.DAR && d.ADR == "" {
			c, err := markdown.SetFrontmatter(d.Content, "adr", id)
			if err != nil {
				return out, fmt.Errorf("%s: %w", d.Rel, err)
			}
			changed[d.ID] = c
			out.DAR = d.ID
		}
	}
	for cid, c := range changed {
		o, _ := s.Get(cid)
		n := decision.Parse(o.Rel, c)
		n.Path = o.Path
		*o = *n
	}
	now := decision.Approval{Hash: r.Hash, By: e.Who.String(), At: e.Now.UTC()}
	if approved {
		now.Errata = prev.Errata + 1
	}
	s.State.Approvals[id] = now
	for _, sid := range out.Superseded {
		a := s.State.Approvals[sid]
		o, _ := s.Get(sid)
		a.Hash = o.Hash
		s.State.Approvals[sid] = a
	}
	var errs, warns diag.List
	if len(r.Empty) > 0 {
		errs = append(errs, diag.Diagnostic{Severity: diag.Error, File: r.Rel,
			Message: fmt.Sprintf("empty sections (## %s): fill them in before accepting it", strings.Join(r.Empty, ", ## "))})
	}
	for _, d := range s.Check() {
		if d.File == r.Rel && strings.HasPrefix(d.Message, "section ## ") && strings.HasSuffix(d.Message, " is empty") {
			continue // reported above as one error
		}
		if !touches(d, s, changed) {
			continue
		}
		if d.Severity == diag.Error {
			errs = append(errs, d)
		} else {
			warns = append(warns, d)
		}
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("%w:\n%s", ErrBlocked, render(errs))
	}
	out.Warnings = warns

	for cid, c := range changed {
		o, _ := s.Get(cid)
		if err := state.WriteFileAtomic(o.Path, c, 0o644); err != nil {
			return out, err
		}
	}
	if err := s.SaveState(); err != nil {
		return out, err
	}
	action, detail := "decision.approve", r.Title
	if out.Erratum {
		action, detail = "decision.erratum", fmt.Sprintf("%s (%s)", r.Title, r.Status)
	}
	if len(out.Superseded) > 0 {
		detail += "; supersedes " + strings.Join(out.Superseded, ", ")
	}
	e.record(action, append([]string{id}, out.Superseded...), detail)

	paths := []string{filepath.ToSlash(filepath.Join(".sdd", "decisions"))}
	for cid := range changed {
		o, _ := s.Get(cid)
		paths = append(paths, o.Rel)
	}
	msg := fmt.Sprintf("sdd(decisions): accept %s %s", id, r.Title)
	if out.Erratum {
		msg = fmt.Sprintf("sdd(decisions): erratum %s %s", id, r.Title)
	}
	sha, err := workspace.Git{Dir: e.Layout.Root}.CommitPaths(ctx, msg, paths...)
	switch {
	case errors.Is(err, workspace.ErrNotRepo):
	case err != nil:
		out.Note = fmt.Sprintf("the records were not committed (%v): commit %s yourself", err, strings.Join(paths, ", "))
	default:
		out.Commit = sha
	}
	return out, nil
}

// touches reports whether d is about a file this approval changes, or names
// one of its IDs: other decisions' problems do not block it.
func touches(d diag.Diagnostic, s *decision.Set, changed map[string][]byte) bool {
	for id := range changed {
		if o, ok := s.Get(id); ok && d.File == o.Rel {
			return true
		}
		if strings.Contains(d.Message, id) {
			return true
		}
	}
	return false
}

func render(ds diag.List) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "  %s\n", d)
	}
	return strings.TrimRight(b.String(), "\n")
}

// InlineADRs returns the ADR IDs that technical specs written before v0.8
// define inline (### ADR-###), in every feature. Project ADRs are numbered
// after them, so an ID names a single decision in the project.
func InlineADRs(l state.Layout) []string {
	names, err := feature.List(l)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(l.SpecDir(n), "technical.md"))
		if err != nil {
			continue
		}
		if t, _ := spec.ParseTechnical(b); t != nil {
			out = append(out, t.IDs()...)
		}
	}
	return out
}
