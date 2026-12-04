# Spec Guidelines

These are the rules every spec and plan must follow. Items marked **[lint]** are enforced by `sdd spec lint` or by plan validation, and an approval is refused while any of them fails. Items marked **[warn]** produce warnings only.

## Project Layout

```
<project>/
  sdd.yaml
  specs/
    <feature>/            # kebab-case, e.g. user-signup
      functional.md       # Phase 1: WHAT and WHY
      technical.md        # Phase 1: HOW
      plan.md             # Phase 2: groups and tasks
    decisions/            # project-wide ADR-###-<slug>.md and DAR-###-<slug>.md
  .sdd/
    templates/            # project copies of the templates (customizable)
    profiles/             # language best-practice profiles (customizable)
    features/<feature>/   # state, journal, sessions, report
    decisions/            # ADR approvals (state.json) and journal
```

- One directory per feature. The **feature name** is unique and stable, because it is used in directory names, the lock file and the branch `sdd/<feature>`. It must be: **[lint]**
  - lowercase ASCII letters and digits in words joined by single hyphens (`user-signup`, `api-v2`);
  - at most 40 characters;
  - not reserved: Windows device names (`con`, `prn`, `aux`, `nul`, `com1`–`com9`, `lpt1`–`lpt9`) or the subcommands `new`, `lint`, `approve`, `chat`, `check`, `help`; and `decisions`, the project's decisions directory.
