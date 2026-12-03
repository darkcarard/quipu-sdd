# Changing a merged feature

Once a feature is merged (or baselined), a change to its code goes through one of three lanes. Classify the request first and propose the lane to the user; the user's approval confirms it.

| The request | Lane |
|---|---|
| The code does not do what an approved AC says | **fix** (`fix_new`) |
| A small change of what the feature does: a criterion changes, is added or is retired | **amendment** (`amend_open`) |
| What an FR or AC requires changes (narrower, wider or different), but the code already behaves that way | **spec-only amendment**: an amendment with no plan groups |
| New capability, or more than `limits.amend_max_groups` groups of work | **new feature** with `depends_on: [<feature>]` (`guide functional`) |
| Wording only: a typo, a clearer phrase, the same meaning | **erratum**: edit the spec, same IDs; the user approves it |

If the behavior is not described by any AC, it is not a fix: it is an amendment (or a new feature). A feature has at most one fix or amendment open; `status` shows it.

An erratum never changes what a requirement means. Narrowing or widening an FR or AC (a condition added, a case excluded, a limit changed) is an amendment even when no code changes: its approval records the delta. When an erratum rewords FRs or ACs, `/sdd approve spec <feature>` names them and the user confirms it keeps their meaning with `--erratum`; tell the user which lane you think it is and why. Edits already made can stay: open the amendment over them.

## Fix

1. Call `trace` on the AC to find the code and tests, and confirm the defect (reproduce it if you can).
2. Call `fix_new` with the feature, the anchor ACs and a one-line title. It writes `specs/<feature>/fixes/F#.md` with the expected behavior filled in.
3. Fill in **Observed** (what happens instead), **Cause** (if known) and **Regression test** (the test that will fail before the fix and pass after it, with `covers: AC-###`). Run `lint`.
4. Ask the user to approve it with `/sdd approve F#`, then to start it with `/sdd implement <feature>`.
5. Implement it like a group (`guide implement`): `task_next`, change the code in the fix's worktree, add the regression test with `// covers: AC-###`, `task_done`, `group_verify`. A fix never touches `specs/` or `.sdd/` and stays within `limits.fix_max_files` / `fix_max_lines` outside tests; if it cannot, stop and tell the user it is an amendment or a new feature.
6. The user reviews (`/sdd review F#`, `/sdd approve F#`), validates and merges (`/sdd validate <feature>`, `/sdd merge <feature>`).

## Amendment

1. Call `amend_open` with the feature and a one-line title. It appends `## Amendment A#: <title>` with a `- motivation:` line to the plan.
2. Edit the functional spec: change text in place, add new IDs (next free numbers) and retire IDs with `~~AC-003~~`; never delete or renumber. To decide between editing an ID in place and retiring it for a new one, ask whether what proves it still holds: keep the ID and edit its text when its ACs (for an FR) or the tests that cover it (for an AC) still prove the new text, e.g. an FR's statement narrowed while its ACs stay valid; retire it and add a new ID when they no longer do, e.g. an AC whose expected outcome changes, so its tests must change and no `covers:` line keeps pointing at a different requirement. Retiring an FR retires its ACs too, so do it only when they change. Run `lint`. The user approves it with `/sdd approve spec <feature>`, which shows the delta.
3. Update the technical spec (map the new IDs in Requirement Traceability and Testing Strategy). Run `lint` and `sync_check`; the user approves it with `/sdd approve tech <feature>`.
4. Fill in the motivation and add one or two groups under the amendment's section (none for a spec-only amendment: then the plan approval closes it, and it says the code already does what the specs now say, so check that first with `trace` and the tests), numbered after the last group, in the usual format (`guide plan`). Do not edit the earlier groups, except to drop a retired ID from their `covers`. A task that removes or rewrites the code or tests of a retired ID lists it in `retires: [AC-###]`. Run `lint`; the user approves with `/sdd approve plan <feature>`.
5. The user starts it with `/sdd implement <feature>`; implement its groups as usual (`guide implement`), with a test `covers:` line for every AC they cover.
6. The user reviews, validates and merges; the groups then belong to the feature.
