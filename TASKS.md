# Implementation status

| Phase | Status |
| --- | --- |
| 1 · Environment and app | Ubuntu desktop, Go and Wails, React and TypeScript shell. Read the existing Odoo CLI flags, repository remotes, local worktree setting and Claude wrapper. |
| 2 · Worktrees | New, local, remote, PR and detached checkout paths, import, failure journal, status, diff, stage, commit, push, checked removal. |
| 3 · Terminals | Persistent workspace tabs and independent xterm.js PTYs, resize, scrollback search, workspace and repository shells, database and Odoo shells. |
| 4 · PostgreSQL and ports | Allocated or manual ports, new, existing, template and restored databases, size and connection count, paired backups, separately confirmed database drop. |
| 5 · Odoo | Start, stop, restart, configuration, live logs, module jobs, test tags and saved tags. |
| 6 · Claude | Workspace wrapper launch, initial prompt, stored session IDs, multiple conversations and resume control. |
| 7 · GitHub and Runbot | PR lookup and checkout, PR creation, checks and review details, Runbot JSON mappings, parent and child records, commit verification, manual refresh and active polling. |
| 8 · State | Settings, tab metadata, templates and JSON exchange, missing-worktree detection, retained failure records. |
| 9 · Desktop UX | Dark and light themes, searchable and resizable sidebar, tool panels, terminal split and full screen, settings and new-workspace shortcuts. |
| 10 · Build and package | Backend and frontend tests, Ubuntu Debian package, CI and release workflows, operating and architecture guides. |

## Outstanding

- Add an explicit rollback dialog for partially provisioned workspaces. Retry currently keeps valid linked worktrees and resumes provisioning.
- Add the full cleanup checklist with opt-in local branch and filestore deletion, and a guided database reset. The existing removal preserves those resources.
- Add per-version Odoo settings profiles, per-workspace environment overrides, CPU and memory metrics, and saved lists of named test runs. Test tags currently cover Python and Odoo tours supported by the selected server. A version-specific Hoot launch flow remains to be implemented.
- Add simultaneous Community and Enterprise PR links, more detailed Git review controls, persistent polling preferences, and guided Runbot failure triage with actionable log excerpts. The current panel shows API evidence and can copy or send explicit failure context.
- Add the command palette, richer context menus, terminal font preferences, and broader UI automation for form, settings and tab interactions.
- Verify the full two-workspace acceptance workflow against real Odoo versions and authenticated interactive Claude conversations. Git, process and database tests use disposable resources. CI and release workflows still need their first run in the application repository.
