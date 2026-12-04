// Package decision holds the project's decisions (docs/design/M10-M13.md, M11):
// Architecture Decision Records (ADR-###) and Decision Analysis and Resolution
// documents (DAR-###), one file each under specs/decisions/ in the project
// checkout. They are project-level: features on their branch read them from
// the checkout, and technical specs reference them. A DAR is analysis and is
// never approved; an ADR is accepted by a person, and an accepted ADR is not
// edited: a change of mind is a new ADR that supersedes it.
package decision

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/markdown"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
)

// Kind of decision record.
type Kind string

const (
	ADR Kind = "ADR"
	DAR Kind = "DAR"
)

// Statuses of an ADR. A DAR has none: it is resolved when it names its ADR.
const (
	Proposed   = "proposed"
	Accepted   = "accepted"
	Superseded = "superseded"
	Deprecated = "deprecated"
)

var statuses = []string{Proposed, Accepted, Superseded, Deprecated}

// Sections each kind requires, in order.
var sections = map[Kind][]string{
	ADR: {"Context", "Decision", "Consequences"},
	DAR: {"Question", "Criteria", "Alternatives", "Evaluation", "Recommendation"},
}

var (
	// ErrNotFound is returned for an ID with no decision file.
	ErrNotFound = errors.New("no such decision")
	idRe        = regexp.MustCompile(`^(ADR|DAR)-(\d{3})$`)
	fileRe      = regexp.MustCompile(`^((?:ADR|DAR)-\d{3})(?:-([a-z0-9]+(?:-[a-z0-9]+)*))?\.md$`)
)

// IsID reports whether s is a decision ID (ADR-012, DAR-003).
func IsID(s string) bool { return idRe.MatchString(s) }

// KindOf returns the kind of a decision ID ("" if it is not one).
func KindOf(id string) Kind {
	if m := idRe.FindStringSubmatch(id); m != nil {
		return Kind(m[1])
	}
	return ""
}

func number(id string) int {
	m := idRe.FindStringSubmatch(id)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[2])
	return n
}

// RelDir is where decisions live, relative to the project root.
const RelDir = "specs/decisions"

// Dir is the decisions directory, always in the project checkout.
func Dir(l state.Layout) string { return filepath.Join(l.Root, filepath.FromSlash(RelDir)) }

// RecordsDir holds the approvals and the journal of decisions.
func RecordsDir(l state.Layout) string { return filepath.Join(l.SDDDir(), "decisions") }

// StateFile records the approval of each accepted ADR.
func StateFile(l state.Layout) string { return filepath.Join(RecordsDir(l), "state.json") }

// JournalFile is the decisions' audit journal.
func JournalFile(l state.Layout) string { return filepath.Join(RecordsDir(l), "journal.jsonl") }

// Record is one decision file.
type Record struct {
	ID    string
	Kind  Kind
	Title string
	// Rel is the file path relative to the project root (slash-separated).
	Rel  string
	Path string
	// Status is the ADR status from the frontmatter ("" for a DAR).
	Status       string
	Date         string
	Deciders     []string
	Supersedes   []string
	SupersededBy string
	// DAR is the analysis an ADR resolved from; ADR is the record a DAR resolved into.
	DAR    string
	ADR    string
	Origin string
	// Hash is the content hash (workflow.Hash) of the file as read.
	Hash    string
	Content []byte
	// Diags are this file's own problems (structure and frontmatter).
	Diags diag.List
	// Empty are the required sections with no content yet: a warning while
	// drafting, an error when accepting an ADR.
	Empty []string
}

// front is the frontmatter of a decision file.
type front struct {
	ID           string    `yaml:"id"`
	Title        string    `yaml:"title"`
	Status       string    `yaml:"status"`
	Date         string    `yaml:"date"`
	Deciders     stringSet `yaml:"deciders"`
	Supersedes   stringSet `yaml:"supersedes"`
	SupersededBy string    `yaml:"superseded_by"`
	DAR          string    `yaml:"dar"`
	ADR          string    `yaml:"adr"`
	Origin       string    `yaml:"origin"`
}

