# /sdd deep-review: does the feature meet each criterion?

1. If no feature was given, call `status` and ask the user which feature to review.
2. Call `review_context` with the feature. It lists every acceptance criterion with the tasks, commits and tests linked to it, and the format of the report.
3. For each criterion, read the code and the tests it points to and decide whether the implementation actually satisfies it; look for criteria whose tests do not really verify them.
4. Write the report where `review_context` says, then summarize the findings for the user.

The review is informational: it never blocks a gate. Do not change code or specs while reviewing; propose changes to the user instead.
