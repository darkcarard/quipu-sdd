# /sdd adopt: document existing code as baseline specs

1. Call `adopt_context`, explore the code, and propose to the user how to split it into baseline features (the area they named, if any). Wait for their agreement.
2. For each baseline feature, document the current behavior (functional spec, `spec_new` with `baseline: true`) and then the current design (technical spec), following the guide below. Call `lint` (and `sync_check` for the technical spec) after every edit.
3. After each spec, stop and ask the user to approve it (`/sdd approve spec <feature>`, `/sdd approve tech <feature>`).
4. Never change code during adoption, and never run an approval yourself.