// stringSet accepts a YAML scalar or a sequence of scalars.
type stringSet []string

func (s *stringSet) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if v := strings.TrimSpace(n.Value); v != "" {
			*s = stringSet{v}
		}
		return nil
	case yaml.SequenceNode:
		var vs []string
		if err := n.Decode(&vs); err != nil {
			return err
		}
		for _, v := range vs {
			if v = strings.TrimSpace(v); v != "" {
				*s = append(*s, v)
			}
		}
		return nil
	}
	return fmt.Errorf("line %d: expected a value or a list", n.Line)
}

// Parse reads a decision file. rel is its path relative to the project root.
func Parse(rel string, content []byte) *Record {
	r := &Record{Rel: rel, Content: content, Hash: workflow.Hash(content)}
	m := fileRe.FindStringSubmatch(filepath.Base(rel))
	if m == nil {
		r.Diags.Errorf(0, "file name must be ADR-###-<slug>.md or DAR-###-<slug>.md")
		return r
	}
	r.ID, r.Kind = m[1], KindOf(m[1])
	if m[2] == "" {
		r.Diags.Warnf(0, "file name has no slug: name it %s-<slug>.md", r.ID)
	}
	doc, err := markdown.Parse(content)
	if err != nil {
		r.Diags.Errorf(1, "%v", err)
		return r
	}
	if !doc.HasFrontmatter {
		r.Diags.Errorf(1, "missing frontmatter (id, title%s)", map[Kind]string{ADR: ", status", DAR: ""}[r.Kind])
	} else {
		var f front
		if err := yaml.Unmarshal([]byte(doc.Frontmatter), &f); err != nil {
			r.Diags.Errorf(doc.FrontmatterLine, "frontmatter: %v", err)
		}
		r.Title, r.Status, r.Date, r.Origin = strings.TrimSpace(f.Title), strings.TrimSpace(f.Status), f.Date, f.Origin
		r.Deciders, r.Supersedes = f.Deciders, f.Supersedes
		r.SupersededBy, r.DAR, r.ADR = strings.TrimSpace(f.SupersededBy), strings.TrimSpace(f.DAR), strings.TrimSpace(f.ADR)
		r.checkFront(f, doc.FrontmatterLine)
	}
	r.checkSections(doc)
	return r
}

func (r *Record) checkFront(f front, line int) {
	if f.ID != r.ID {
		r.Diags.Errorf(line, "frontmatter id is %q but the file name says %s", f.ID, r.ID)
	}
	if r.Title == "" {
		r.Diags.Errorf(line, "frontmatter title is empty")
	}
	switch r.Kind {
	case ADR:
		if !contains(statuses, r.Status) {
			r.Diags.Errorf(line, "status %q is not one of %s", r.Status, strings.Join(statuses, ", "))
		}
		if r.ADR != "" {
			r.Diags.Errorf(line, "adr: belongs in a DAR; an ADR names its analysis with dar:")
		}
		for _, id := range r.Supersedes {
			if KindOf(id) != ADR {
				r.Diags.Errorf(line, "supersedes: %q is not an ADR-### ID", id)
			}
		}
		if r.SupersededBy != "" && KindOf(r.SupersededBy) != ADR {
			r.Diags.Errorf(line, "superseded_by: %q is not an ADR-### ID", r.SupersededBy)
		}
		if r.DAR != "" && KindOf(r.DAR) != DAR {
			r.Diags.Errorf(line, "dar: %q is not a DAR-### ID", r.DAR)
		}
	case DAR:
		if r.Status != "" {
			r.Diags.Warnf(line, "a DAR has no status: it is analysis, never approved; the ADR it resolves into is")
		}
		if r.ADR != "" && KindOf(r.ADR) != ADR {
			r.Diags.Errorf(line, "adr: %q is not an ADR-### ID", r.ADR)
		}
	}
}

