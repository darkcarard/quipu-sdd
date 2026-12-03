# /sdd plan: draft the implementation plan

1. If no feature was given, call `status` and ask the user which feature to plan.
2. Both specs must be approved. If they are not, tell the user what is missing and stop.
3. If `plan.md` does not exist yet, create it with `plan_new`.
4. Propose the groups to the user, then write the plan following the guide below; its coverage checklist lists every ID the plan must cover. Call `lint` after every edit and fix the errors.
5. When lint passes and the user agrees, stop and ask them to approve it with `/sdd approve plan <feature>`. Never run an approval yourself.
