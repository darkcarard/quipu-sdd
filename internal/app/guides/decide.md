# Recording a decision

Decisions belong to the project, not to a feature: one file each in `specs/decisions/`. A **DAR** (Decision Analysis and Resolution) is the reasoning: the question, weighted criteria, alternatives, an evaluation and a recommendation. It is never approved. An **ADR** (Architecture Decision Record) is the decision itself: Context, Decision, Consequences. The user accepts it with `/sdd approve ADR-###`; technical specs then reference it under `## Decisions` (`- ADR-012: <title>`).

You analyze and draft; **the user decides what matters and what is chosen.**

## How to run it

1. Study the specs and the code the question touches, then agree on the question with the user: what has to be decided, and why now. If the user already made the decision and only wants it recorded, skip to step 6.
2. **Criteria:** propose the criteria that follow from the specs, the code and what the user said; the user confirms, removes or adds them. **The user sets the weights** (they add up to 100%): ask, never pick them yourself.
3. **Alternatives:** propose 2 to 4 realistic options and ask whether one is missing. (Criteria and alternatives can be proposed together, in one message.)
4. Once the user agreed on the question, the criteria with their weights and the alternatives, create the DAR with `decision_new` (`kind: dar`) and write Question, Criteria and Alternatives.
5. **Evaluation:** score each alternative against each criterion (1–5) with a one-line reason, and compute the weighted total. Show the table; the user may correct any score. Then write the **Recommendation**. The user chooses, and may choose another option.
6. Create the ADR with `decision_new` (`kind: adr`, `dar` the DAR, `supersedes` any accepted ADR it replaces) and write Context, Decision ("We will …") and Consequences (what gets easier and what gets harder), asking the user what you do not know.
7. Call `lint` with feature `decisions` after every edit and fix the errors.
8. Ask the user to accept it with `/sdd approve ADR-###`. Never run an approval yourself.

## Rules (checked by lint)

- File names are `ADR-###-<slug>.md` and `DAR-###-<slug>.md`; `decision_new` picks the next ID. Never renumber.
- ADR sections: Context, Decision, Consequences. DAR sections: Question, Criteria, Alternatives, Evaluation (a table), Recommendation. An ADR with an empty section cannot be accepted.
- Never edit `status`, `superseded_by` or a DAR's `adr`: `sdd` sets them when the user accepts the ADR.
- One decision per ADR. An accepted ADR is not edited: a change of mind is a new ADR that `supersedes` it. A pure wording fix may be edited; the user approves it again as an erratum.