func (r *Record) checkSections(doc *markdown.Doc) {
	found := map[string]markdown.Section{}
	for _, s := range doc.Sections(2) {
		found[strings.ToLower(s.Title)] = s
	}
	for _, want := range sections[r.Kind] {
		s, ok := found[strings.ToLower(want)]
		switch {
		case !ok:
			r.Diags.Errorf(0, "missing section ## %s", want)
		case markdown.Blank(s.Body):
			r.Diags.Warnf(s.Line, "section ## %s is empty", want)
			r.Empty = append(r.Empty, want)
		}
	}
	if r.Kind == DAR {
		if s, ok := found["evaluation"]; ok && !markdown.Blank(s.Body) {
			if _, rows := markdown.Table(s.Body); len(rows) == 0 {
				r.Diags.Warnf(s.Line, "## Evaluation has no table scoring the alternatives against the criteria")
			}
		}
	}
}

// Set is every decision of a project with its approvals.
type Set struct {
	Layout  state.Layout
	Records []*Record
	State   *State
	byID    map[string]*Record
	// Stray are files in the directory that are not decisions.
	Stray []string
}

// Load reads every decision file and the approvals. A missing directory is an
// empty set.
func Load(l state.Layout) (*Set, error) {
	s := &Set{Layout: l, byID: map[string]*Record{}}
	st, err := loadState(l)
	if err != nil {
		return nil, err
	}
	s.State = st
	entries, err := os.ReadDir(Dir(l))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := RelDir + "/" + e.Name()
		if strings.EqualFold(e.Name(), "README.md") {
			continue
		}
		if fileRe.FindStringSubmatch(e.Name()) == nil {
			s.Stray = append(s.Stray, rel)
			continue
		}
		path := filepath.Join(Dir(l), e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		r := Parse(rel, b)
		r.Path = path
		s.Records = append(s.Records, r)
	}
	sort.SliceStable(s.Records, func(i, j int) bool {
		a, b := s.Records[i], s.Records[j]
		if a.Kind != b.Kind {
			return a.Kind == ADR
		}
		return number(a.ID) < number(b.ID)
	})
	for _, r := range s.Records {
		if _, dup := s.byID[r.ID]; !dup {
			s.byID[r.ID] = r
		}
	}
	return s, nil
}

// Get returns the decision with id.
func (s *Set) Get(id string) (*Record, bool) {
	r, ok := s.byID[id]
	return r, ok
}

// Next returns the next free ID of kind.
// used are other IDs already taken (ADRs defined inline in older technical
// specs), so a project ADR never shares an ID with one of them.
func (s *Set) Next(kind Kind, used ...string) string {
	n := 0
	for _, id := range used {
		if KindOf(id) == kind && number(id) > n {
			n = number(id)
		}
	}
	for _, r := range s.Records {
		if r.Kind == kind && number(r.ID) > n {
			n = number(r.ID)
		}
	}
	for id := range s.State.Approvals { // an approved ADR whose file was deleted keeps its number
		if KindOf(id) == kind && number(id) > n {
			n = number(id)
		}
	}
	return fmt.Sprintf("%s-%03d", kind, n+1)
}

// Pending returns the ADRs a person can approve now: proposed ones, and
// accepted ones edited since their approval (an erratum to confirm).
func (s *Set) Pending() []*Record {
	var out []*Record
	for _, r := range s.Records {
		if r.Kind != ADR {
			continue
		}
		a, approved := s.State.Approvals[r.ID]
		switch {
		case r.Status == Proposed && !approved:
			out = append(out, r)
		case r.Status == Accepted && approved && a.Hash != r.Hash:
			out = append(out, r)
		}
	}
	return out
}

