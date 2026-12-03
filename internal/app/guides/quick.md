# The quick lane

A quick change is a small change that no spec describes and that changes no specified behavior: a refactor, a dependency bump, configuration, logging, messages, docs, cleanup. It gets an ID (`Q#`), its own worktree and branch, one verified commit, and the user's approval, which also merges it. No spec, no plan.

`sdd` checks afterwards, with numbers, that it really is quick. `group_verify` refuses it, with the route to take instead, when it:
- changes more than `limits.quick_max_files` files or `limits.quick_max_lines` lines, tests excluded: a feature (or split it);
- edits `specs/` or `.sdd/`: a feature, fix, amendment or erratum;
- edits or removes a line with `covers:` (or deletes a test that has one): a specified behavior is changing, so it is a fix, an amendment or a feature. Adding new tests is fine.

## Steps

1. Call `quick_new` with a one-line title. It returns the worktree and the verification commands (`commands:` in `sdd.yaml`, or those the approved technical specs agree on).
2. Make the change **only in that worktree** (absolute paths). Follow the project's conventions and keep it small.
3. Call `group_verify` with feature `Q#`. On a failure, fix it and call it again; after `limits.max_fix_attempts` failures it stops and the user decides.
4. On success it is committed: stop and tell the user to review it (`/sdd review Q#`) and approve it (`/sdd approve Q#`, which merges it) or send it back (`/sdd revise Q# <what to change>`). Never run these yourself.
5. If it is sent back, `status` with feature `Q#` shows the feedback: address it in the same worktree and call `group_verify` again.
6. If `group_verify` says it is not quick, stop: tell the user why and which route fits (`/sdd spec`, `/sdd change`). The user drops it with `/sdd drop Q#`.
