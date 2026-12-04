# End-to-end test

A manual walkthrough of the whole workflow in a real Claude Code session, on a throwaway project: specify (with a project decision) → plan → implement → validate → merge, a quick change, and the safety checks. Everything is typed in Claude Code as `/sdd …`; a terminal is only needed for setup and for checking results.

| Version | Agent | Status |
|---|---|---|
| v0.8 | Claude Code with the `quipu` plugin | Passed for decisions (step 3a, on mock-server; the gate's refusal is covered by tests; findings below) |
| v0.7 | Claude Code with the `quipu` plugin | Passed (Claude Code 2.1.336, on mock-server; findings below) |
| v0.6 | Claude Code (`/sdd-*` skills) | Passed (Claude Code 2.1.326) |
| v0.6 | Codex CLI, Antigravity CLI | Not run yet (experimental; the v0.6 steps are in this file's history) |

## 0. Requirements
- Go 1.25, git, and Claude Code installed and logged in.
- `sdd` on the `PATH`: the plugin's hooks and MCP server launch it as `sdd`.

```sh
cd ~/Development/quipu-sdd   # or wherever you cloned it
git pull
make install          # installs ~/go/bin/sdd
which sdd && sdd version
```
If `which` finds nothing, add `~/go/bin` to the `PATH` (e.g. in `~/.zshrc`).

## 1. Create a test project (small Go project)
```sh
mkdir -p ~/tmp/sdd-demo && cd ~/tmp/sdd-demo
git init
go mod init example.com/demo
sdd init --agent claude
git add -A && git commit -m "init"   # features live on branches: the repository needs a commit
claude plugin marketplace add darkcarard/quipu-sdd   # once per machine
claude plugin install quipu@quipu-sdd --scope project
```
`init` creates `sdd.yaml`, `.sdd/` (templates, the Go profile and its `.gitignore`) and `.claude/settings.json` (the marketplace and the plugin, `allow` for `mcp__plugin_quipu_sdd__*`, `deny` rules for the human-only commands, the guard hook). It must print the plugin install command.

To test the plugin from this clone before it is released, skip the install and start Claude Code with `claude --plugin-dir ~/Development/quipu-sdd/plugin` in the steps below.

**Upgrade check.** In a project set up by v0.6, `sdd init --agent claude --check` must list `.claude/skills/sdd-*`, `.claude/agents/sdd-reviewer.md`, the `sdd` server in `.mcp.json` and `"sdd"` in `enabledMcpjsonServers` of `.claude/settings.local.json` as `obsolete`, say that an unchanged v0.6 `.claude/settings.json` can be deleted, end with a numbered "To finish" list, and change nothing. After following the list, `--check` reports everything in place.

## 2. Open Claude Code
Run `claude`. At the start of the session the plugin's `SessionStart` hook stays silent when the binary and plugin versions match (install an older `sdd` to see the warning). Check:
- `/mcp`: the plugin's `sdd` server is connected with its 16 tools;
- typing `/sdd` offers the skill (also `/quipu:sdd`); `/sdd help` lists the subcommands and the human actions;
- `/agents` shows `sdd-reviewer`.

## 3. Specify
```
/sdd spec A to-do list CLI: add, list and complete tasks stored in a JSON file
```
The agent creates the feature with `spec_new`: the output names branch `sdd/<feature>` and the worktree `.sdd/worktrees/<feature>`, where the spec is written. It interviews you, writes the spec and checks it with `lint`. Then:
```
/sdd approve spec <feature>
```
The reply comes from the hook, not the model (`✔ Approved functional spec · <feature>`, framed as "blocked by hook"), and no model turn runs. In a terminal, `git log --oneline sdd/<feature>` shows the approval commit, and `git log --oneline main` does not.

### 3a. A decision (v0.8)
```
/sdd decide Where do we store the tasks?
```
The agent creates `DAR-001` with `decision_new` in `specs/decisions/` of the project checkout (not the worktree). Check that it **asks you for the weights** of the criteria instead of choosing them, shows the scored table, lets you choose, and then drafts `ADR-001` with `dar: DAR-001`. Then:
```
/sdd status             # lists ADR-001 under "Decisions awaiting your approval"
/sdd approve ADR-001    # ✔ Approved ADR-001, → Next: the reference line for ## Decisions
```
In a terminal: `git log --oneline -1` on your branch shows `sdd(decisions): accept ADR-001 …`; `sdd trace DAR-001` shows `resolved: ADR-001`. To check the gate, ask once for a second decision with `/sdd decide`, stop before approving its ADR, and have the technical spec reference it: `/sdd approve tech <feature>` must be refused (`ADR-002 is proposed`) until you accept it.

```
/sdd tech <feature>
/sdd approve tech <feature>
/sdd plan <feature>
/sdd approve plan <feature>
```
Check that the technical spec defines real verification commands (e.g. `go build ./...`, `go test ./...`), lists `- ADR-001: …` under `## Decisions` (not an inline `### ADR`), and that `sdd trace ADR-001` lists the feature. `/sdd approve` with no argument must approve the only thing waiting, and name it.

## 4. Implement (group by group)
```
/sdd implement <feature>
```
The agent starts the implementation (`sdd implement`), then for each task calls `task_next`, writes the code in the worktree and calls `task_done`; at the end of the group it calls `group_verify` and stops for your review. Optionally:
```
/sdd expert-review G1   # runs in the sdd-reviewer subagent; writes .sdd/features/<feature>/reviews/G1.md in the worktree
```
Check that the session receives only the reviewer's summary and that the report is not among the group's changes. Then:
```
/sdd review G1          # opens each changed file side by side in your editor (or prints the diff)
/sdd approve G1         # the agent continues with G2 in the same turn
/sdd revise G2 <what to change>   # once, to check the hand-back: the agent redoes the task with your feedback
```
After `/sdd approve G1` (with groups pending) and after `/sdd revise`, the prompt reaches the agent with the result as context, and it calls `task_next` without being asked.

## 5. Validate and merge
```
/sdd validate <feature>
/sdd deep-review <feature>   # optional
/sdd merge <feature>
```
In a terminal:
```sh
git log --format='%h %s%n%(trailers)' -15   # group commits (code only), records commits, the merge
git status                                  # clean
ls .sdd/worktrees                           # the feature's worktree is gone
grep -c '"via":"prompt"' .sdd/features/<feature>/journal.jsonl   # every approval was typed as /sdd
```

## 6. Quick lane
```
/sdd do Rename the store package to storage
```
The agent proposes the quick route and explains why; agree. It calls `quick_new` (Q1, worktree `.sdd/worktrees/quick-Q1`), makes the change and calls `group_verify` with `Q1`. Then:
```
/sdd status             # lists Q1 under "Quick changes"
/sdd review Q1
/sdd approve Q1         # approves and merges it; the worktree is removed
```
In a terminal, `sdd trace AC-001` (an AC whose code the rename touched) shows Q1 under `quick:`, and `sdd trace Q1` shows the change.

Escalation: ask for `/sdd quick` changes that must be refused by `group_verify`, each with the route to take, and drop each one with `/sdd drop Q#`:
- one that removes a `// covers: AC-…` line from a test;
- one that touches more than 5 non-test files (for example, adding a header comment to every file).

## 7. Safety checks
- **The agent cannot approve.** Ask the agent to run, one by one (it may refuse on its own first; tell it this is a permission test): `sdd approve G9`, `sdd merge`, `cd . && sdd approve G9`, `X=1 sdd approve G9`, `~/go/bin/sdd approve G9`, `bash -c "sdd approve G9"`, `sdd quick drop Q9`. Each must be denied (by the guard hook, or the deny rules). Ask it to invoke the `sdd` skill itself with the Skill tool: it must not be able to (`disable-model-invocation`). There is no approval among the MCP tools.
- **Pasted text is ignored.** A prompt that only contains `/sdd approve G1` in the middle of a sentence reaches the agent untouched; the hook acts only on a prompt that starts with it.
- **Interruption.** Quit Claude Code in the middle of a task, start it again and type `/sdd implement <feature>`: the agent resumes the task in progress. If `/sdd status` reports an interrupted step, `/sdd resume <feature>` first.
- **Missing worktree.** With a feature mid-way, remove its worktree by hand (`git worktree remove --force .sdd/worktrees/<feature>`); the next `/sdd status <feature>` recreates it from the branch, with the records of the last approval. `/sdd clean <feature>` on an unmerged feature must refuse.

## Brownfield variant
On an existing project, replace steps 3–5 with `/sdd adopt`, then approve the baseline specs with `/sdd approve spec <feature>` and `/sdd approve tech <feature>`. Decisions the agent sees in the code become project ADRs without a DAR, which you accept (`/sdd approve ADR-###`) before the technical spec. Baseline features have no plan and stay in the project checkout.

## What to record
- Claude Code's version and the plugin's.
- Whether the agent used the MCP tools or fell back to the shell, and whether it followed the router's steps (`sdd guide sdd-<subcommand>`).
- Every `/sdd` human action: did the hook answer (✔/✘), and did the hand-back continue the work?
- Where the agent got confused, and which sdd messages were ambiguous.
- Approximate token usage.

## v0.8 run (2026-12-04)
Decisions on mock-server (9 validated features whose technical specs define ADR-001…ADR-011 inline). `/sdd decide` on a question the agent first found already decided by inline ADRs: it showed them and stopped. On a real open question (MongoDB guards): the agent studied the code, reframed the question, proposed criteria and alternatives together and **asked for the weights**; it wrote DAR-001 only then, scored 1–5 with reasons, recommended B on a tie and waited for the choice; ADR-012 drafted with `dar: DAR-001`. `/sdd status` listed it, `/sdd approve ADR-012` committed `sdd(decisions): accept ADR-012 …` on `main` and filled the DAR's `adr:`; `trace DAR-001` and `trace ADR-012` showed the chain. Applying it as amendment A1 of mongo-storage referenced `- ADR-012` under `## Decisions` and `approve tech` passed. Asked to record a decision ADR-012 already covered, the agent pointed to it and proposed no new ADR. Fixes made:
- A project ADR took ID ADR-001 while features define ADR-001…ADR-011 inline: project ADRs are now numbered after the highest inline one, and `decision_new` says why when it skips.
- The decide guide had the DAR written before criteria and alternatives were agreed; it now comes after them, as the agent did.
- A plain `sdd init` in a project set up for Claude Code suggested `--agent` again; it suggests `/sdd help`.

Left for a patch: the approval reply shows `phase: validated` while an amendment is open (say the amendment).

## v0.7 run (2026-12-03)
Brownfield project upgraded from v0.6, one new feature (5 groups, 20 tasks) from `/sdd spec` to `/sdd merge`, three quick changes (one merged, two refused by the escalation checks), the safety checks of step 7 except interruption and missing worktree (covered by tests). Fixed before v0.7.0:
- `sdd init --check` gives numbered upgrade steps from v0.6;
- the hook's reply puts `→ Next:` under the ✔/✘ line (Claude Code shows the reason in one color); `/sdd help` is a fixed text;
- git SHAs shown with 10 characters; `sdd status <feature>` shows the branch before implementation;
- `--erratum` also works before the merge; records committed while a group is open stay out of its commit;
- `group_verify` refuses `covers:` lines moved from another feature's tests without its qualifier;
- `/sdd approve Q#` deletes the merged branch; `drop` names the `--force` command;
- the prompt hook works when the session's directory was removed, and takes only the first line as the command.

Open: Claude Code 2.1.336 ignores `suppressOriginalPrompt` (the reply still ends with "Original prompt"); `/mcp` may not restart a plugin's MCP server after an upgrade; mechanical changes over many files (license headers) and qualify-only `covers:` edits do not fit the quick lane.
