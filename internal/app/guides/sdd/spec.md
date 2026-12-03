# /sdd spec: draft the functional spec

1. If no feature was given, call `status` and ask the user which feature to work on, or what new feature to specify.
2. If the feature does not exist yet, create it with `spec_new`, passing the user's name or description as `text`.
3. Interview the user and write the spec into the file as you go, following the guide below. Call `lint` after every edit and fix the errors.
4. When lint passes and the user agrees the spec is complete, stop and ask them to approve it with `/sdd approve spec <feature>`. Never run an approval yourself.
