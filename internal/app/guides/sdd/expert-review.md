# /sdd expert-review: expert review of a group

Launch the `sdd-reviewer` subagent with the Agent tool and give it only the group (and the feature, if given): it calls `review_context`, reviews in its own context, writes the report and returns a summary. Do the review yourself only if that subagent is not available: call `review_context` and follow its brief.

Then give the user a short summary (recommendation, blocker and major findings, report path) and tell them the decision is theirs: `/sdd approve G<n>`, or `/sdd revise G<n> <feedback>` with a feedback message you draft from the findings they want addressed (minor ones included, if they ask). Changes to a group under review go only through `/sdd revise`: never edit its code in the chat.

Do not change code, specs or the plan while reviewing, and never run `sdd approve` or `sdd revise`.
