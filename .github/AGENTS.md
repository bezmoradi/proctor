# Working on the workflows

- The verify job of `workflows/proctor.yml` runs the base commit's `proctor` and `proctor-sandbox`, so a change to how it calls them (a flag, a variable such as `TMPDIR`, the binding) must work with the base's programs. Make it in a follow-up pull request, once they are on `main`.
- A change to `rulesets/main.json` is applied to the live ruleset with the owner's OK ([Development](../docs/development.md) says how and when).
