# /sdd help: list the subcommands

Show the user the text below as it is (it is already in English; translate it only if the user writes in another language), and nothing else.

```
Quipu: /sdd <subcommand>

Agent work (the agent does it, guided by sdd):
  do <request>              propose a route: quick change, fix, amendment, feature or erratum
  quick <request>           a small change no spec describes: one verified commit (Q1)
  spec <feature or idea>    draft the functional spec (creates the feature and its branch)
  tech <feature>            draft the technical spec
  plan <feature>            draft the plan: groups of small tasks
  implement <feature>       implement the current group, task by task
  expert-review [G1]        a reviewer checks the group before you approve it
  validate <feature>        integration tests and every check; writes report.md
  deep-review <feature>     check the code against each acceptance criterion
  change <feature> <what>   fix or change a merged feature
  adopt [area]              document existing code as baseline specs
  decide <question>         analyze a decision with you (DAR) and draft its ADR
  status [<feature>|Q1]     where everything is, and what to type next
  trace <ID>                follow an ID from the spec to commits and tests

Your actions (run by Quipu as you, never by the agent):
  approve spec|tech|plan <feature>   approve a spec or the plan
  approve G1 | F1 | Q1               approve a group, a fix record, a quick change (merges it)
  approve ADR-001                    accept an architecture decision
  approve                            approve the only thing waiting
  revise G1|Q1 <what to change>      send it back; the agent continues
  review G1|Q1                       open the changes side by side in your editor
  merge [<feature>]                  merge a validated feature into your branch
  drop F1|A1|Q1                      close a fix, amendment or quick change without merging
  resume <feature>                   repair after an interruption
  clean <feature>                    remove a merged feature's worktree
```
