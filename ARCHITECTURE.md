# Architecture

The desktop executable embeds a Vite-built React application and exposes Go methods through Wails bindings. It does not require a separate backend server. Tailwind and CSS provide the desktop layout. xterm.js renders each terminal independently and remains mounted when the workspace tab changes.

| Component | Responsibility |
| --- | --- |
| `store.go` | SQLite schema and state, application lock, workspace tabs, preferences, templates |
| `workspace.go` | Linked worktree provisioning and import, port allocation, resource journal, checked removal |
| `database.go` | Native PostgreSQL commands and paired database and filestore backup and restore |
| `process.go` | Structured Odoo commands, server and job process groups, PTY sessions, Claude wrapper launch |
| `integrations.go` | Git actions, GitHub CLI lookup, Runbot JSON client, resource launchers |

State lives under `${XDG_CONFIG_HOME:-~/.config}/odoo-workspace-manager`. An exclusive local lock prevents competing instances from writing state or assigning the same ports. Each workspace lives under the chosen worktree root and has per-repository directories plus `config/`, `data/`, and `logs/`. SQLite stores metadata, not external credentials.

Provisioning serializes mutations, checks ports, records the workspace before creating Git and database resources, and records failures for later inspection. Git, PostgreSQL, Odoo and Claude receive structured argument vectors. Worktree deletion checks modifications, untracked files, and commits outside remote-tracking refs and delegates the removal to Git. The manager will never force a Git removal or automatically drop a database when a tab or workspace is removed.

The backend emits terminal bytes and live log data through Wails events. Odoo jobs and servers have workspace-specific process groups. Closing a tab leaves its processes and frontend terminal components in memory. Clean application shutdown sends termination to managed process groups. External servers are never adopted or signaled.

Runbot requests use the fixed public HTTPS origin with redirects disabled. The UI renders responses as text and treats the record as unverified unless an API commit matches the current PR head. Runbot output goes to Claude only when the user explicitly sends it.
