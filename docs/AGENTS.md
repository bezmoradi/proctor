# Working on the documentation

`docs/` is the documentation for users and the source of truth for how Proctor behaves.

- Each topic has one page, listed in [README.md](README.md): how-to pages under `guides/`, lookup pages under `reference/`. Say each thing once, on the page that owns it, and link to it from elsewhere.
- Describe only how Proctor behaves now, not how it used to. What a project changes to move up goes in [Upgrading](guides/upgrading.md).
- A new or changed rule ID goes in [Rules](reference/rules.md), a new result reason or report field in [Reports](reference/reports.md), and a new `proctor diff` kind in [`proctor diff`](reference/diff.md).
- The root `README.md` is the landing page: what Proctor is, how it works, installing and the quick start. Change it only when one of those changes.
- The Markdown and link checks cover every tracked `.md` file, so a moved heading must take its links with it.
