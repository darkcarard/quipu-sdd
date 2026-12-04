# SDD Workflow

Every unit of work is a **feature**. Each feature lives in `specs/<feature>/` (artifacts) and `.sdd/features/<feature>/` (state and audit), on its own branch `sdd/<feature>` until it is merged. A feature moves through four phases, and a human approval gate separates each one from the next. Small changes that no spec describes take the [quick lane](#quick-changes) instead.

You drive everything from Claude Code with `/sdd <subcommand>`. The command tables below give, for each step, what you type there and, in the purpose, the `sdd` command it runs, which also works in a terminal.

```text
 Phase 1: Specify            Phase 2: Plan        Phase 3: Implement             Phase 4: Validate
┌────────────────────────┐  ┌──────────────┐  ┌──────────────────────────────┐  ┌──────────────────┐
│ functional ⇄ user      │  │ agent drafts │  │ per group G1..Gn:            │  │ integration tests│
│   ✔ approve functional │─▶│ plan.md      │─▶│  tasks → build/lint/test →   │─▶│ sync check       │
│ technical ⇄ user       │  │ ✔ approve    │  │  commit → ✔ review gate      │  │ report.md        │
│   ✔ approve technical  │  │   plan       │  │                              │  │                  │
└────────────────────────┘  └──────────────┘  └──────────────────────────────┘  └──────────────────┘
          ▲                         ▲                         ▲
          └──────── /sdd status / /sdd trace / sdd sync check (available at every phase) ─────────┘
```

## Who Does What

The LLM work is done by Claude Code, under the user's subscription (see [BRIEF.md](BRIEF.md)). `sdd` never calls a model. The split is the same in every phase:

| Role | Does | Through |
|---|---|---|
| **Agent** | Interviews the user, drafts and edits specs and the plan, implements tasks, fixes failures | The `sdd` MCP server (or the CLI from its shell), following the steps `sdd guide sdd-<subcommand>` gives it |
| **`sdd`** | Creates artifacts from templates, lints, checks sync and coverage, hands each task to the agent, verifies, commits, journals | Its own code, deterministically |
| **User** | Answers the agent, approves specs and the plan, reviews each group, merges | `/sdd approve …` and the other human actions typed in Claude Code, which Quipu's prompt hook carries out; or the `sdd` CLI in a terminal |

Approval and review commands are human-only: they are not exposed as MCP tools, and the project's settings deny them to the agent (see below).

### Setup

**`sdd init` never modifies a file that already exists.** It creates the files that are missing; for each one that exists, it leaves it untouched and prints the snippet to add by hand (and `sdd init --check` reports what is still missing). Its own ephemeral paths are ignored through `.sdd/.gitignore`, so the project's `.gitignore` is not touched either.

Claude Code gets Quipu as a plugin, `quipu`, published by this repository's marketplace (`quipu-sdd`, `.claude-plugin/marketplace.json`; the plugin's files are under `plugin/`). It brings:
- the `/sdd` skill (also `/quipu:sdd`): `/sdd <subcommand> [args]` for everything, agent work and your own actions (`/sdd help` lists them; see [Subcommands](#subcommands)). The skill is small: for each piece of agent work it asks `sdd guide sdd-<subcommand>` for the steps;
- the `sdd` MCP server (`sdd mcp`; its tools are `mcp__plugin_quipu_sdd__*`);
- the `sdd-reviewer` subagent that `/sdd expert-review` launches (see [Expert review of a group](#expert-review-of-a-group));
- a `UserPromptSubmit` hook (`sdd hook user-prompt-submit`): when your prompt **starts** with `/sdd approve`, `revise`, `review`, `merge`, `resume`, `clean` or `drop`, `sdd` carries it out as you, outside the model, and shows the result (its first line is `✔ …` or `✘ …`; Claude Code frames it as "blocked by hook"). No model turn is spent. Only the first line is the command (lines after it are not used), except for `revise`, whose feedback may take several lines. `revise`, and approving a group when more groups remain, also pass the result to the agent, which continues. The journal records these actions with `via: prompt`;
- a `SessionStart` hook that warns when the plugin and the `sdd` binary have different minor versions.

`sdd init --agent claude` writes only `.claude/settings.json`: the marketplace (`extraKnownMarketplaces`) and the plugin (`enabledPlugins`), `allow` for the plugin's MCP tools and for `sdd implement`/`sdd validate`, `deny` rules for the human-only commands (`Bash(sdd approve *)` and the like; deny rules take precedence over any allow rule) and the guard hook on the Bash tool. The guard stays in the project settings so that it holds for anyone who has not installed the plugin yet.

Each person on the project installs the plugin once: add the marketplace (once per machine; harmless if it is already there), then install the plugin:

```sh
claude plugin marketplace add darkcarard/quipu-sdd
claude plugin install quipu@quipu-sdd --scope project
```

Projects set up by sdd v0.6 have `.claude/skills/sdd-*/`, `.claude/agents/sdd-reviewer.md` and an `sdd` server in `.mcp.json`; the plugin replaces them, and `sdd init --agent claude` (or `--check`) lists them as `obsolete` for you to delete.

**The guard hook.** Claude Code runs `sdd hook pre-tool-use` before every shell command the agent issues. The hook denies any command that contains a human-only `sdd` command anywhere (`bash -c`, `env`, `xargs`, `$(…)`, a path to the binary, or an argument list such as `['sdd', 'approve']` in a script). Text in a heredoc that only stores it (`cat >> notes.md <<'EOF'`, a commit message through `git commit -F -` or `$(cat <<'EOF' …)`) may mention those commands, unless the command line also names a shell or interpreter (`bash`, `sh`, `eval`, `source`, `xargs`, `python`, …) or pipes the heredoc on. A Python or Node script fed by a heredoc (`python3 - <<'EOF'`) may also mention them when it has no way to start processes (no `subprocess`, `os.system`, `child_process`, `eval`, dynamic imports…): such a script only computes and edits files. `sdd <command> --help` (or `-h`) is allowed, since it only prints the usage; Claude Code's deny rules still refuse it, as they match the command's prefix. Hooks run on the agent's tool calls only; what you type at the prompt goes through the `UserPromptSubmit` hook instead, which is what tells you apart from the agent. The deny rules are a second layer that matches the command as typed, so a wrapper such as `bash -c "sdd approve G2"` gets past them. Together they guard against mistakes and well-meant shortcuts, not against an agent set on getting around them (it could edit `state.json`); the approvals' git identity and the journal record who approved.

### Subcommands

| You type | Kind | What happens |
|---|---|---|
| `/sdd do <request>` | agent work | The agent proposes a route for the request (quick change, fix, amendment, feature, erratum) and follows it once you agree |
| `/sdd quick <request>` | agent work | A [quick change](#quick-changes) |
| `/sdd spec <feature or description>` | agent work | Drafting the functional spec (creates the feature and its branch if needed) |
| `/sdd tech <feature>` · `/sdd plan <feature>` | agent work | Drafting the technical spec · the plan |
| `/sdd implement <feature>` | agent work | Implementing tasks until the current group is ready for review (it starts the implementation if needed) |
| `/sdd expert-review [<group>]` | agent work | An expert review of the group under review, before you approve it |
| `/sdd validate <feature>` · `/sdd deep-review <feature>` | agent work | Validation · a semantic review of the code against the acceptance criteria |
| `/sdd change <feature> <request>` | agent work | Fixing or changing a merged or baseline feature (see [Fixes after the merge](#fixes-after-the-merge)) |
| `/sdd adopt [area]` | agent work | Documenting an existing project as baseline specs (see [Adopting an existing project](#adopting-an-existing-project-brownfield)) |
| `/sdd decide <question>` | agent work | Analyzing a decision with you (DAR) and drafting its ADR (see [Decisions](#decisions)) |
| `/sdd status [<feature>\|<Q#>]` · `/sdd trace <ID>` | agent work | Shows the status or the trace |
| `/sdd approve [spec\|tech\|plan <feature> \| <G#\|F#\|Q#\|ADR-###> \| <feature>]` | human action | Approves what you name; with nothing, the only thing waiting for approval |
| `/sdd revise [<G#\|Q#> \| <feature>] <what to change>` | human action | Sends a group or quick change back to the agent, which continues |
| `/sdd review [<G#\|Q#>]` · `/sdd merge [<feature>]` | human action | Opens the changes in your editor · merges a validated feature |
| `/sdd resume <feature>` · `/sdd clean <feature>` · `/sdd drop <F#\|A#\|Q#>` | human action | Repairs after an interruption · removes a merged feature's worktree · closes a fix, amendment or quick change without merging |

### MCP tools

`sdd mcp` serves these tools; it finds the project from its working directory (the nearest `sdd.yaml` at or above it). Each tool calls the same code as the CLI command next to it and returns the same text. State changes made through MCP are journaled as `agent:<client>`. `status`, `guide`, `spec_new`, `plan_new`, `lint`, `sync_check` and `trace` are available from M3; the others arrive with the phase that needs them.

| Tool | Purpose | CLI equivalent |
|---|---|---|
| `status` | Phase, artifact statuses and the next action | `sdd status` |
| `guide` | Instructions, format rules and template for `workflow`, `functional`, `technical`, `plan`, `implement`, `adopt`, `change`, `quick` and `decide`, plus the status of a given feature and, for `plan`, its coverage checklist | `sdd guide <topic> [--feature <feature>]` |
| `spec_new` | Create a feature and its functional spec, or its technical spec | `sdd spec new` |
| `plan_new` | Create `plan.md` from the template, with the source hashes stamped | `sdd plan new` |
| `lint` | Lint the feature's artifacts (plan validation included); with feature `decisions`, only the project's decisions | `sdd spec lint` |
| `sync_check` | spec↔spec and spec↔plan consistency | `sdd sync check` |
| `trace` | Follow an ID through the chain (also `ADR-###`, `DAR-###`, `Q#`) | `sdd trace` |
| `task_next` | Start (or resume) the next task, or return pending review feedback | `sdd task next` |
| `task_done` | Verify the current task and checkpoint it | `sdd task done` |
| `group_verify` | Verify the whole group and squash it into one commit | `sdd group verify` |
| `review_context` | With a group (or no arguments): the brief for an expert review of that group. With only a feature: specs, plan, commits and test references for a deep review | `sdd review [<group>\|<feature>] --context` |
| `adopt_context` | An inventory of an existing project for `/sdd adopt` | `sdd adopt --context` |
| `fix_new` | Open a fix of a merged or baseline feature and write its record | `sdd fix new` |
| `amend_open` | Open an amendment of a merged feature | `sdd amend` |
| `quick_new` | Open a quick change (`Q#`) on its own worktree; `group_verify`, `status` and `trace` take its `Q#` | `sdd quick new` |
| `decision_new` | Create a project decision, a DAR or an ADR, from its template with the next ID | `sdd decision new` |

## State Machine

The feature state is stored in `.sdd/features/<feature>/state.json`:

| State | Meaning | Leaves via |
|---|---|---|
| `functional-drafting` | Functional spec being written with the agent | `sdd spec approve --functional` |
| `functional-approved` | Functional spec frozen at a hash | technical spec created (`/sdd tech` or `sdd spec new --technical`) |
| `technical-drafting` | Technical spec being written | `sdd spec approve --technical` |
| `technical-approved` | Both specs frozen | plan created (`/sdd plan` or `sdd plan new`) |
| `plan-drafting` | Plan written, awaiting review | `sdd plan approve` |
| `plan-approved` | Plan frozen | `sdd implement` |
| `implementing` | Groups being executed (see group states) | last group approved |
| `implemented` | All groups committed and approved | `sdd validate` passes |
| `validated` | Integration tests and sync checks pass | — (`sdd merge` records the merge; the phase stays) |
| `baselined` | Baseline feature: both specs approved, describing code that already exists (no plan, no implementation) | a revision of the baseline specs |

Up to `plan-approved`, the phase is **derived from the artifacts**: their existence, the approvals in `state.json` and the current content hashes (see the staleness rule below). Editing a file by hand or pulling a teammate's changes is therefore always reflected by `sdd status`, and an edited or stale artifact reopens its `*-drafting` phase. From `implementing` onwards, the phase stored in `state.json` is kept as long as every artifact is still approved. When the specs or the plan of a feature whose implementation already started are edited and re-approved (before `sdd merge`), the feature returns to `implemented` if every group of the plan is still approved, or to `implementing` otherwise (for example, the plan gained a group); a validated feature must be validated again. An edit that only fixes wording can instead be approved as an **erratum** with `--erratum` (`/sdd approve spec <feature> --erratum`): the IDs must not change, the derived specs and plan are restamped and stay approved, and the phase stays where it was (a validated feature goes back to `implemented`, to be validated again). The stored phase is updated on the next command that writes state, such as an approval. A merged feature always stays `validated`: an edit to its specs or plan is an erratum (see [Errata after the merge](#errata-after-the-merge)).

**Group states:** `pending → in-progress → awaiting-review → approved`. A `sdd revise` request sends a group from `awaiting-review` back to `in-progress`.

**Task states:** `pending → in-progress → done`, plus `failed` and `interrupted`.

### Staleness Rule
Each approval stores the SHA-256 of the approved artifact. Each downstream artifact stores the hashes of its sources:
- `technical.md` stores `functional_hash`.
- `plan.md` stores `functional_hash` and `technical_hash`.

These source hashes are **stamped automatically** into the frontmatter when the downstream artifact is created and again when it is approved, and the approval in `state.json` records them as well. Hashes normalize CRLF to LF, so a checkout with `core.autocrlf` does not look like an edit.

If a source changes after approval, every artifact that depends on it becomes **stale**. The feature cannot move forward until the stale artifacts are reconciled and approved again. For example, editing an approved functional spec makes both the technical spec and the plan stale.

## Phase 1: Specify (agent + user, iterative)

| Command | Who | Purpose |
|---|---|---|
| `/sdd spec <feature or description>` | user → agent | Draft the functional spec with the agent |
| `sdd spec new <feature or "Free text"> [--name <feature>] [--title "<title>"] [--description "<text>"]` | user or agent | Create `specs/<feature>/functional.md` from the template and record the feature name, title and description (see [feature names](SPEC_GUIDELINES.md#project-layout)) |
| `sdd spec lint [<feature>]` | user or agent | Deterministic guardrail checks (see [SPEC_GUIDELINES.md](SPEC_GUIDELINES.md)) |
| `/sdd approve spec <feature>` | **user** | `sdd spec approve <feature> --functional`: freeze the functional spec (lint must pass) and commit the feature's records (see below) |
| `/sdd tech <feature>` | user → agent | Draft the technical spec. Only allowed after functional approval |
| `sdd spec new <feature> --technical` | user or agent | Create `technical.md` from the template |
| `/sdd approve tech <feature>` | **user** | `sdd spec approve <feature> --technical`: freeze the technical spec (lint + sync must pass, and every ADR it references must be accepted; see [Decisions](#decisions)) |

**A feature lives on its own branch from `spec new` until it is merged.** In a git repository with commits, `spec new` creates the worktree `.sdd/worktrees/<feature>` on branch `sdd/<feature>` (from the project checkout's `HEAD`), and the specs, the plan, the records (`.sdd/features/<feature>/`) and later the code all live there; every approval commits the specs and records on that branch. The project checkout's branch does not change until `/sdd merge`, so nothing Quipu commits lands on `main` or on an unrelated branch. `sdd status` shows each feature's branch, and `spec_new`/`status` give the agent the paths in the worktree. Without git (or before the first commit) the feature is created in the project checkout and the output says why. Baseline features (adoption) and features created before v0.7 stay in the project checkout.

A worktree that is gone (removed by hand, or a branch fetched on another machine) is recreated from the branch by the next command that names the feature, with the records of the branch's last commit. `/sdd clean` refuses to remove the worktree of a feature that is not merged yet, since its specs and records live there.

The drafting loop:
1. The agent calls `guide` for the guidelines and the template, and `spec_new` if the artifact does not exist yet.
2. It interviews the user, drafts or updates sections in the file, and asks clarifying questions.
3. After every edit it calls `lint` and fixes what it can; it raises what needs a decision as a question, and keeps Open Questions in the spec until they are answered.
4. When lint passes and the user is satisfied, the agent asks the user to run the approval command. It never approves.

The agent edits only the spec being drafted. Its conversation lives in the host agent's own session history; `sdd` journals the artifacts' creation and approval, and the state lets a new session pick up where the last one stopped.

Ordering is strict: functional first, then technical. The technical spec must map every `FR-###` and `NFR-###` to at least one component, and every `AC-###` to a test type.

## Phase 2: Plan (agent drafts, user approves)

| Command | Who | Purpose |
|---|---|---|
| `/sdd plan <feature>` | user → agent | The agent drafts `specs/<feature>/plan.md` from both approved specs |
| `sdd plan new <feature>` | user or agent | Create `plan.md` from the template, with the source hashes stamped |
| `/sdd approve plan <feature>` | **user** | `sdd plan approve <feature>`: freeze the plan (validation and coverage must pass) |

The agent calls `guide` with topic `plan` and the feature. Besides the format and rules, it returns a **coverage checklist** built by `sdd` from the approved specs: every active FR and AC with its text and the components or test level the technical spec assigned to it, the NFRs, the file limit from `sdd.yaml`, the Architecture section (whose layers the groups must follow) and the language. The agent proposes the groups to the user, creates the plan with `plan_new`, writes it, and calls `lint` until validation, coverage and the layer check pass. Then it asks the user to review and approve.

Plan rules:
- **Groups (`G#`)** are ordered by layer, for example `domain → persistence → service → interface → integration`. Each group must be implementable and testable once the groups before it are done. Dependencies (`depends_on`) may only point to earlier groups.
- **Tasks (`T<group>.<n>`)** are small enough to review by hand: at most `limits.max_files_per_task` files each (default 5).
- Every `FR-###` and `AC-###` must be covered by at least one task.

Validation (deterministic):
- IDs are unique and correctly formatted.
- The `depends_on` graph is acyclic and points only backwards.
- Every requirement and criterion is covered.
- Every referenced ID exists in the specs.
- Tasks stay within the size limits.
- Every group's layer is named in the technical spec's Architecture section (a warning otherwise).

## Phase 3: Implement (agent implements, `sdd` verifies, user reviews each group)

| Command | Who | Purpose |
|---|---|---|
| `sdd implement <feature>` | user or agent | Start the first group in the feature's worktree (`.sdd/worktrees/<feature>`, branch `sdd/<feature>`; created or repaired from the current `HEAD` for features that do not have one yet). The repository needs at least one commit |
| `/sdd implement <feature>` | user → agent | Work through the group's tasks with `task_next` / `task_done`, then `group_verify` |
| `sdd task next <feature>` / `sdd task done <feature> [--summary "…"]` | agent | CLI forms of the MCP tools |
| `sdd group verify <feature>` | agent | CLI form of `group_verify` |
| `/sdd review [<group>\|<feature>] [--diff \| --no-open]` | **user** | Show the group: its commit, tasks with covered IDs and the agent's summaries, the verification results, the changed files and any files changed outside the declared ones. The changes open side by side in your editor (see [Viewing the changes](#viewing-the-changes)); `--diff` prints the full diff instead, `--no-open` shows only the summary |
| `/sdd expert-review [<group>]` | user → agent | Optional: an expert review of the group before you approve it (see [Expert review of a group](#expert-review-of-a-group)) |
| `/sdd approve [<group>\|<feature>]` | **user** | Approve the group under review; the agent's next `task_next` starts the next group |
| `/sdd revise [<group>\|<feature>] <feedback>` | **user** | `sdd revise … -m "<feedback>"`: send the group back with feedback; the agent continues and gets it from `task_next` |
| `/sdd resume <feature> [--discard] [--force-unlock]` | **user** | Repair state after an interruption (see [TRACEABILITY.md](TRACEABILITY.md)) |
| `/sdd clean <feature> [--force]` | **user** | Remove the worktree of a merged feature, or of a feature created before v0.7 (the branch and its commits are kept, and the next command that needs the worktree recreates it). A feature on its branch keeps its worktree until it is merged |

For each group:
1. `task_next` returns the next pending task, or the one still in progress after an interruption: its description, `files`, `done_when`, `verify`, the text of every FR and AC it covers, the worktree path and the language profile `.sdd/profiles/<language>.md`. To keep the agent's context small, the profile's content goes only with the first task of each group and with a resumed task; other tasks get its path. The task becomes `in-progress`.
2. The agent implements the task in the worktree, with unit tests that reference the criteria (`covers: AC-###`).
3. `task_done` runs the technical spec's `build` command in the worktree. If it fails, the output goes back to the agent and the task stays in progress. If it passes, `sdd` makes a **WIP checkpoint commit**, marks the task `done` and reports any changed file that the task did not declare.
4. When every task is done, `group_verify` runs `build`, `lint` and `test`. A failure goes back to the agent to fix and counts as one fix attempt; after `limits.max_fix_attempts` the group is marked `failed` and the agent stops and tells the user. It also fails when the group moves a `covers:` line out of another feature's tests (a removed line written by that feature's commit, and an added one with the same unqualified IDs): moved as it is, the line would count for this feature, so its IDs must be qualified (`covers: <other-feature>/AC-001`).
5. On success `sdd` **squashes** the WIP commits into one group commit:
   ```
   feat(<feature>): G2 <group title>

   SDD-Feature: <feature>
   SDD-Group: G2
   SDD-Tasks: T2.1, T2.2, T2.3
   SDD-Covers: FR-001, AC-001, AC-002
   SDD-Run: <run-id>
   ```
6. The group moves to `awaiting-review`. `group_verify` tells the agent to stop and ask the user to review; `task_next` returns "stop" until the user approves, and after the approval it starts the next group.

The agent never commits itself, and a group never advances while the code fails to build or its tests fail. After `sdd revise`, `task_next` returns the feedback (and the group's changes so far) instead of a task; the agent addresses it and calls `group_verify` again, which squashes the group into a single commit once more. Records committed by approvals while the group was open (an erratum, a re-approved plan) stay in their own commits, below the group's. A `failed` group also goes back to the agent through `sdd revise`, with guidance. If a spec or the plan is edited during implementation, the feature leaves `implementing` (it becomes stale) and every implementation command stops until the artifacts are re-approved.

`review`, `approve` and `revise` take the group ID (`sdd approve G2`): it names the feature being implemented whose current group it is, and must be that group. With no argument they act on the only feature being implemented; a feature name works too, and is needed when two features have the same current group.

### Viewing the changes

`sdd review` opens every changed file of the group side by side (before ↔ after) in a VS Code-compatible editor: `code`, `codium`, `cursor` or `windsurf`, the first one found on `PATH`. The right side is the file in the worktree, so you can edit it there; the left side is a copy of the version the group started from, written to your user cache directory (`~/.cache/sdd/review/` on Linux), outside the project. The editor returns at once, so neither the terminal nor your agent's shell (`!` in Claude Code) is blocked. At most 30 files are opened; `--diff` shows all of them.

When no editor can be opened (none is installed, or there is no graphical session: no `DISPLAY`/`WAYLAND_DISPLAY` and not a VS Code terminal), `sdd review` prints the full diff instead. Choose the editor with `review.editor` in `sdd.yaml` (`none` always prints the diff), or per machine with the `SDD_REVIEW_EDITOR` environment variable or `.env` entry, which takes precedence.

### Expert review of a group

Before approving, you can ask your agent for an expert review with `/sdd expert-review G2`. The review:
1. starts from `review_context` (`group: G2`): the worktree and the git range of the group, its diffstat, each task with its declared files, undeclared changes, the text of every FR and AC it covers and the agent's summary, the language and its profile, the technical spec, the guardrail files present in the project (`CLAUDE.md`, `AGENTS.md`, `GEMINI.md`, `.github/copilot-instructions.md`), and the report format;
2. reviews the changes as a senior engineer in that language, by those rules: correctness, whether each criterion is really met and tested, error handling and security, the architecture, the profile and the guardrails, needless complexity;
3. writes `.sdd/features/<feature>/reviews/G2.md` in the worktree, at the absolute path the brief gives (recommendation `approve` or `revise`, findings with severity and `file:line`, a verdict per criterion), and returns a short summary.

The report stays out of the group's diff and commit, also after a `sdd revise`: a new review replaces it, so only the last one is kept. `sdd approve G2` commits it on the feature branch in a commit of its own (`sdd(<feature>): review G2`, trailers `SDD-Feature` and `SDD-Review: G2`), so it is merged with the code it reviews; without a report the approval commits nothing extra.

It hands the review to the `sdd-reviewer` subagent, so it runs in its own context and your session only receives the summary. The review is advice: it never edits code, approves or revises. The agent drafts a `sdd revise G2 -m "…"` message from the blocker and major findings; the decision stays yours.

The verification commands run with the project's own shell (`sh -c`, or `cmd /C` on Windows) in the worktree and are killed, with their child processes, after `limits.command_timeout`. Only the tail of a failing command's output goes back to the agent and into the review: `limits.output_tail` characters (6000 by default), which bounds the token cost of failures.

## Phase 4: Validate (integration + synchronization)

| Command | Who | Purpose |
|---|---|---|
| `sdd validate <feature>` | user | Once every group is approved: run the `integration` command in the worktree and every sync check, then write `.sdd/features/<feature>/report.md`. If everything passes, the feature becomes `validated` |
| `sdd sync check [<feature>]` | anyone | Check consistency between artifacts. Available in every phase; the plan ↔ code level applies as soon as implementation has started |
| `sdd trace <ID>` / `sdd trace --matrix <feature>` | anyone | Follow one ID through spec → plan → commits → tests, or print the full matrix (with Commits and Tests columns once implementation has started) |
| `/sdd deep-review <feature>` | user → agent | Semantic review of the code against each AC, written to `.sdd/features/<feature>/deep-review.md` |
| `sdd review <feature> --context` | agent | CLI form of `review_context`: the brief for the deep review |
| `/sdd merge [<feature>]` | **user** | Merge a validated feature (see below) |

The report records the verdict, who validated and when, the branch commit, the approved hash of every artifact, the integration output, every consistency problem, the groups with their commits, and the full traceability matrix. It links `deep-review.md` when one exists.

After validation, `sdd merge <feature>` (or just `sdd merge` when only one feature is validated) merges `sdd/<feature>` into the branch checked out in the project, whatever directory it runs from: a fast-forward when possible, otherwise a merge commit; a merge with conflicts is aborted and nothing changes. It refuses if the branch moved since validation or the worktree has uncommitted code changes. For a feature on its branch, the records are committed there first (validation already commits its report there, so the branch can also be merged as a pull request and recorded afterwards with `sdd merge`), and the merge brings the specs and records into the project. Then it removes the worktree (the branch is kept: delete it with `git branch -d` when you no longer need it), records the merge in `state.json` and the journal, and commits the feature's records. To merge your own way (a pull request, a rebase), do it and then run `sdd merge <feature>` anyway: when the validated work is already in the checked-out branch (even if `sdd/<feature>` was deleted), it merges nothing and only records the merge, removes the worktree and commits the records. `sdd clean` succeeds when there is no worktree left.

### Errata after the merge

Once merged, a feature's code is part of the project, so its specs can still be corrected but its behavior cannot change through them. An edit to a merged feature's spec or plan is an **erratum**: the feature stays `validated`, `sdd status` names the edited file, and the user approves it as usual (`sdd spec approve <feature> --technical`). The approval checks that the IDs did not change (retiring one with `~~` is allowed; adding, deleting or renumbering is refused: open an amendment or describe new behavior in a new feature with `depends_on: [<feature>]`). An erratum fixes wording only, never what a requirement means: when a functional erratum changes the text of FRs, NFRs or ACs, the approval names them and is refused unless the user confirms with `--erratum` that their meaning is unchanged; narrowing or widening one is an amendment, spec-only if the code already behaves that way (see below). The approval then refreshes the source hashes of the artifacts derived from it (`plan.md`, and `technical.md` after a functional erratum) and keeps them approved, so the plan is not re-approved. That restamp changes one frontmatter line in each derived file; the approval commit includes it. `sdd implement` refuses a merged feature.

`sdd validate` on a merged feature runs the integration command and the checks in the project checkout (its code now lives there), removes a leftover worktree that has no uncommitted changes, and commits the feature's records. `sdd clean` on a merged feature also commits them.

### Fixes after the merge

A **fix** changes a merged feature's code so that it meets an acceptance criterion that is already approved, without touching the specs. It also applies to a baseline feature (a bug in adopted code against a baseline AC). A feature has at most one fix or amendment in progress (see [design/M9.md](design/M9.md)).

| Command | Who | Purpose |
|---|---|---|
| `sdd fix new <feature> <AC-###>... --title "<defect>"` | user or agent | Open fix `F#` (numbered per feature, never reused) and write `specs/<feature>/fixes/F#.md`, with the text of the anchored criteria filled in; MCP `fix_new` |
| `/sdd approve F#` | **user** | `sdd fix approve <feature> F#`: approve the record, and with it the classification: the code changes to meet the anchors and the specs do not. Commits the records |
| `/sdd drop F# [--force]` | **user** | `sdd fix drop <feature> F#`: close the fix without merging: its worktree is removed, its branch kept |

The record has the sections Expected (filled in by `sdd`), Observed, Cause (optional) and Regression test. Its lint, shown by `sdd spec lint <feature>` and the approval, requires every anchor to be an active AC of the feature and Observed and Regression test to be filled in.

Once approved, the fix runs like one more group, on its own worktree and branch (`.sdd/worktrees/<feature>-F#`, `sdd/<feature>-F#`, from the project's current `HEAD`): `sdd implement <feature>`, then the agent's `task_next` (task `F#.1`, whose brief carries the record and the anchored criteria), `task_done` and `group_verify`; `sdd review F#`, `sdd approve F#` and `sdd revise F# -m "…"` take the fix's ID like a group's. Besides build, lint and test, `group_verify` requires that:
1. the fix changes nothing under `specs/` or `.sdd/` (if the spec must change, it is an amendment);
2. it adds or changes a line with `covers:` referencing an anchor (the regression test);
3. it changes at most `limits.fix_max_files` files (5) and `limits.fix_max_lines` lines (150), not counting files that contain a `covers:` reference.

The commit is `fix(<feature>): F# <title>` with trailers `SDD-Feature`, `SDD-Fix`, `SDD-Covers` and `SDD-Run`. `sdd validate <feature>` then runs the integration command in the fix's worktree and every sync check, and writes `.sdd/features/<feature>/report-F#.md`; `sdd merge <feature>` merges `sdd/<feature>-F#` and removes its worktree. `sdd trace` lists the fix's commit under its anchors, and `sdd status` shows every fix with its phase (`drafting`, `approved`, `implementing`, `implemented`, `validated`, `merged` or `dropped`).

### Amendments after the merge

An **amendment** changes a merged feature's behavior through its own specs, so they stay the single source of truth: no second feature contradicting the first. It suits a small change (at most `limits.amend_max_groups` groups, 2 by default); a larger one is a new feature with `depends_on: [<feature>]`.

| Command | Who | Purpose |
|---|---|---|
| `sdd amend <feature> --title "<change>"` | user or agent | Open amendment `A#`: it records the IDs and plan groups approved so far and appends `## Amendment A#: <title>` with a `- motivation:` line to `plan.md`; MCP `amend_open` |
| `/sdd drop A# [--force]` | **user** | `sdd amend drop <feature> A#`: close it without merging (revert its spec edits with git) |

An amendment can be opened over edits already made to the specs (not to the plan): it starts from the approved versions, so those edits are part of its delta. While it is open, editing the specs is not an erratum:
1. The functional spec may change the text of IDs, add IDs (the next free numbers) and retire IDs with `~~`, never delete or renumber them. An ID keeps its number while what proves it still holds (an FR whose ACs stay valid, an AC whose tests still pass for the new text); one whose proof must change (an AC with a different expected outcome) is retired for a new ID. `sdd spec approve <feature> --functional` shows the delta it approves (*amendment A1 rewords FR-001, adds AC-004 and retires AC-003: what user-signup requires changes*), says when it can be spec-only, and how to drop it if the meaning should stay the same (then it is an erratum); that approval is the user's confirmation that this is an amendment.
2. The technical spec maps the new IDs and is approved again (it went stale).
3. The new groups go under the plan's `## Amendment A#` section, numbered after the last group, in the usual format; a task may list `retires: [AC-003]` for the retired IDs whose code or tests it removes or rewrites. `sdd plan approve <feature>` also requires that the groups approved before the amendment are unchanged (their tasks may only drop the retired IDs from `covers`), that the amendment has at most the limit of groups, and that every ID it adds is covered by one of its tasks; a retired ID no task `retires` is a warning. That approval approves the amendment.
4. A **spec-only amendment** has no groups (a warning): the specs change to say what the code already does, for example narrowing an FR the code already enforces. Its plan approval closes it (`sdd status` lists it as merged, `spec_only` in `state.json`); there is nothing to implement, validate or merge.

Then it runs like a fix, with only its groups, on `.sdd/worktrees/<feature>-A#` and `sdd/<feature>-A#`: `sdd implement`, the agent's tasks, `sdd review G4`, `sdd approve G4`, `sdd validate` (which also requires every AC its tasks cover to be referenced by a test it changed) and `sdd merge`. Its commits carry `SDD-Amendment: A#` besides the usual group trailers. After the merge its groups are part of the feature: `sdd status`, `sdd trace`, `sync check` and `sdd validate` treat them like the original ones.

Sync levels, each applied as soon as its artifacts exist:
- **spec ↔ spec:** `functional_hash` matches, every FR, NFR and AC is mapped in the technical spec, every ID the technical spec references exists in the functional spec, and every `depends_on` feature exists.
- **spec ↔ plan:** both source hashes match, every FR and AC is covered by a task, and every covered ID exists and is not retired.
- **approvals:** an artifact edited after its approval (`modified`) or whose sources changed after its approval (`stale`) is an error until it is re-approved.
- **plan ↔ code:** every approved group has exactly one commit on `sdd/<feature>` whose `SDD-Group` and `SDD-Tasks` trailers match the plan (a different `SDD-Covers` is a warning); commits on the branch without SDD trailers are reported as made outside `sdd`; every AC of an approved group is referenced by at least one test (`covers: AC-###`, counted only in files the feature changed unless qualified as `covers: <feature>/AC-###`; in a file another feature's plan also declares, an unqualified reference belongs to the feature whose commit wrote the line, by its `SDD-Feature` trailer; one no feature wrote, to an ID both define, is an ambiguity warning), and a reference to an unknown or retired ID is a warning. Test references are searched with `git grep` in every file git sees (outside `specs/` and `.sdd/`), in the worktree or, once it is removed, in the project.

The deep review ("does the code actually satisfy AC-003?") is done by the agent from `review_context`. It only produces a report and never blocks a gate.

## Decisions

Architecture decisions belong to the project, not to one feature: a store, a framework, a protocol, how users sign in. Each one is a file in `specs/decisions/`, shared by every feature and kept in the project checkout (never in a feature's worktree):

- an **ADR** (`ADR-###-<slug>.md`, Architecture Decision Record) is the decision: Context, Decision ("We will …") and Consequences. Its `status` is `proposed`, `accepted`, `superseded` or `deprecated`. You accept it; nobody else can.
- a **DAR** (`DAR-###-<slug>.md`, Decision Analysis and Resolution) is the reasoning behind it: the question, weighted criteria, the alternatives, an evaluation table and a recommendation. It is never approved; its `adr:` names the ADR it resolved into.

| Command | Who | Purpose |
|---|---|---|
| `/sdd decide "<question>"` | user → agent | Analyze the question with the agent and draft the ADR |
| `sdd decision new adr\|dar "<title>" [--dar DAR-###] [--supersedes ADR-###,…]` | user or agent | Create a decision from `.sdd/templates/adr.md` or `dar.md` with the next ID (MCP `decision_new`) |
| `sdd decision list` | anyone | Every decision with its status, and the problems found |
| `/sdd approve ADR-###` | **user** | `sdd approve ADR-###`: accept the ADR and commit it on the project checkout's branch (`sdd(decisions): accept ADR-### …`) |
| `sdd trace ADR-###\|DAR-###` | anyone | Status and approval, the analysis or the ADR it resolved into, supersession, and the features that reference it |

**The interview.** `/sdd decide` works like a spec interview, but the choices are yours:
1. The agent studies the code and the specs involved, and you agree on the question.
2. The agent proposes criteria; you confirm them and **set the weights**.
3. The agent proposes alternatives; you may add one. Only then does it write the DAR.
4. The agent scores each alternative against each criterion, with a reason; you may correct any score.
5. The agent recommends one; **you choose**, possibly another.
6. The agent drafts the ADR (with `dar:` pointing at the analysis) and asks you to accept it.

When you already decided and only want it recorded, the agent skips the DAR and drafts the ADR directly. While drafting a technical spec, a significant decision that no ADR records stops the agent: it proposes `/sdd decide` instead of deciding on its own.

**Rules.**
- A technical spec lists the ADRs it relies on under `## Decisions` (`- ADR-012: Store sessions in SQLite`). Lint reports a referenced ADR that does not exist (error) and one that is superseded or deprecated (warning). Approving the technical spec is refused while an ADR it references is not accepted.
- Accepting an ADR refuses empty sections and broken links (`dar`, `supersedes`). It marks the ADRs it supersedes as `superseded` (with `superseded_by`) and fills in the DAR's `adr:`. Approvals are recorded in `.sdd/decisions/state.json` (with the hash of each ADR) and `.sdd/decisions/journal.jsonl`; a `status: accepted` written by hand, with no approval, is reported as an error.
- An accepted ADR is not edited: a change of mind is a new ADR that `supersedes` it. A wording fix is allowed: lint reports the edit, and accepting it again records an erratum. `sync check` warns when an ADR a feature references is superseded or deprecated after the feature was approved.
- `sdd spec lint` and `sdd sync check` without a feature check the decisions too; `sdd status` lists the ADRs awaiting your approval, and `/sdd approve` alone includes them.
- Technical specs written before v0.8 may still define `### ADR-###` inline: those stay valid as decisions local to that feature. New project ADRs are numbered after the highest inline ADR of any feature, so an ID never names two decisions; `sdd trace` shows both when an older project shares one anyway.

## Quick Changes

Not every change needs a spec. A **quick change** is a small change that no spec describes and that changes no specified behavior: a refactor, a dependency bump, configuration, logging, messages, docs, cleanup. It runs as one verified commit on its own branch, and the user's approval merges it. `/sdd do "<request>"` lets the agent propose the route for a request (quick change, fix, amendment, feature or erratum) and agree on it with you; `/sdd quick "<request>"` takes this lane directly. The agent judges the size up front; `sdd` checks it with numbers afterwards.

| Command | Who | Purpose |
|---|---|---|
| `/sdd do "<request>"` | user → agent | Propose a route for the request and, once agreed, follow it |
| `/sdd quick "<request>"` | user → agent | Make the change as a quick change |
| `sdd quick new "<title>"` | agent | Open `Q#`: record `.sdd/quick/Q#.json`, worktree `.sdd/worktrees/quick-Q#` on branch `sdd/quick-Q#` from the project's `HEAD` (MCP `quick_new`) |
| `sdd quick verify <Q#>` | agent | Escalation checks, then build, lint and test; on success one commit `chore(quick): Q# <title>` with an `SDD-Quick` trailer (MCP `group_verify` with the `Q#`; also `sdd group verify Q#`) |
| `/sdd review <Q#> [--diff \| --no-open]` | **user** | The change's commit, verification results and diff (side by side in your editor, as for a group) |
| `/sdd approve <Q#>` | **user** | Approve it and merge `sdd/quick-Q#` into the branch checked out in the project (fast-forward, else a merge commit; a conflicting merge is aborted), remove its worktree and its branch, and commit its record |
| `/sdd revise <Q#> <feedback>` | **user** | Send it back to the agent with feedback |
| `/sdd drop <Q#> [--force]` | **user** | `sdd quick drop <Q#>`: close it without merging: the worktree is removed, the branch kept |
| `sdd status [<Q#>]` · `sdd trace <Q#>` · `sdd quick list` | anyone | Quick changes in progress (in `sdd status`), one of them, or all |

The escalation checks refuse the change, with the route to take instead, when it changes more than `limits.quick_max_files` files (5) or `limits.quick_max_lines` lines (150), not counting test files; edits `specs/` or `.sdd/`; or edits or removes a line with `covers:` (deleting a test that has one included): a specified behavior is changing, so it is a fix, an amendment or a feature. New tests are fine. After `limits.max_fix_attempts` failed verifications it stops and you decide (`revise` or `drop`).

Quick changes have no technical spec, so their commands come from `commands:` in `sdd.yaml`; an empty one uses the command the approved technical specs agree on. Once merged, `sdd trace <ID>` lists under `quick:` the quick changes that touched the files of the ID's commits. Records and journal (`.sdd/quick/journal.jsonl`) live in the project checkout and are committed on approval and drop.

## Adopting an Existing Project (brownfield)

The four phases above assume new code. A project that already has code first records **what exists** as baseline specs, without changing the code, and then adds new work as ordinary features on top.

| Command | Who | Purpose |
|---|---|---|
| `/sdd adopt` | user → agent | Explore the codebase and document it as one or more baseline features |
| `sdd adopt --context` | agent | CLI form of `adopt_context`: languages, build files, suggested build/lint/test/integration commands (from `Makefile` targets, `go.mod`, `package.json` scripts with the package manager its lockfile implies, `Cargo.toml`, Python, Maven and Gradle files), the top-level layout, test files and existing docs, plus the features sdd already knows. It lists only files git sees (or, outside git, skips vendored and hidden directories) |
| `sdd guide adopt` | agent | The adoption instructions (`guide` topic `adopt`) |
| `sdd spec new <feature> --baseline` | user or agent | Create a baseline feature (`origin: existing` in the functional spec's frontmatter and in `state.json`); MCP `spec_new` with `baseline: true` |
| `/sdd approve spec\|tech <feature>` | **user** | Approve each baseline spec as usual |

The adoption flow:
1. The agent reads `adopt_context`, explores the code and proposes how to split it into baseline features (by capability or module; a small project can use a single `baseline` feature). The user confirms the split.
2. For each baseline feature the agent drafts a **functional spec of the current behavior**: observable requirements and acceptance criteria as the system works today, with known problems recorded as such rather than fixed.
3. It drafts a **technical spec of the current design**: the existing packages as components, the real build, lint, test and integration commands, and the decisions the code shows recorded as [project ADRs](#decisions) (no DAR: they are already made), which you accept before approving the technical spec.
4. The same lint and sync rules apply. When the user approves both specs, the feature becomes `baselined`. There is no plan and no implementation: the code is the implementation.

Afterwards:
- New features declare `depends_on: [<baseline feature>]` and go through the four phases. Their technical specs reuse the baseline's commands and components.
- A baseline has no plan and is never implemented or validated: `sdd plan new` and `sdd plan approve` refuse it, `sync check` reports a `plan.md` in it, and `sdd status` shows its plan as `n/a`.
- Baseline traceability stops at the technical spec: `sdd trace` shows its requirements as implemented by existing code. Existing tests need no `covers:` references; those that have them are linked, and the plan ↔ code checks do not apply.
- `sync check` warns when a feature depends on a baseline that is not (or no longer) `baselined`, or on a regular feature whose functional spec is not approved.
- When a later feature changes adopted behavior, the baseline spec is revised in the same way as any spec (retire or amend its IDs and re-approve): editing it reopens it, and re-approving both specs makes it `baselined` again, so the baseline keeps describing the code as it is.

## Committed Records

`sdd` commits a feature's records, `specs/<feature>/` and `.sdd/features/<feature>/` (specs, plan, state, journal, log, report), where the feature lives:
- until the merge, on its branch `sdd/<feature>` (in its worktree): on every approval of a spec, the plan or a group, at validation (`sdd(<feature>): …`), and right before `sdd merge`, so the merge brings them into the project;
- after the merge, in the project checkout: on every erratum approval, `sdd validate` and `sdd clean` of the feature, and the records of the merge itself.

Features created before v0.7, baselines, fixes and amendments keep their records in the project checkout, committed there on each approval. Quick changes commit `.sdd/quick/` in the project checkout when they are approved or dropped. Accepting an ADR commits `.sdd/decisions/` and the decision files it changed in the project checkout.

Only those paths are committed: whatever else you have staged stays staged. The commits carry an `SDD-Feature` (or `SDD-Quick`) trailer. Outside a git repository, or if the commit fails, the approval still succeeds and `sdd` says what to commit by hand.

## Other agents (experimental)

Codex CLI, Antigravity CLI and other agents are supported as in v0.6 and their integration is frozen: they get every new MCP tool and guide, but no `/sdd` command and no prompt hook, so you run the human-only commands in your terminal (`sdd spec approve <feature> --functional`, `sdd approve G2`, `sdd merge <feature>`). The `/sdd …` lines in `sdd`'s output name the Claude Code commands; in these agents use the matching skill below, or the `sdd` command the tables above give. `--agent` takes a comma-separated list (`sdd init --agent codex,antigravity`); shared files such as `AGENTS.md` and `.agents/skills/` are written once.

| | Codex CLI | Antigravity CLI (`agy`) | Other agents |
|---|---|---|---|
| `sdd init` | `--agent codex` | `--agent antigravity` | `--agent generic` |
| MCP server | `.codex/config.toml` | `.agents/mcp_config.json` | register `sdd mcp` (stdio) yourself |
| Skills | `.agents/skills/`, run as `$sdd-spec` | `.agents/skills/`, run as `/sdd-spec` | — |
| Instructions | `AGENTS.md` and the MCP server | `AGENTS.md` and the MCP server | `AGENTS.md` |
| Guard hook (`sdd hook pre-tool-use`) | `.codex/hooks.json` | `.agents/hooks.json` | — |
| Command rules | `forbidden` in `.codex/rules/sdd.rules` | none at project level | — |
| Verified in a real session | not yet | not yet | — |

**Codex CLI.** `sdd init --agent codex` installs `.codex/config.toml` (the `sdd` MCP server, its tools auto-approved with `default_tools_approval_mode = "auto"`; none of them approves anything), the skills in `.agents/skills/sdd-*/SKILL.md` (run as `$sdd-spec <feature>`, or picked by Codex from their description), `AGENTS.md`, the guard hook on `Bash` in `.codex/hooks.json` and `prefix_rule`s with `decision = "forbidden"` for the human-only commands in `.codex/rules/sdd.rules`. Codex loads `.codex/` only in trusted projects: trust the project when Codex asks, then review and trust the hook with `/hooks` (Codex skips a hook until its exact definition is trusted).

**Antigravity CLI.** `sdd init --agent antigravity` installs `.agents/mcp_config.json` (check it with `/mcp`), the skills (run as `/sdd-spec <feature>`; `/skills reload` if `agy` was already open), `AGENTS.md` and the guard hook on `run_command` in `.agents/hooks.json`. Antigravity only reads command permission lists from your global settings, which `sdd init` does not touch, so the hook is the only project-level guard. For a second layer, add `"deny": ["command(sdd approve)", "command(sdd revise)", "command(sdd resume)", "command(sdd clean)", "command(sdd merge)", "command(sdd spec approve)", "command(sdd plan approve)"]` under `permissions` in `~/.gemini/antigravity-cli/settings.json`. `agy` has no shell mode.

**Other agents.** `sdd init --agent generic` writes an `AGENTS.md` that explains the workflow and lists the CLI commands. Register `sdd mcp` (stdio) as an MCP server if your agent supports it. There is no guard hook: rely on your agent's own permission settings. Gemini CLI reads `AGENTS.md` once it is listed in `context.fileName` in `.gemini/settings.json`.

| Skill | Starts |
|---|---|
| `sdd-spec <feature or "Free text">` | Drafting the functional spec (creates the feature if needed) |
| `sdd-tech <feature>` · `sdd-plan <feature>` | Drafting the technical spec · the plan |
| `sdd-implement <feature>` | Implementing tasks until the current group is ready for review |
| `sdd-review [<group>]` | An expert review of the group under review |
| `sdd-deep-review <feature>` | A semantic review of the code against the acceptance criteria |
| `sdd-adopt [area]` | Documenting an existing project as baseline specs |
| `sdd-change <feature> <request>` | Fixing or changing a merged or baseline feature |

The quick lane has no skill in these agents: ask the agent to follow `sdd guide quick`.

## Commands at a Glance

```
sdd init [--agent claude|codex|antigravity|generic] [--check] [--force] | version | status [<feature>] | guide <topic> [--feature <f>] | mcp | upgrade
sdd adopt --context
sdd feature describe <feature> [--title "<title>"] [--description "<text>"]
sdd spec new [--technical|--baseline]|lint|approve
sdd plan new <feature> | plan approve <feature>
sdd implement | resume | clean <feature>
sdd fix new <feature> <AC-###>... --title "<defect>" | fix approve|drop <feature> <F#>
sdd amend <feature> --title "<change>" | amend drop <feature> <A#>
sdd quick new "<title>" | quick verify <Q#> | quick drop <Q#> [--force] | quick list
sdd decision new adr|dar "<title>" [--dar DAR-###] [--supersedes ADR-###] | decision list   ·   sdd approve ADR-###
sdd review | approve | revise [<group>|<fix>|<Q#>|<feature>]   ·   sdd merge [<feature>]
                                  (review: --diff | --no-open | --context)
sdd task next|done <feature> · sdd group verify <feature>        (used by the agent)
sdd validate <feature>
sdd sync check [<feature>]
sdd trace <ID> | <Q#> | <ADR-###|DAR-###> | trace --matrix <feature>
```