- `sdd spec new` also accepts free text and derives the name from it: lowercase, accents removed (`á→a`, `ñ→n`, `ß→ss`), every other symbol becomes a hyphen, and a long name is cut at a word boundary, dropping trailing connectors such as `de`, `con` or `of`. `"Registro de Usuarios (v2)!"` becomes `registro-de-usuarios-v2`. Use `--name` to choose the name yourself.
- The free text is kept as the feature **title**, together with an optional `--description`, in `.sdd/features/<feature>/state.json`. They sit outside the approved specs, so changing them never requires a re-approval: use `sdd feature describe <feature> --title "…" --description "…"` (journaled as `feature.describe`). Every command accepts the feature name, the original text or the title.
- Cross-feature dependencies are declared in the frontmatter (`depends_on: [other-feature]`), not by copying content. Depending on a baseline or feature that is not approved yet is a warning. **[warn: sync]**
- A **baseline** feature documents code that already exists (brownfield adoption). Its functional spec carries `origin: existing` in the frontmatter; its specs follow every rule below, but it has no plan (see [WORKFLOW.md](WORKFLOW.md#adopting-an-existing-project-brownfield)).
- Keep a feature small enough that its plan has roughly 3 to 8 groups. Split larger work into several features. **[warn]** Groups added later by amendments do not count: each amendment is limited by `limits.amend_max_groups` instead.

## ID Conventions

| ID | Defined in | Meaning |
|---|---|---|
| `FR-###` | functional.md | Functional requirement |
| `NFR-###` | functional.md | Non-functional requirement (performance, security, …) |
| `AC-###` | functional.md, under an FR | Acceptance criterion |
| `ADR-###` | `specs/decisions/ADR-###-<slug>.md` (project-wide) | Architecture decision; technical specs reference it |
| `DAR-###` | `specs/decisions/DAR-###-<slug>.md` (project-wide) | Analysis behind a decision (not approved) |
| `G#` | plan.md | Task group |
| `T#.#` | plan.md | Task (`T<group>.<n>`) |

- IDs are unique within a feature and are **never reused or renumbered**. Retire an ID by striking it through rather than deleting it: `### ~~FR-004~~ (removed)` for a requirement, `- ~~AC-007~~ (removed)` for a criterion. Each approval records the IDs it approved, so an approved ID that later disappears is reported. **[lint]**
- Number IDs with three digits, sequentially, in order of creation. Malformed IDs (`FR-1`) and gaps in the numbering are reported. **[lint]**
- Every ID that is referenced must be defined. Referencing a retired ID is a warning. **[lint]**
- Outside its feature, an ID is referred to as `<feature>/<ID>` (`mock-domain/FR-012`). An unqualified ID always means the spec's own: an ID written right after another feature's name (`mock-domain FR-012`, `` `admin-api`'s AC-018 ``) is reported so it can be qualified, instead of being checked against this spec; so is every ID listed after it (`admin-auth FR-008, FR-010 and FR-011`). Likewise, in `mock-domain/FR-001, FR-002` the second ID is read as `mock-domain/FR-002` (it is checked against `mock-domain`, not this spec) and reported so it is written qualified too. **[lint, warning]** Backticks around the IDs do not break a list. **[lint, warning]** A qualified reference must name an existing feature that defines the ID. **[lint: sync, warning]**

## Functional Spec (`functional.md`)

Describes **what** the system must do and **why**. It does not describe how.

Required sections **[lint]**:
1. Summary
2. Problem & Goals
3. Non-Goals
4. Users & Scenarios
5. Functional Requirements
6. Non-Functional Requirements
7. Constraints
8. Open Questions
9. Glossary

Rules:
- Each `FR-###` is a level-3 heading `### FR-###: <title>` followed by a single testable statement using "must" or "should". **[lint: heading and ID format; warn: must/should]**
- Each FR has at least one `AC-###` bullet (`- **AC-###:** Given …, when …, then …`) written as **Given / When / Then**. An AC may continue on indented lines. **[lint]**
- Each NFR is measurable, with a number and a unit where possible (e.g. "p95 < 200 ms"). **[warn]**
- NFRs are bullets (`- **NFR-###:** …`) or level-3 headings under Non-Functional Requirements.
- **Open Questions must be empty before approval.** HTML comments and a bare "None" or "N/A" count as empty. **[lint]**
- Template placeholders such as `<requirement title>` must be replaced. **[lint]**
- No implementation details such as framework names, datastores or code blocks. **[warn: keyword heuristics]**
- Use the Glossary terms consistently across both specs.

## Technical Spec (`technical.md`)

Describes **how** the approved functional spec will be built.

Required frontmatter **[lint]**:
```yaml
language: go               # selects .sdd/profiles/<language>.md
functional_hash: <sha256>  # filled in automatically on approval
commands:
  build: go build ./...
  lint: go vet ./...
  test: go test ./...
  integration: go test -tags=integration ./...
```

`build`, `lint` and `test` are required **[lint]**; an empty `integration` command is a warning, because `sdd validate` then runs no integration tests. A missing `.sdd/profiles/<language>.md` is a warning. sdd runs the commands as written: `go test` reuses cached results of unchanged packages, and the verify output says so (`2 of 3 packages cached by go test`); write `go test -count=1 ./...` to run every test every time.

Required sections **[lint]**:
1. Overview
2. Architecture
3. Components
4. Data Model
5. Interfaces / APIs
6. Requirement Traceability
7. Error Handling
8. Testing Strategy
9. Decisions
10. Risks

Rules:
- The **Requirement Traceability** table maps every `FR-###` and `NFR-###` to one or more components. **[lint]**
- The **Testing Strategy** maps every `AC-###` to a test level (unit, integration or e2e). Several levels may be listed, separated by commas or slashes. **[lint]**
- Both tables are read from their first column (one or more IDs) and second column (comma-separated components or levels). **[lint]**
- **Decisions** lists the project ADRs the design relies on, one bullet each: `- ADR-012: <title>`, or `None.`. A referenced ADR must exist in `specs/decisions/` **[lint]**; a superseded or deprecated one is a warning **[lint, warning]**; approval is refused while one is not accepted **[approval]**. ADRs are not defined here; a `### ADR-###` definition in a spec written before v0.8 stays valid as a decision local to that feature. See [Decisions](#decisions-specsdecisions).
- Layers named in Architecture should match the layers used by the plan. **[warn]**

## Decisions (`specs/decisions/`)

Project decisions are shared by every feature and live in the project checkout. `sdd decision new adr|dar "<title>"` (MCP `decision_new`) creates them from `.sdd/templates/adr.md` and `dar.md` with the next ID; `decisions` is a reserved feature name.

**ADR** (`ADR-###-<slug>.md`):

```markdown
---
id: ADR-001
title: Go + SQLite + htmx for the V1
status: proposed          # proposed | accepted | superseded | deprecated (set by sdd)
date: 2026-12-14
deciders: []
supersedes: []            # accepted ADRs this one replaces
superseded_by: ""         # set by sdd
dar: "DAR-001"            # the analysis, if any
---
## Context
## Decision
## Consequences
```

**DAR** (`DAR-###-<slug>.md`): frontmatter `id`, `title`, `date`, `adr` (set by sdd when the ADR is accepted); sections Question, Criteria (a table with weights adding up to 100%), Alternatives, Evaluation (a table: each alternative scored 1–5 per criterion, with the weighted total) and Recommendation.

Rules:
- The file name matches `id`; IDs are sequential and never reused. A new ADR's number also skips the ADRs that older technical specs define inline. **[lint]**
- Every section is present **[lint]**; an empty section is a warning **[lint, warning]**, and an ADR with an empty section cannot be accepted **[approval]**.
- `dar`, `supersedes` and `superseded_by` name existing decisions of the right kind. **[lint]**
- `status: accepted` is valid only through `/sdd approve ADR-###`; an accepted ADR edited afterwards is reported until it is accepted again as an erratum. **[lint]**
- One decision per ADR. A change of mind is a new ADR that supersedes the old one.

## Plan (`plan.md`)

Generated by the agent and reviewed by the user. Its structure is fixed so that it can be parsed:

```markdown
## G1: <group title>
- layer: domain
- depends_on: []
- goal: <one sentence>

### T1.1: <task title>
- covers: [FR-001, AC-001]
- files: [internal/order/order.go, internal/order/order_test.go]
- done_when: <observable completion condition>
- verify: <how to check it, normally a unit test name or pattern>

<short description of the change>
```

Rules **[lint]**:
- Groups are numbered `G1, G2, …` in order, and tasks `T<group>.<n>` from 1 within their group.
- Every group lists `layer`; `depends_on` and `goal` are expected **[warn]**. Groups are ordered by layer: returning to an earlier layer, or using a layer the technical spec's Architecture section does not name, is a warning.
- `depends_on` only references earlier groups, so the dependency graph is acyclic.
- Every `FR-###` and `AC-###` is covered by at least one task, and tasks cover only defined, non-retired FR, NFR and AC IDs. An uncovered NFR is a warning.
- Each task touches at most `limits.max_files_per_task` files (default 5).
- Every task lists `covers`, `files`, `done_when` and `verify`.
- Unit tests for a task live in the same group as the task.

An **amendment** of a merged feature (see [WORKFLOW.md](WORKFLOW.md#amendments-after-the-merge)) adds its groups at the end, under its own section, numbered after the last group:

```markdown
## Amendment A1: <title>
- motivation: <why the behavior changes, and why it is not a fix or a new feature>

## G4: <group title>
...
### T4.1: <task title>
- covers: [FR-002, AC-004]
- retires: [AC-003]     # optional: retired IDs whose code or tests this task removes or rewrites
...
```

Amendments are numbered `A1, A2, …` in order and need a motivation **[warn]**. Within an amendment, groups are ordered by layer on their own. Every ID in `retires` must be retired in the functional spec **[lint]**.

## Tests and Traceability

Every test that verifies an acceptance criterion references it in a comment, so that `sdd trace`, `sdd sync check` and `sdd validate` can find it:

```go
// covers: AC-003
func TestSignup_RejectsDuplicateEmail(t *testing.T) { … }
```

The marker is `covers:` (any case) followed by one or more IDs on the same line (`# covers: AC-001, AC-002` in Python, `// covers: AC-003` in TypeScript, and so on). Any file git sees counts, except those under `specs/` and `.sdd/`. Every AC of an approved group needs at least one reference **[lint: sync]**.

IDs are numbered per feature, so a reference counts for a feature only in files that feature changed (its group commits, plus uncommitted changes in its worktree): another feature's `covers: AC-001` is not taken for this one's `AC-001`. To reference a criterion from a file the feature did not change, or in a test file shared by several features, qualify it: `covers: user-signup/AC-003`. A qualified reference counts only for the feature it names. In a file that another feature's plan also declares, an unqualified reference belongs to the feature whose commit last wrote that line (its `SDD-Feature` trailer, found with `git blame`), so each feature's tests keep counting for it. When no feature wrote the line (it is not committed yet, or was committed outside sdd) and the other feature defines the ID too, it is reported as ambiguous **[lint: sync, warning]**: qualify it. If only the other feature defines the ID, the reference is taken as that feature's and not reported.

## Approval and Sync Rules

- Approval records the approver (from `git config user.name/email`), the time, the SHA-256 of the artifact, the hashes of its sources and the IDs it defines. It is journaled as a `spec.approve` or `plan.approve` action.
- Approving the technical spec or the plan first stamps the current source hashes into its frontmatter.
- Editing an approved artifact sends it back to drafting. Every artifact downstream of it becomes **stale** (see [WORKFLOW.md](WORKFLOW.md#staleness-rule)).
- The sync checks that apply to an artifact must pass before it is approved: spec ↔ spec for the technical spec, spec ↔ plan (coverage) for the plan. An artifact can only be approved once its sources are approved and current.
