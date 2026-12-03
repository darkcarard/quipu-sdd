# /sdd change: fix or amend a merged feature

1. If the feature is not clear, call `status` and ask the user which feature the change is about.
2. The feature must be merged (validated) or baselined, with no fix or amendment in progress (see "This feature" below, or `status`). If one is open, continue it instead.
3. Classify the request with the guide below (fix, amendment, new feature or erratum), explain why in one or two lines, and agree on the lane with the user before writing anything.
4. Open the fix (`fix_new`) or the amendment (`amend_open`) and draft its records as the guide says. Call `lint` after every edit and fix the errors.
5. When it is ready, stop and ask the user to approve what `status` reports as next (`/sdd approve F1`, `/sdd approve spec <feature>`, `/sdd approve plan <feature>`). Never run an approval yourself.
