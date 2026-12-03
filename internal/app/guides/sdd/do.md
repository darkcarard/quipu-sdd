# /sdd do: route a request

The rest of the request is something the user wants done. Propose one route, explain why in one or two lines, and agree on it with the user before changing anything.

1. Read the request. Call `status` for the features, and `trace` on the IDs or features it touches; read the code involved.
2. Pick the route:

| Route | When | Then |
|---|---|---|
| **quick** | No specified behavior changes, and the change is small: refactor, dependency bump, config, logging, messages, docs, cleanup | `guide` topic `quick` |
| **fix** | The code does not do what an approved AC of a merged or baselined feature says | `guide` topic `change` |
| **amendment** | What a merged feature does changes: a criterion changes, is added or is retired | `guide` topic `change` |
| **feature** | A new capability, or too big for the other routes | `guide` topic `sdd-spec` |
| **erratum** | Only the wording of a spec or plan is wrong | edit it; the user approves it (`/sdd approve spec <feature>`) |

   A feature still in progress (not merged) changes through its own specs and plan, not through these routes: say so.
3. When the user agrees, follow the guide of that route. For quick, `sdd` checks the size and the `covers:` lines when you call `group_verify`: if it refuses, come back here with what it said.