// Check lints every decision and checks the links between them and their
// approvals. Diagnostics carry the file they belong to.
func (s *Set) Check() diag.List {
	var out diag.List
	add := func(r *Record, ds diag.List) {
		for _, d := range ds {
			d.File = r.Rel
			out = append(out, d)
		}
	}
	seen := map[string]string{}
	for _, r := range s.Records {
		add(r, r.Diags)
		if r.ID == "" {
			continue
		}
		if first, dup := seen[r.ID]; dup {
			add(r, diag.List{{Severity: diag.Error, Message: fmt.Sprintf("%s is also defined by %s; IDs must be unique", r.ID, first)}})
			continue
		}
		seen[r.ID] = r.Rel
		var ds diag.List
		s.checkLinks(r, &ds)
		s.checkApproval(r, &ds)
		add(r, ds)
	}
	for id := range s.State.Approvals {
		if _, ok := s.byID[id]; !ok {
			out = append(out, diag.Diagnostic{Severity: diag.Error, File: RelDir,
				Message: fmt.Sprintf("%s was accepted but its file is gone: restore it from git (an accepted ADR is retired by superseding or deprecating it, not by deleting it)", id)})
		}
	}
	for _, f := range s.Stray {
		out = append(out, diag.Diagnostic{Severity: diag.Warning, File: f, Message: "not a decision: decision files are named ADR-###-<slug>.md or DAR-###-<slug>.md"})
	}
	return out
}

func (s *Set) checkLinks(r *Record, ds *diag.List) {
	ref := func(field, id string, kind Kind) *Record {
		if id == "" || KindOf(id) != kind {
			return nil
		}
		o, ok := s.byID[id]
		if !ok {
			ds.Errorf(0, "%s: %s does not exist", field, id)
			return nil
		}
		return o
	}
	switch r.Kind {
	case ADR:
		for _, id := range r.Supersedes {
			if id == r.ID {
				ds.Errorf(0, "supersedes: an ADR cannot supersede itself")
				continue
			}
			o := ref("supersedes", id, ADR)
			if o != nil && r.Status == Accepted && (o.Status != Superseded || o.SupersededBy != r.ID) {
				ds.Errorf(0, "supersedes %s, but %s is not marked superseded by %s", id, id, r.ID)
			}
		}
		if o := ref("superseded_by", r.SupersededBy, ADR); o != nil && !contains(o.Supersedes, r.ID) {
			ds.Errorf(0, "superseded_by: %s does not list %s in its supersedes", o.ID, r.ID)
		}
		if r.Status == Superseded && r.SupersededBy == "" {
			ds.Errorf(0, "status is superseded but superseded_by is empty")
		}
		if o := ref("dar", r.DAR, DAR); o != nil && o.ADR != "" && o.ADR != r.ID {
			ds.Warnf(0, "dar: %s resolved into %s, not %s", o.ID, o.ADR, r.ID)
		}
	case DAR:
		if o := ref("adr", r.ADR, ADR); o != nil && o.DAR != r.ID {
			ds.Warnf(0, "adr: %s does not name %s as its dar", o.ID, r.ID)
		}
	}
}

func (s *Set) checkApproval(r *Record, ds *diag.List) {
	if r.Kind != ADR {
		return
	}
	a, approved := s.State.Approvals[r.ID]
	switch {
	case !approved && r.Status != Proposed && contains(statuses, r.Status):
		ds.Errorf(0, "status is %s but %s was never approved: only a person accepts an ADR (`/sdd approve %s`); set it back to proposed", r.Status, r.ID, r.ID)
	case approved && r.Status == Proposed:
		ds.Errorf(0, "%s was accepted but its status says proposed: restore it from git; a change of mind is a new ADR that supersedes it", r.ID)
	case approved && a.Hash != r.Hash:
		ds.Errorf(0, "edited after it was accepted: if it only fixes wording, approve it again as an erratum (`/sdd approve %s`); a change of mind is a new ADR that supersedes it", r.ID)
	}
}

func contains(list []string, s string) bool { return slices.Contains(list, s) }
