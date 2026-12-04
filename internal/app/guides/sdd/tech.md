# /sdd tech: draft the technical spec

1. If no feature was given, call `status` and ask the user which feature to work on.
2. The functional spec must be approved (see "This feature" below, or `status`). If it is not, tell the user what is missing and stop.
3. If `technical.md` does not exist yet, create it with `spec_new` (`technical: true`).
4. Study the code base, agree on the design with the user, and write the spec following the guide below. A significant decision with no ADR in `specs/decisions/` stops you: propose `/sdd decide` to the user first. Call `lint` and `sync_check` after every edit and fix the errors.
5. When both pass and the user agrees, stop and ask them to approve it with `/sdd approve tech <feature>`. Never run an approval yourself.
