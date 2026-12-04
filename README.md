<p align="center"><img src="docs/assets/quipu-mark.svg" width="112" alt="Quipu logo"></p>

# Quipu

**Spec-Driven Development for coding agents.**

A *quipu* is the Inca record of knotted cords: each knot is a fact, and its place on the cord says how it connects to the rest. Quipu does the same for your code: every requirement is tied to its design, tasks, commits and tests, and every step is recorded.

Quipu's command is `sdd`, a single-binary CLI that drives software development from approved specifications, with a plugin for **Claude Code**: you type `/sdd …` in the agent and never leave it. `sdd` never calls an LLM itself: Claude Code does the reasoning under your existing subscription, and `sdd` owns the specs, the guardrails, the approval gates, verification, commits and the audit trail.

You work in four gated phases:

1. **Specify:** the agent drafts the functional spec, then the technical spec, with you. You approve each one.
2. **Plan:** the agent turns the specs into layered, reviewable task groups. You approve the plan.
3. **Implement:** the agent implements one task at a time on the feature's own branch. `sdd` builds and tests, makes one commit per group, and waits for your review.
4. **Validate:** integration tests run, the specs, plan and code are checked for synchronization, and you merge.

Architecture decisions (a store, a framework, how users sign in) are project records, not buried in one spec: `/sdd decide` analyzes the options with you, **you** set the criteria's weights and choose, and the technical specs reference the ADR you accept.

Small changes that no spec describes (a refactor, a dependency bump) take the **quick lane**: one verified commit that your approval merges. `sdd` checks with numbers that they really are small and change no specified behavior.

Every action is journaled and checkpointed. Requirement IDs can be traced from the spec to commits and tests, and an interrupted run can be resumed.

> Status: **v0.8, decisions.** Project-wide ADRs and the analysis behind them (DARs) in `specs/decisions/`, accepted by you and required by the technical specs that rely on them. Everything goes through `/sdd` in Claude Code. Your approvals (`/sdd approve …`) are carried out by Quipu's prompt hook before the model sees them, so the agent can never approve. Each feature lives on its branch `sdd/<feature>` from its first spec until you merge it. Codex CLI, Antigravity CLI and other agents remain supported experimentally, as of v0.6. See [docs/ROADMAP.md](docs/ROADMAP.md).

## Install

```sh
go install github.com/darkcarard/quipu-sdd/cmd/sdd@latest
# or, from a clone:
make install
```

This repository is the only official source of Quipu (see [SECURITY.md](SECURITY.md)). It needs Go 1.25, git and Claude Code.

**Updating.** Run the same `go install …@latest` and check `sdd version`. The Claude Code plugin updates like any plugin; at the start of a session it tells you when the plugin and the binary versions differ. What changed in each release, and what to do in your projects, is in [CHANGELOG.md](CHANGELOG.md).

## Use in a project

```sh
cd your-project           # a git repository with at least one commit
sdd init --agent claude   # sdd.yaml, .sdd/ and .claude/settings.json (declares the plugin); commit them
claude plugin marketplace add darkcarard/quipu-sdd       # once per machine
claude plugin install quipu@quipu-sdd --scope project   # once per person
```

`sdd init` never modifies an existing file: it creates what is missing and prints what to add by hand for the rest (`sdd init --check` shows what is missing, and the v0.6 files the plugin replaces). Then, in Claude Code:

```text
/sdd spec User signup with email     # the agent interviews you and drafts the functional spec
/sdd approve spec user-signup        # you approve (the agent cannot)
/sdd decide Which database?          # weighted analysis with you, then an ADR → /sdd approve ADR-001
/sdd tech user-signup                # the technical spec   → /sdd approve tech user-signup
/sdd plan user-signup                # the plan             → /sdd approve plan user-signup
/sdd implement user-signup           # the agent implements the first group, task by task
/sdd expert-review G1                # optional: a reviewer subagent checks the group
/sdd review G1                       # you review the changes, side by side in your editor
/sdd approve G1                      # the agent continues with G2; or: /sdd revise G1 <what to change>
/sdd validate user-signup            # once every group is approved: report.md
/sdd merge user-signup               # merge into your branch and remove the worktree

/sdd do Rename the store package     # the agent proposes a route: quick change, fix, amendment, feature
/sdd quick Bump yaml.v3              # a quick change Q1 → /sdd review Q1, /sdd approve Q1 (merges it)
/sdd status                          # where everything is, and what to type next
```

`/sdd help` lists every subcommand. Each one is also an `sdd` command for the terminal (`sdd --help`).

`sdd init` creates the following, and you commit it with your project except the git-ignored ephemeral paths. A feature's specs and records live on its branch, in `.sdd/worktrees/<feature>`, until it is merged; `sdd` commits them there on every approval.

```
sdd.yaml                     # limits and the quick lane's verification commands
specs/<feature>/             # functional.md, technical.md, plan.md
specs/decisions/             # ADR-001-<slug>.md, DAR-001-<slug>.md (in the project checkout)
.sdd/templates/, profiles/   # customizable templates and language profiles
.sdd/features/<feature>/     # state.json, journal.jsonl, log.md, report.md
.sdd/quick/                  # quick changes: Q1.json, journal.jsonl
.sdd/decisions/              # ADR approvals and journal
.claude/settings.json        # the Quipu plugin, permission rules, the guard hook
```

### Other agents (experimental)

`sdd init --agent codex|antigravity|generic` sets up Codex CLI, Antigravity CLI or any agent that reads `AGENTS.md` as in v0.6: skills (`$sdd-spec` in Codex, `/sdd-spec` in Antigravity), the MCP server and a guard hook. You run the human-only commands in your terminal (`sdd spec approve <feature> --functional`, `sdd approve G1`). Their support is frozen: new workflow features reach them through the MCP tools, but the `/sdd` lines `sdd` prints name the Claude Code commands. Details in [WORKFLOW.md](docs/WORKFLOW.md#other-agents-experimental).

## Documentation

- [User manual](https://darkcarard.github.io/quipu-sdd/) ([English](https://darkcarard.github.io/quipu-sdd/MANUAL.html), [español](https://darkcarard.github.io/quipu-sdd/MANUAL.es.html)): the illustrated manual, the place to start (sources in `docs/MANUAL*.html`)
- [docs/BRIEF.md](docs/BRIEF.md): goals, constraints and architecture
- [docs/WORKFLOW.md](docs/WORKFLOW.md): the four phases, the quick lane, state machine and commands
- [docs/SPEC_GUIDELINES.md](docs/SPEC_GUIDELINES.md): spec guardrails and ID conventions
- [docs/TRACEABILITY.md](docs/TRACEABILITY.md): audit journal, traceability and recovery
- [docs/ROADMAP.md](docs/ROADMAP.md): milestones

## Development

```sh
make check   # gofmt check, go vet, go test -race
make build   # bin/sdd
```

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems privately as described in [SECURITY.md](SECURITY.md).

## License

Quipu is licensed under the [Apache License 2.0](LICENSE). Copyright 2026 darkcarard.
