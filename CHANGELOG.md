# Changelog

All notable changes to Quipu (`sdd`). Versions follow [semantic versioning](https://semver.org); before 1.0, a minor version can add features and change behavior.

To update: `go install github.com/darkcarard/quipu-sdd/cmd/sdd@latest`, then follow the release's "Upgrading a project" notes.

## v0.8.0 (2026-12-11)

Decisions: architecture decisions are project records that you accept, and technical specs rely on them.

### Added
- **Project decisions in `specs/decisions/`**, shared by every feature and kept in the project checkout. An **ADR** (`ADR-###-<slug>.md`: Context, Decision, Consequences; status `proposed`, `accepted`, `superseded` or `deprecated`) is the decision; a **DAR** (`DAR-###-<slug>.md`: question, weighted criteria, alternatives, evaluation table, recommendation) is the analysis behind it and is never approved.
- **`/sdd decide "<question>"`**: the agent interviews you. It proposes criteria and **you set the weights**, proposes alternatives (you may add one), scores them with a reason each (you may correct any score) and recommends; **you choose**. Then it drafts the ADR, linked to the DAR. A decision you already made goes straight to its ADR. MCP `decision_new`; CLI `sdd decision new adr|dar "<title>" [--dar DAR-###] [--supersedes ADR-###]` and `sdd decision list`; guide topic `decide`.
- **`/sdd approve ADR-###`** (human-only) accepts an ADR: it refuses empty sections and broken links, marks the ADRs it supersedes, fills in the DAR's `adr:`, records the approval in `.sdd/decisions/state.json` and `journal.jsonl`, and commits `sdd(decisions): accept ADR-### …` on the checkout's branch. An accepted ADR edited afterwards is reported until you accept it again as an erratum; a `status: accepted` written by hand is an error. `/sdd approve` alone includes proposed ADRs.
- **Technical specs reference decisions**: `## Decisions` lists `- ADR-012: <title>`. Lint reports an unknown ADR (error) and a superseded or deprecated one (warning); **approving the technical spec is refused while a referenced ADR is not accepted**; `sync check` warns when one is superseded later. While drafting a technical spec, a significant decision with no ADR makes the agent stop and propose `/sdd decide`.
- `sdd status` lists the decisions awaiting your approval; `sdd trace ADR-###` shows status, approval, the DAR, supersession and the features that reference it; `sdd trace DAR-###` the ADR it resolved into. `sdd spec lint` and `sdd sync check` without a feature check the decisions too; `lint` with feature `decisions` checks only them.

### Changed
- The technical spec template's `## Decisions` holds references instead of `### ADR-###` definitions. `/sdd adopt` records the decisions it sees in the code as project ADRs (without a DAR), which you accept before approving the baseline's technical spec.
- `decisions` is a reserved feature name.
- `sdd init` in a project already set up for Claude Code suggests `/sdd help` instead of setting up an agent again.

### Upgrading a project
- Install the new binary (`go install github.com/darkcarard/quipu-sdd/cmd/sdd@latest`) and update the plugin (`claude plugin update quipu@quipu-sdd`); until both are on 0.8, a session start warns that their versions differ. Restart Claude Code.
- Run `sdd init` in each project to add the new templates `.sdd/templates/adr.md` and `dar.md` (without them, the built-in ones are used).
- Existing technical specs that define `### ADR-###` inline stay valid and keep their approvals; new specs reference project ADRs instead. Project ADRs are numbered after the highest inline ADR of any feature, so an ID never names two decisions.

## v0.7.0 (2026-12-03)

One entry point: everything is `/sdd …` in Claude Code. This release changes how Quipu is installed and used in Claude Code; read "Upgrading a project" below.

### Added
- **The Quipu plugin for Claude Code** (`quipu`, from this repository's marketplace `quipu-sdd`). It brings the `/sdd` command (also `/quipu:sdd`), the `sdd` MCP server, the `sdd-reviewer` subagent and the hooks. Install it once per person: `claude plugin install quipu@quipu-sdd --scope project`. A `SessionStart` hook warns when the plugin and the `sdd` binary versions differ.
- **`/sdd <subcommand>` for everything.** Agent work: `do`, `quick`, `spec`, `tech`, `plan`, `implement`, `expert-review`, `validate`, `deep-review`, `change`, `adopt`, `status`, `trace` (`/sdd help` lists them; the steps come from `sdd guide sdd-<subcommand>`). Your actions: `approve`, `revise`, `review`, `merge`, `resume`, `clean`, `drop`, typed at the start of a prompt, are carried out by a `UserPromptSubmit` hook (`sdd hook user-prompt-submit`) as you, before the model sees the prompt: no model turn, and the agent still cannot approve. `/sdd approve` with no target approves the only thing waiting; `/sdd approve spec|tech|plan <feature>`, `G#`, `F#` and `Q#` name it. After `/sdd revise`, or a group approval with groups pending, the agent continues on its own. The journal records these actions with `via: prompt`. The reply puts the next step (`→ Next: …`) right under the result line, since Claude Code shows it all in one color. `/sdd help` shows a fixed list of subcommands (`sdd guide sdd-help`). A wording fix to a spec can be approved as an erratum before the merge too (`--erratum`): the technical spec and the plan stay approved instead of being re-approved. `group_verify` refuses a group that moves `covers:` lines out of another feature's tests without qualifying their IDs, and keeps records committed while the group was open out of its commit.
- **Features live on their branch.** From `spec new`, a feature's specs, records and code live in `.sdd/worktrees/<feature>` on branch `sdd/<feature>`; approvals, group approvals and validation commit the specs and records there, and nothing lands on your branch until `/sdd merge`. `sdd status` shows each feature's branch. A worktree that is gone is recreated from the branch by the next command that names the feature. Without git commits, a feature is created in the project checkout as before, with a note.
- **The quick lane.** A small change that no spec describes (refactor, dependency bump, configuration, messages, cleanup) runs as a quick change `Q#`: its own worktree and branch `sdd/quick-Q#`, one verified commit `chore(quick): Q# <title>` (trailer `SDD-Quick`), and your approval, which merges it. `group_verify` refuses it, with the route to take, when it changes more than `limits.quick_max_files` (5) files or `limits.quick_max_lines` (150) lines outside tests, edits `specs/` or `.sdd/`, or edits or removes a `covers:` line. `/sdd do <request>` has the agent propose a route (quick change, fix, amendment, feature, erratum); `/sdd quick <request>` takes the lane directly. CLI `sdd quick new|verify|drop|list`; `approve`, `revise`, `review`, `status`, `trace` and `group verify` take a `Q#`; MCP `quick_new`. `sdd trace <ID>` lists the merged quick changes that touched the ID's files.
- `sdd.yaml`: `commands:` (build, lint and test for quick changes; empty ones use the command the approved technical specs agree on) and `limits.quick_max_files` / `quick_max_lines`.

### Changed
- **Claude Code only, other agents frozen.** Codex CLI, Antigravity CLI and `--agent generic` keep their v0.6 integration as experimental: they get new MCP tools and guides, but no `/sdd` command; you run the approvals in a terminal. The manuals, the README and `WORKFLOW.md` are Claude Code first, with an "Other agents (experimental)" section.
- The `Next:` lines in `sdd`'s output name the `/sdd …` commands to type in Claude Code.
- `sdd clean` refuses to remove the worktree of a feature that is not merged yet (its specs and records live there).
- `sdd resume --discard` keeps the records committed on the branch.
- `sdd init --check` ends with a numbered "To finish" list, recognizes a `.claude/settings.json` that an earlier sdd wrote (delete it rather than editing it by hand), and no longer reports a customized `sdd.yaml` as something to fix.

### Removed
- The v0.6 Claude Code skills (`/sdd-spec`, `/sdd-plan`, …), `.claude/agents/sdd-reviewer.md` and the `sdd` entry in `.mcp.json`: the plugin replaces them. There are no aliases.
- `sdd spec approve --from-worktree` / `sdd plan approve --from-worktree`: there is one copy of each artifact.

### Upgrading a project
- Install the new binary (`go install github.com/darkcarard/quipu-sdd/cmd/sdd@latest`), then in each project run `sdd init --agent claude --check` and do what its "To finish" list says. It lists the v0.6 files the plugin replaces as `obsolete` (`.claude/skills/sdd-*/`, `.claude/agents/sdd-reviewer.md`, the `sdd` server in `.mcp.json` and `"sdd"` in `enabledMcpjsonServers` of `.claude/settings.local.json`), each with what to do: delete the file, or only the sdd entry when it holds other things. If `.claude/settings.json` is still what v0.6 wrote, it says so: delete it and run `sdd init --agent claude` to write the new one; otherwise it prints the entries to add by hand (the marketplace, the plugin, the `mcp__plugin_quipu_sdd__*` allow rule, the new deny rule for `sdd quick drop`). Each person installs the plugin: `claude plugin install quipu@quipu-sdd --scope project`, then restarts Claude Code.
- Features created before v0.7 keep their layout (specs and records in the project checkout) and continue as before; new features start on their branch.
- Add `commands:` to `sdd.yaml` if you want quick changes in a project whose technical specs disagree on the commands (a project without the section uses the technical specs' ones).
- Codex and Antigravity projects need nothing new.

## v0.6.0 (2026-12-02)

### Added
- `sdd mcp` adds a note to its tool results once the `sdd` binary was upgraded after the server started (the agent keeps the old version until the MCP server is reconnected): v0.5.0 users saw v0.4.0 lint results this way.
- `task_done`, `group_verify` and validation say when `go test` took results from its cache (`[go test ./..., 97ms, 12 of 12 packages cached by go test]`), so a fast pass is not a mystery. To run every test every time, write `go test -count=1 ./...` in the technical spec's commands.

### Fixed
- The amendment delta shown by `sdd spec approve --functional` no longer contradicts itself (*changes no IDs: the behavior … changes*): it says which IDs the amendment rewords, adds and retires, that rewording alone still changes what the feature requires, that such an amendment can be spec-only (no plan groups), and that a change of wording with the same meaning is an erratum.
- An amendment opened by an older `sdd` (without the base texts) now names the reworded IDs: they are compared with the approved functional spec, and kept when the amendment approves its own.
- The plan's "keep features to roughly 3–8 groups" warning counts only the original plan's groups, not those added by amendments (each amendment has its own limit, `limits.amend_max_groups`).
- The guard hook no longer denies a Python or Node script fed by a heredoc (`python3 - <<'EOF'`) that only mentions a human-only command in its text, as when an agent edits a note, as long as the script cannot start processes (`subprocess`, `os.system`, `child_process`, `eval`, dynamic imports and the like still make it checked). `sdd approve --help` and the other human-only commands with `-h`/`--help` as their first argument are allowed: they only print the usage.
- The guard hook also denies a human-only command passed as an argument list (`subprocess.run(['sdd', 'approve', 'G1'])`), which got through before.

### Changed
- `guide change` says when an amendment edits an ID in place (an FR narrowed while its ACs stay valid; an AC whose tests still prove the new text) and when it retires it for a new ID (an AC whose expected outcome changes).

### Upgrading a project
- Nothing to reinstall: the guard hook (`sdd hook pre-tool-use`) and the guides are in the binary. After upgrading, reconnect the `sdd` MCP server (`/mcp` in Claude Code) or restart the agent session; from this version on, `sdd mcp` itself says when that is needed.

## v0.5.0 (2026-12-02)

### Added
- **Spec-only amendments.** An amendment may have no plan groups: the specs change to say what the code already does (for example, narrowing an FR the code already enforces), and the plan approval closes it with nothing to implement. `lint` warns that it has no groups.
- An amendment can be opened over edits already made to the functional or technical spec: it starts from the approved versions, so those edits become its delta. The delta also names the IDs whose text changes (*amendment A1 changes FR-001, FR-007*).

### Changed
- **Errata fix wording only.** A functional erratum of a merged feature that changes the text of FRs, NFRs or ACs is refused unless the user confirms with `sdd spec approve <feature> --functional --erratum` that their meaning is unchanged; otherwise the message points to `sdd amend`. Approvals now record a hash of each requirement's text (`texts` in `state.json`); for older approvals the last committed version is compared.
- `guide change` and `/sdd-change` say when a change of meaning is an amendment, and when an amendment is spec-only.

### Upgrading a project
- Nothing to reinstall: `guide change` is served by the binary.

## v0.4.0 (2026-12-02)

### Added
- **Fixes after the merge** (M9, first lane; see `docs/design/M9.md`). `sdd fix new <feature> <AC-###>... --title "<defect>"` (MCP `fix_new`) opens fix `F#` of a merged or baseline feature, anchored to the approved criteria the code does not meet, and writes `specs/<feature>/fixes/F#.md`. `sdd fix approve <feature> F#` (human-only) approves it; then it runs like one more group on its own worktree and branch (`sdd/<feature>-F#`), with `sdd review F#`, `sdd approve F#`, `sdd revise F#`, `sdd validate` and `sdd merge`. `group_verify` also requires that a fix leaves `specs/` and `.sdd/` alone, adds a test with `covers:` for an anchor, and stays within `limits.fix_max_files` (5) and `limits.fix_max_lines` (150), tests excluded. The commit carries `SDD-Fix`; `sdd trace` lists it under the anchors and `sdd status` shows every fix. `sdd fix drop` (human-only) closes one without merging.
- **Amendments after the merge** (M9, second lane). `sdd amend <feature> --title "<change>"` (MCP `amend_open`) opens amendment `A#` of a merged feature and appends `## Amendment A#` to its plan. While it is open, the specs may add IDs and retire others (`sdd spec approve` shows the delta), and the plan gains up to `limits.amend_max_groups` groups under that section; `sdd plan approve` checks that the earlier groups did not change and that the new IDs are covered. It then runs on its own worktree and branch (`sdd/<feature>-A#`) like a feature's groups, with `SDD-Amendment` in its commits; after `sdd merge` its groups are part of the feature. `sdd amend drop` (human-only) closes one without merging. New optional task field `retires: [AC-###]`.
- **`/sdd-change`** skill and `guide change`: the agent classifies a request on a merged or baseline feature (fix, amendment, new feature or erratum), agrees on the lane with the user and drafts the fix record or the amendment. `sdd status` on a merged feature and `sdd revise` point to it.
- New limits in `sdd.yaml`: `fix_max_files`, `fix_max_lines` and `amend_max_groups` (defaults 5, 150 and 2; a project without them uses the defaults).

### Changed
- `sdd revise` on a merged feature suggests `/sdd-change`: a fix, an amendment or a new feature; an erratum that changes IDs suggests `sdd amend`.

### Upgrading a project
- Run `sdd init --agent <agent>` again to install the `/sdd-change` skill (existing files are left as they are).
- The guard hook (`sdd hook pre-tool-use`) already denies `sdd fix approve`, `sdd fix drop` and `sdd amend drop` to the agent. Projects set up before this version do not list them in their permission rules (`.claude/settings.json`, `.codex/rules/sdd.rules`); add them by hand if you want the second layer (`sdd init --agent <agent> --check` prints the snippets).

## v0.3.4 (2026-12-02)

### Fixed
- **Group review reports.** The review brief gave a relative report path, so a reviewer could write it in the project checkout or in the worktree, and a report in the worktree went into the next group commit (and into the diff of the next review). The brief now gives the absolute path inside the worktree; the report stays out of the group's diff, checkpoints and commit, and survives `sdd resume --discard`; a new review replaces it, so only the last one is kept; and `sdd approve` commits it on the feature branch in a commit of its own (`sdd(<feature>): review G2`, trailers `SDD-Feature` and `SDD-Review`), so it is merged with the code it reviews.
- `sdd revise` on a feature whose groups are all approved (implemented, validated or merged) explains why it cannot be revised and what to do instead: approve an erratum for a wording fix in a merged feature's specs or plan, or start a new feature for new or changed behavior.
- `sdd revise` without `-m` prints its usage.
- The guard hook no longer denies a command that only mentions a human-only command inside a heredoc that stores text (`cat >> notes.md <<'EOF'`, a commit message through `git commit -F -` or `$(cat <<'EOF' …)`). A heredoc fed to a shell or interpreter, or piped on, is still checked.

### Upgrading a project
- Nothing to reinstall. A report written before this version in the project checkout (`.sdd/features/<feature>/reviews/G*.md` left uncommitted) can be committed by hand; one already inside a group commit stays there.

## v0.3.3 (2026-11-26)

### Fixed
- Clearer lint warnings for IDs listed after another feature's ID: they name the ID that starts the list and say how the ID is checked (`FR-010 follows admin-auth/FR-008 in a list, so it is checked against admin-auth: write admin-auth/FR-010, or separate it from the list if it means this spec's FR-010`), instead of "follows a admin-auth/ ID … an unqualified ID always means this spec's own".

## v0.3.2 (2026-11-26)

### Changed
- An unqualified ID that follows a qualified one in a list (`admin-auth/FR-008, FR-010`) is still read as that feature's, and spec lint now reports it so it is written qualified (`admin-auth/FR-010`).

### Fixed
- Backticks around IDs (`` `admin-auth/FR-008`, `FR-010` ``) broke a list, so the second ID was taken as the spec's own.

## v0.3.1 (2026-11-26)

### Fixed
- Spec lint only reported the first ID of a list written after another feature's name (`admin-auth FR-008, FR-010`); every listed ID is now taken as that feature's. A list after a qualified ID (`mock-domain/FR-001, FR-002`) is qualified too.
- `sdd status` showed the worktree and the branch of a merged feature after they were removed or deleted. It now shows where the feature was merged and only the worktree and branch that still exist, and the Next text suggests `sdd clean` or `git branch -d` only when there is something to remove.

## v0.3.0 (2026-11-26)

### Added
- An unqualified `covers:` reference in a test file that another feature's plan also declares, to an ID both features define, is reported as ambiguous by `sdd sync check` and `sdd validate` (a warning that suggests `covers: <feature>/AC-###`).
- **Errata after the merge.** Editing a merged feature's spec or plan keeps it `validated`; approving the edit (same IDs) restamps the derived artifacts instead of asking to re-approve the plan. An edit that adds, deletes or renumbers IDs is refused: new behavior goes in a new feature.
- `sdd spec approve` and `sdd plan approve` refuse when the artifact was edited in the feature's worktree and differs from the project checkout's copy, which is the one they approve; `--from-worktree` copies the worktree's version first.
- Spec lint reports an ID written right after another feature's name (`mock-domain FR-012`) and suggests `mock-domain/FR-012`; sync checks that a `<feature>/<ID>` reference names an existing feature that defines the ID.

### Fixed
- Re-approving the specs and plan of a merged feature moved it back to `plan-approved`, and `sdd status` suggested `sdd implement`. A merged feature now always shows as `validated` (states already affected are repaired when loaded).
- `sdd validate` on a merged feature recreated the worktree from the old branch and left its records uncommitted. It now runs in the project checkout, removes a clean leftover worktree and commits the records; `sdd status` points to `sdd clean` when a worktree is left.
- Unqualified `covers:` references in a test file shared by several features were reported as "not defined" or "ambiguous" in every feature that touched the file. In a file another feature's plan declares, a reference now belongs to the feature whose commit wrote the line (its `SDD-Feature` trailer, via `git blame`); only lines no feature wrote are still reported as ambiguous.

### Upgrading a project
- No integration files changed: `sdd init` is not needed.
- A feature merged with an older version and later left in `plan-approved` shows as `validated` again; the next command that writes its state stores it. Do not run `sdd implement` on it.
- `sdd spec lint` may now warn about references like `other-feature AC-001` in existing specs: write them as `other-feature/AC-001` (in a merged feature, approve the edit as an erratum).

## v0.2.1 (2026-11-25)

### Fixed
- Re-approving the specs and the plan of a feature whose groups were already approved left it in `plan-approved`, so `sdd validate` refused to run until an extra `sdd implement`. The feature now returns to `implemented` (or `implementing` when the re-approved plan has groups still to do).
- `covers:` references are scoped to their feature: an unqualified `covers: AC-001` counts only in files the feature changed, so another feature's tests no longer satisfy (or trigger warnings about) this feature's criteria. Qualify a reference as `covers: <feature>/AC-001` to use it from any file.

## v0.2.0 (2026-11-23)

### Added
- **Side-by-side diffs in your editor.** `sdd review` opens each changed file of the group before ↔ after in VS Code, VSCodium, Cursor or Windsurf (the first found), without blocking the terminal; the right side is the worktree file, so you can edit it there. Choose the editor with `review.editor` in `sdd.yaml` or `SDD_REVIEW_EDITOR`; `none` prints the diff. Without an editor or a graphical session the diff is printed as before. `--no-open` shows only the summary.
- **Expert review of a group** with the new `sdd-review` skill (`/sdd-review G2`, `$sdd-review G2` in Codex): it reviews the group's changes against the criteria they cover, the language profile, the technical spec and the project's guardrails (`CLAUDE.md`, `AGENTS.md`, …), and writes `.sdd/features/<feature>/reviews/G2.md`. In Claude Code it runs in the new `sdd-reviewer` subagent, so your session only receives the summary. It is advice: it never edits code, approves or revises.
- `review_context` takes a `group` (or no arguments) for that brief; `sdd review [<group>] --context` is its CLI form.

### Upgrading a project
- Run `sdd init --agent <your agents>` again to add `sdd-review` (and, for Claude Code, `.claude/agents/sdd-reviewer.md`).
- Codex, Antigravity and generic setups: `AGENTS.md` gained a line on the review brief. `sdd init` keeps your copy; delete it and re-run if you have not edited it.

## v0.1.0 (2026-11-17)

First public release: the four gated phases (specify, plan, implement, validate), brownfield adoption, `sdd merge`, group IDs in `sdd review|approve|revise`, the guard hook, and agent setup for Claude Code (verified end to end), Codex CLI and Antigravity CLI.
