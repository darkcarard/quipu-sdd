---
name: sdd
description: Quipu (sdd) Spec-Driven Development. The user types /sdd <subcommand> to route a request, make a quick change, specify, plan, implement, change, adopt or review features, record decisions, and to approve them.
argument-hint: help | do | spec | implement | approve … (help lists them)
disable-model-invocation: true
---

Quipu request: `$ARGUMENTS`

Its first word is the subcommand. Use the `sdd` MCP tools; if they are not available, run the same `sdd` commands in the shell (`sdd guide sdd-plan <feature>`, `sdd status`, …).

**Agent work.** For `do`, `quick`, `spec`, `tech`, `plan`, `implement`, `change`, `adopt`, `decide`, `expert-review` and `deep-review`: call `guide` with topic `sdd-<subcommand>` (e.g. `sdd-plan`) and the feature (or `Q#`), if one was given, and follow it; pass the rest of the request on as it says. `do "<request>"` proposes the route for a request (quick change, fix, amendment, feature, erratum); `quick "<request>"` takes the quick lane directly.
- `status [<feature>]`: call `status` and show the result.
- `trace <ID> | <feature>`: call `trace` and show the result.
- `validate [<feature>]`: run `sdd validate <feature>` in the shell (integration tests and every check; writes the report) and summarize the result; when it passes, the user merges with `/sdd merge <feature>`.
- No subcommand, or `help`: call `guide` with topic `sdd-help` and do what it says.
- Anything else: say it is not a Quipu subcommand, and show the list from `guide` topic `sdd-help`.

**Human actions**: `approve`, `revise`, `review`, `merge`, `resume`, `clean`, `drop`. Quipu's prompt hook carries them out as the user before you see the prompt. Never run them yourself, in any form.
- If the hook's result is in your context (a line starting with ✔), do what it says: after `revise` or a group approval, call `task_next` for the feature and continue implementing; after `revise Q#`, address the feedback and call `group_verify` with the `Q#`.
- If there is no such result, the hook did not run: tell the user that the Quipu plugin or the `sdd` binary is missing or outdated (`claude plugin install quipu@quipu-sdd --scope project`, `go install github.com/darkcarard/quipu-sdd/cmd/sdd@latest`), and stop.
