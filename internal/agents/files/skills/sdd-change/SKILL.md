---
name: sdd-change
description: Change a feature that sdd (Spec-Driven Development) already merged or baselined: fix a defect against an approved acceptance criterion, or amend its behavior through its specs. Use when the user reports a bug in, or wants to change, a finished feature.
argument-hint: <feature> <what to change>
---

Change a merged or baseline feature with the user.

Request: {{args}}

Use the `sdd` MCP tools (if they are not available, run the equivalent `sdd` commands in the shell).

1. If the feature is not clear, call `status` and ask the user which feature the change is about.
2. Call `status` for the feature: it must be merged (validated) or baselined, with no fix or amendment in progress. If one is open, continue it instead.
3. Call `guide` with topic `change` and follow it. Classify the request (fix, amendment, new feature or erratum), explain why in one or two lines, and agree on the lane with the user before writing anything.
4. Open the fix (`fix_new`) or the amendment (`amend_open`) and draft its records as the guide says. Call `lint` after every edit and fix the errors.
5. When it is ready, stop and ask the user to run the approval `status` reports as next (`sdd fix approve …`, `sdd spec approve …`, `sdd plan approve …`). Never run an approval command yourself.
