# /sdd implement: implement the next tasks

1. If no feature was given, call `status`: use the feature being implemented if there is only one, otherwise ask the user which one.
2. If its plan is approved but it is not being implemented yet, start it by running `sdd implement <feature>` in the shell. If every group is approved, run `sdd validate <feature>` instead, report the result and stop: the user merges with `/sdd merge <feature>`.
3. Follow the guide below: call `task_next` and do what it says, task by task, until it or `group_verify` says to stop.
4. When you stop, tell the user what happened and what to type next: `/sdd review G<n>` to see the changes, `/sdd expert-review G<n>` for an expert review, then `/sdd approve G<n>` or `/sdd revise G<n> <what to change>`.

Never run `sdd approve`, `sdd revise`, `sdd resume`, `sdd clean` or `sdd merge` yourself.
