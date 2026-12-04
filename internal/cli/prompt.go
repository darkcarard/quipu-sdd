package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/darkcarard/quipu-sdd/internal/app"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/quick"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
)

// promptActions are the human actions a user types as `/sdd <action> …` in
// the agent's prompt. The UserPromptSubmit hook runs them outside the model
// (docs/design/M10-M13.md, "Human actions through UserPromptSubmit").
var promptActions = []string{"approve", "revise", "review", "merge", "resume", "clean", "drop"}

// promptCommand returns the action and the text after it when prompt starts
// with `/sdd <human action>` (or the plugin's `/quipu:sdd`). Anything else,
// including a prompt that only mentions the command further on, is not one.
func promptCommand(prompt string) (action, rest string, ok bool) {
	s := strings.TrimLeftFunc(prompt, unicode.IsSpace)
	for _, name := range []string{"/sdd", "/quipu:sdd"} {
		after, found := strings.CutPrefix(s, name)
		if !found || (after != "" && !unicode.IsSpace(rune(after[0]))) {
			continue
		}
		word, tail := cutWord(after)
		if slices.Contains(promptActions, word) {
			return word, strings.TrimSpace(tail), true
		}
		return "", "", false
	}
	return "", "", false
}

// cutWord splits s, after its leading space, into its first word and the rest.
func cutWord(s string) (word, rest string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// promptPlan is a human action resolved to the CLI arguments that carry it out.
type promptPlan struct {
	argv    []string
	done    string // headline on success: "Approved G2 · checkout"
	failed  string // headline on failure: "Could not approve G2 · checkout"
	feature string // the feature acted on, when known
	group   string // the group approved or revised, when there is one
	// handBack: on success the prompt goes on to the agent, which continues
	// the work (revise, or a group approval with groups still pending).
	handBack bool
	feedback string // revise: what the agent should change
	quick    string // revise: the quick change sent back
}

// runUserPromptSubmit answers a UserPromptSubmit hook call: a prompt that
// starts with `/sdd <human action>` is carried out here, as the user who
// typed it, and the reply either blocks the prompt with the result (no model
// turn) or passes it on with the result as context. Any other prompt gets no
// reply, so it reaches the agent unchanged.
func (a *App) runUserPromptSubmit(ctx context.Context, input []byte) []byte {
	var in struct {
		Prompt string `json:"prompt"`
		Cwd    string `json:"cwd"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	action, rest, ok := promptCommand(in.Prompt)
	if !ok {
		return nil
	}
	dir := in.Cwd
	if dir == "" {
		dir = a.Dir
	}
	dir = existing(dir)
	sub := &App{Dir: dir, Now: a.Now, DiffEnv: a.DiffEnv}
	sub.Identity = func(ctx context.Context) (feature.Identity, error) {
		var id feature.Identity
		var err error
		if a.Identity != nil {
			id, err = a.Identity(ctx)
		} else {
			id, err = app.GitIdentity(ctx, dir)
		}
		id.Agent, id.Via = "", "prompt"
		return id, err
	}
	p, err := sub.open()
	if err != nil {
		return blockReply(fmt.Sprintf("✘ /sdd %s: %v", action, err))
	}
	// Only revise takes more than a line (its feedback): any other action is
	// the first line, and what follows it is a comment, never arguments.
	var ignored bool
	if action != "revise" {
		if line, more, multi := strings.Cut(rest, "\n"); multi {
			rest, ignored = strings.TrimSpace(line), strings.TrimSpace(more) != ""
		}
	}
	pl, err := planPrompt(p, action, rest)
	if err != nil {
		return blockReply(fmt.Sprintf("✘ /sdd %s: %v", action, err))
	}
	var out bytes.Buffer
	sub.Stdout, sub.Stderr = &out, &out
	code := sub.Run(ctx, pl.argv)
	body := strings.TrimRight(out.String(), "\n")
	if code != ExitOK {
		return blockReply(lead("✘ "+pl.failed, body))
	}
	if pl.group != "" && pl.feature != "" && action == "approve" {
		pl.handBack = groupsPending(p, pl.feature)
	}
	head := "✔ " + pl.done
	if ignored {
		body += "\n\nnote: only the first line is the command; the lines after it were not used"
	}
	if !pl.handBack {
		return blockReply(lead(head, body))
	}
	var note string
	if pl.quick != "" {
		note = fmt.Sprintf("The user sent quick change %s back with this feedback (already recorded by sdd; do not run any sdd command to record it):\n\n%s\n\nContinue: make the change in its worktree (status with feature %s shows it), then call group_verify with feature %s.", pl.quick, pl.feedback, pl.quick, pl.quick)
	} else if action == "revise" {
		note = fmt.Sprintf("The user sent %s of %s back with this feedback (already recorded by sdd; do not run any sdd command to record it):\n\n%s\n\nContinue: call task_next for %s; it returns the feedback with the task to redo.", pl.group, pl.feature, pl.feedback, pl.feature)
	} else {
		note = fmt.Sprintf("The user approved %s of %s (already recorded by sdd; do not run any approval yourself). Continue with the next group: call task_next for %s.\n\nsdd said:\n%s", pl.group, pl.feature, pl.feature, body)
	}
	return jsonLine(map[string]any{
		"systemMessage": head,
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "UserPromptSubmit",
			"additionalContext": head + "\n" + note,
		},
	})
}

// lead puts the result's Next line right under its first line: Claude Code
// shows the whole reply in one color, so the next step must not hide at
// the end of the details.
func lead(head, body string) string {
	lines := strings.Split(body, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		next, ok := strings.CutPrefix(lines[i], "Next: ")
		if !ok {
			continue
		}
		rest := strings.TrimSpace(strings.Join(append(lines[:i:i], lines[i+1:]...), "\n"))
		if rest == "" {
			return head + "\n→ Next: " + next
		}
		return head + "\n→ Next: " + next + "\n\n" + rest
	}
	if body == "" {
		return head
	}
	return head + "\n\n" + body
}

func blockReply(reason string) []byte {
	return jsonLine(map[string]any{"decision": "block", "reason": reason, "suppressOriginalPrompt": true})
}

func jsonLine(v any) []byte {
	b, _ := json.Marshal(v)
	return append(b, '\n')
}

// groupsPending reports whether the feature's current run (its open change,
// or the feature itself) still has groups to implement.
func groupsPending(p *app.App, name string) bool {
	st, err := p.Layout.Load(name)
	if err != nil {
		return false
	}
	groups := st.Groups
	if c := st.OpenChange(); c != nil && c.Phase == workflow.Implementing {
		groups = c.Groups
	}
	return slices.ContainsFunc(groups, func(g state.GroupState) bool { return g.Status != workflow.GroupApproved })
}

// planPrompt resolves a typed human action to the CLI command that carries it out.
func planPrompt(p *app.App, action, rest string) (promptPlan, error) {
	words := strings.Fields(rest)
	flags, pos := splitFlags(words)
	switch action {
	case "approve":
		return planApprove(p, pos, flags)
	case "revise":
		return planRevise(p, rest)
	case "review":
		pl := promptPlan{argv: append([]string{"review"}, words...), done: "Review", failed: "Could not open the review"}
		if len(pos) == 1 && app.IsQuickID(pos[0]) {
			id := strings.ToUpper(pos[0])
			pl.done, pl.failed = "Review of quick change "+id, "Could not open the review of quick change "+id
		} else if len(pos) == 1 {
			if name, group, err := p.ResolveGroup(pos[0]); err == nil {
				pl.done, pl.failed = withFeature("Review of "+orFeature(group, name), name), withFeature("Could not open the review of "+orFeature(group, name), name)
			}
		}
		return pl, nil
	case "merge":
		pl := promptPlan{argv: append([]string{"merge"}, words...), done: "Merged", failed: "Could not merge"}
		if len(pos) == 1 {
			pl.done, pl.failed = "Merged "+pos[0], "Could not merge "+pos[0]
		}
		return pl, nil
	case "resume":
		return promptPlan{argv: append([]string{"resume"}, words...), done: strings.TrimSpace("Resumed " + first(pos)), failed: strings.TrimSpace("Could not resume " + first(pos))}, nil
	case "clean":
		return promptPlan{argv: append([]string{"clean"}, words...), done: strings.TrimSpace("Cleaned " + first(pos)), failed: strings.TrimSpace("Could not clean " + first(pos))}, nil
	case "drop":
		return planDrop(p, pos, flags)
	}
	return promptPlan{}, fmt.Errorf("unknown action %q", action)
}

// splitFlags separates the words that are flags (-x, --flag) from the rest.
func splitFlags(words []string) (flags, pos []string) {
	for _, w := range words {
		if strings.HasPrefix(w, "-") {
			flags = append(flags, w)
		} else {
			pos = append(pos, w)
		}
	}
	return flags, pos
}

// withFeature appends the feature to a label (nothing for a quick change).
func withFeature(s, name string) string {
	if name == "" || strings.Contains(s, name) {
		return s
	}
	return s + " · " + name
}

func orFeature(group, name string) string {
	if group != "" {
		return group
	}
	return name
}

// approval is one thing waiting for the user's approval.
type approval struct {
	feature string
	what    string // "functional spec", "G2", "fix F1", …
	argv    []string
	group   string
}

var artifactWords = map[string]workflow.Artifact{
	"spec": workflow.Functional, "functional": workflow.Functional,
	"tech": workflow.Technical, "technical": workflow.Technical,
	"plan": workflow.Plan,
}

// planApprove handles `/sdd approve [spec|tech|plan|G#|F#] [<feature>]`.
// Without a target it approves the only thing waiting for approval.
func planApprove(p *app.App, pos, flags []string) (promptPlan, error) {
	if len(pos) > 2 {
		return promptPlan{}, errors.New("usage: /sdd approve [spec|tech|plan <feature> | <group> [<feature>] | <feature> | <Q#> | <ADR-###>]")
	}
	var only string // a feature named by the user
	var match func(approval) bool
	switch {
	case len(pos) == 0:
	case artifactWords[strings.ToLower(pos[0])] != "":
		art := artifactWords[strings.ToLower(pos[0])]
		match = func(w approval) bool { return w.what == artifactLabel(art) }
		if len(pos) == 2 {
			only = pos[1]
		}
	case app.IsQuickID(pos[0]) && len(pos) == 1:
		id := strings.ToUpper(pos[0])
		match = func(w approval) bool { return w.what == "quick change "+id }
	case app.IsDecisionID(strings.ToUpper(pos[0])) && len(pos) == 1:
		id := strings.ToUpper(pos[0])
		match = func(w approval) bool { return w.feature == "" && w.what == id }
	case app.IsGroupID(pos[0]):
		id := strings.ToUpper(pos[0])
		match = func(w approval) bool { return w.group == id || w.what == "fix "+id }
		if len(pos) == 2 {
			only = pos[1]
		}
	case len(pos) == 1:
		only = pos[0]
	default:
		return promptPlan{}, errors.New("usage: /sdd approve [spec|tech|plan <feature> | <group> [<feature>] | <feature> | <Q#> | <ADR-###>]")
	}
	waiting, err := waitingApprovals(p, only)
	if err != nil {
		return promptPlan{}, err
	}
	var hits []approval
	for _, w := range waiting {
		if match == nil || match(w) {
			hits = append(hits, w)
		}
	}
	target := strings.Join(pos, " ")
	switch {
	case len(hits) == 1:
		w := hits[0]
		label := withFeature(w.what, w.feature)
		return promptPlan{argv: append(w.argv, flags...), done: "Approved " + label,
			failed: "Could not approve " + label, feature: w.feature, group: w.group}, nil
	case len(hits) == 0 && target == "":
		return promptPlan{}, errors.New("nothing is waiting for your approval (see `sdd status`)")
	case len(hits) == 0:
		return promptPlan{}, fmt.Errorf("%s is not waiting for your approval (see `sdd status`)", target)
	}
	var list []string
	for _, w := range hits {
		list = append(list, withFeature(w.what, w.feature))
	}
	return promptPlan{}, fmt.Errorf("several things are waiting for your approval (%s): say which one, e.g. `/sdd approve %s`", strings.Join(list, "; "), example(hits[0]))
}

func example(w approval) string {
	switch {
	case w.feature == "":
		return strings.TrimPrefix(w.what, "quick change ")
	case w.group != "":
		return w.group + " " + w.feature
	case strings.HasPrefix(w.what, "fix "):
		return strings.TrimPrefix(w.what, "fix ") + " " + w.feature
	}
	for word, art := range map[string]workflow.Artifact{"spec": workflow.Functional, "tech": workflow.Technical, "plan": workflow.Plan} {
		if w.what == artifactLabel(art) {
			return word + " " + w.feature
		}
	}
	return w.feature
}

func artifactLabel(a workflow.Artifact) string {
	switch a {
	case workflow.Functional:
		return "functional spec"
	case workflow.Technical:
		return "technical spec"
	}
	return "plan"
}

// waitingApprovals lists what waits for the user's approval, in every feature
// or only the one named: a spec or plan being drafted (or an erratum of a
// merged feature), a group awaiting review, a fix record.
func waitingApprovals(p *app.App, only string) ([]approval, error) {
	var names []string
	if app.IsQuickID(only) {
		return nil, nil
	}
	if only != "" {
		name, err := p.Resolve(only)
		if err != nil {
			return nil, err
		}
		names = []string{name}
	} else {
		var err error
		if names, err = feature.List(p.Layout); err != nil {
			return nil, err
		}
	}
	var out []approval
	if only == "" {
		if set, err := p.Decisions(); err == nil {
			for _, r := range set.Pending() {
				out = append(out, approval{what: r.ID, argv: []string{"approve", r.ID}})
			}
		}
		qs, _ := p.QuickList()
		for _, c := range qs {
			if c.Phase == quick.AwaitingReview {
				out = append(out, approval{what: "quick change " + c.ID, argv: []string{"approve", c.ID}})
			}
		}
	}
	for _, n := range names {
		f, err := feature.Load(p.Layout, p.Config, n)
		if err != nil {
			continue
		}
		spec := func(a workflow.Artifact) approval {
			argv := []string{"spec", "approve", n, "--" + string(a)}
			if a == workflow.Plan {
				argv = []string{"plan", "approve", n}
			}
			return approval{feature: n, what: artifactLabel(a), argv: argv}
		}
		groups := func(gs []state.GroupState) {
			for _, g := range gs {
				if g.Status == workflow.GroupAwaitingReview {
					out = append(out, approval{feature: n, what: g.ID, group: g.ID, argv: []string{"approve", n}})
				}
			}
		}
		if c := f.State.OpenChange(); c != nil {
			if c.Kind == state.Fix && c.Approval == nil {
				out = append(out, approval{feature: n, what: "fix " + c.ID, argv: []string{"fix", "approve", n, c.ID}})
			}
			groups(c.Groups)
		}
		switch f.Phase {
		case workflow.FunctionalDrafting:
			if f.Files[workflow.Functional].Exists {
				out = append(out, spec(workflow.Functional))
			}
		case workflow.TechnicalDrafting:
			out = append(out, spec(workflow.Technical))
		case workflow.PlanDrafting:
			out = append(out, spec(workflow.Plan))
		case workflow.Implementing:
			groups(f.State.Groups)
		case workflow.Validated:
			for _, a := range f.Errata() {
				out = append(out, spec(a))
			}
		}
	}
	return out, nil
}

// planRevise handles `/sdd revise [<group> | <feature>] <feedback>`: the
// first word is the target when it names a group or a feature; everything
// after it is the feedback, as typed.
func planRevise(p *app.App, rest string) (promptPlan, error) {
	const usage = "usage: /sdd revise [<group> | <feature> | <Q#>] <what the agent should change>"
	target, feedback := "", rest
	if word, tail := cutWord(rest); app.IsGroupID(word) || isFeature(p, word) {
		target, feedback = word, strings.TrimSpace(tail)
	}
	if m, ok := strings.CutPrefix(feedback, "-m "); ok {
		feedback = strings.TrimSpace(m)
	}
	feedback = unquote(feedback)
	if word, tail := cutWord(rest); app.IsQuickID(word) {
		fb := strings.TrimSpace(tail)
		if m, ok := strings.CutPrefix(fb, "-m "); ok {
			fb = strings.TrimSpace(m)
		}
		if fb = unquote(fb); fb == "" {
			return promptPlan{}, errors.New("say what the agent should change; " + usage)
		}
		id := strings.ToUpper(word)
		return promptPlan{argv: []string{"revise", id, "-m", fb}, done: "Sent quick change " + id + " back to the agent",
			failed: "Could not revise quick change " + id, quick: id, handBack: true, feedback: fb}, nil
	}
	if feedback == "" {
		return promptPlan{}, errors.New("say what the agent should change; " + usage)
	}
	name, group, err := p.ResolveGroup(target)
	if err != nil {
		return promptPlan{}, err
	}
	if group == "" {
		group = currentGroup(p, name)
	}
	argv := []string{"revise"}
	if target != "" {
		argv = append(argv, target)
	}
	what := orFeature(group, name)
	return promptPlan{argv: append(argv, "-m", feedback), done: withFeature("Sent "+what+" back to the agent", name),
		failed: withFeature("Could not revise "+what, name), feature: name, group: group, handBack: true, feedback: feedback}, nil
}

// currentGroup is the first group of the feature's current run that is not approved.
func currentGroup(p *app.App, name string) string {
	st, err := p.Layout.Load(name)
	if err != nil {
		return ""
	}
	groups := st.Groups
	if c := st.OpenChange(); c != nil && c.Phase == workflow.Implementing {
		groups = c.Groups
	}
	for _, g := range groups {
		if g.Status != workflow.GroupApproved {
			return g.ID
		}
	}
	return ""
}

func isFeature(p *app.App, word string) bool {
	names, err := feature.List(p.Layout)
	return err == nil && slices.Contains(names, word)
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// planDrop handles `/sdd drop <F#|A#> [<feature>] [--force]`.
func planDrop(p *app.App, pos, flags []string) (promptPlan, error) {
	const usage = "usage: /sdd drop <F#|A#> [<feature>] [--force] | /sdd drop <Q#> [--force]"
	if len(pos) == 0 || len(pos) > 2 {
		return promptPlan{}, errors.New(usage)
	}
	id := strings.ToUpper(pos[0])
	if app.IsQuickID(id) && len(pos) == 1 {
		return promptPlan{argv: append([]string{"quick", "drop", id}, flags...), done: "Dropped quick change " + id, failed: "Could not drop quick change " + id}, nil
	}
	var kind, cmd string
	switch id[0] {
	case 'F':
		kind, cmd = state.Fix, "fix"
	case 'A':
		kind, cmd = state.Amendment, "amend"
	default:
		return promptPlan{}, errors.New(usage)
	}
	var names []string
	if len(pos) == 2 {
		name, err := p.Resolve(pos[1])
		if err != nil {
			return promptPlan{}, err
		}
		names = []string{name}
	} else {
		all, err := feature.List(p.Layout)
		if err != nil {
			return promptPlan{}, err
		}
		for _, n := range all {
			if st, err := p.Layout.Load(n); err == nil {
				if c := st.OpenChange(); c != nil && c.ID == id && c.Kind == kind {
					names = append(names, n)
				}
			}
		}
	}
	switch len(names) {
	case 0:
		return promptPlan{}, fmt.Errorf("no feature has %s %s in progress (see `sdd status`)", kindLabel(kind), id)
	case 1:
	default:
		return promptPlan{}, fmt.Errorf("several features have %s %s in progress (%s): name the feature, e.g. `/sdd drop %s %s`", kindLabel(kind), id, strings.Join(names, ", "), id, names[0])
	}
	what := kindLabel(kind) + " " + id + " · " + names[0]
	return promptPlan{argv: append([]string{cmd, "drop", names[0], id}, flags...), done: "Dropped " + what, failed: "Could not drop " + what, feature: names[0]}, nil
}

func kindLabel(kind string) string {
	if kind == state.Amendment {
		return "amendment"
	}
	return "fix"
}

// readHookInput reads a hook's JSON input (at most 1 MiB).
func readHookInput(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r, 1<<20))
}

// existing returns dir, or its nearest parent that still exists: the
// session's directory may be a worktree that an approval or a drop removed.
func existing(dir string) string {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			return d
		}
		if d == filepath.Dir(d) {
			return dir
		}
	}
}
