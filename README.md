<div align="center">

<img src="docs/images/icon.png" width="112" alt="">

# Odoo Workspace Manager

One window for every Odoo task you are working on: its own worktrees, database, server, terminals,<br>
Claude conversations and Runbot results, so switching tasks takes a click instead of ten commands.

[![CI](https://github.com/meji-odoo/workspace-manager/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/meji-odoo/workspace-manager/actions/workflows/ci.yml)
[![Release](https://github.com/meji-odoo/workspace-manager/actions/workflows/release.yml/badge.svg)](https://github.com/meji-odoo/workspace-manager/releases)

<a href="https://github.com/meji-odoo/workspace-manager/releases/latest"><img src="docs/images/linux.svg" width="220" alt="Download for Linux · Ubuntu 24.04 · AMD64 · DEB"></a>

<sub><a href="https://github.com/meji-odoo/workspace-manager/releases">All releases</a> · checksums attached to each release</sub>

<br>

<img src="docs/images/screenshots.png" alt="A workspace with the Odoo server stopped at a pdb prompt, and the Runbot tab of the same branch">

</div>

## One workspace per task

A workspace is a folder in `~/odoo/odoo-git-worktrees` with linked Git worktrees of your Community, Enterprise and (optionally) Upgrade clones. Your main clones are never switched.

| You give | Each repository gets |
| --- | --- |
| **No branch** | The base version as a branch (`master`, `19.0`…), created from the remote if needed. Upgrade is opt-in. |
| **A branch that exists locally** | That branch, even when it is already checked out in your main clone. |
| **A branch that is missing somewhere** | A dialog asks, per repository: create the branch there, or use the base version. |
| **A pull request** | The PR head in the repository it targets. |

Including Upgrade checks that an [upgrade-util](https://github.com/odoo/upgrade-util) clone is available, and the server gets the matching `--upgrade-path`.

## The Odoo server, like you would type it

**Start Odoo** opens your shell (fish when installed) in the Community worktree, with the virtual environment active, and types a short command into it:

```
./odoo-bin --addons-path=addons,../enterprise -d wm_refund_rounding --data-dir=../data --with-demo --dev=all --limit-time-real=123456
```

- 🐞 **Breakpoints just work.** Odoo runs in a real terminal: answer a `breakpoint()` or `(Pdb)` prompt by typing in it.
- ⌨️ **It stays a shell.** Ctrl+C stops Odoo and leaves the prompt; ↑ and Enter runs it again.
- 🧪 **Demo data follows the version.** Up to saas-18.2 it is installed unless you turn it off; from saas-18.3, 19.0 and master `--with-demo` is added when you want it.
- 📦 **Modules install once.** `-i` is only added on the first start of a new database.
- 🔌 **Several at once.** Each workspace gets its own ports, data folder and database, so two tasks can run side by side.

## Features

|  |  |
| --- | --- |
| 🌳 **Worktrees** | Community, Enterprise and Upgrade worktrees per task, from a local branch, a new branch, the base version or a pull request. |
| 🗄️ **Databases** | Create, reuse, copy from a template, or restore a backup. Export the database and filestore in one click. |
| 🖥️ **Terminals** | Tabs for the workspace, each repository, `psql` and the Odoo shell, all with the virtual environment active. Split view, full screen, Ctrl+= / Ctrl+− to zoom. |
| 🤖 **Claude** | Start or resume conversations inside the workspace, through your sandbox wrapper, with Git working on the worktrees. |
| 🟢 **Runbot** | The latest batch of the branch as coloured build tiles, failing builds opened with their errors, and every past batch on a click. Checks that Runbot tested your current commits. |
| ➕ **Diff totals** | Lines added and removed since the base version, across all repositories, in the sidebar and the header. |
| 🧹 **Clean removal** | Removing a workspace stops its processes, drops the database it created, removes the worktrees and deletes the folder. Branches are kept; uncommitted work asks first. |
| 🎨 **Light and dark** | Follows the system or your choice, with three text sizes. |

## Install

Download the `.deb` from the [latest release](https://github.com/meji-odoo/workspace-manager/releases/latest) (Ubuntu 24.04, amd64), then:

```bash
sudo apt install ./odoo-workspace-manager_*_amd64.deb
odoo-workspace-manager
```

The package adds an application-menu launcher. Uninstalling keeps your worktrees, databases and settings.

## First workspace

1. Open **Settings** (Ctrl+,) and check the paths of your clones, the Python of your Odoo virtual environment, PostgreSQL and the Claude wrapper. Empty fields show the default they use.
2. Choose **+** (Ctrl+Shift+N), enter a task name and the base version, and optionally a branch. Leave the database and ports empty to have them generated.
3. Press **Start Odoo**, open terminals, or start a Claude conversation.
4. Use **Tests** for test tags such as `/point_of_sale:TestPoSOrder`, and **Runbot** once the branch is pushed.

| Shortcut | Action |
| --- | --- |
| Ctrl+Shift+N | New workspace |
| Ctrl+, | Settings |
| Ctrl+Shift+C / Ctrl+Shift+V | Copy / paste in a terminal |
| Ctrl+= / Ctrl+− / Ctrl+0 | Terminal text size |

## Build from source

You need Go 1.25, Node.js 22, GCC, pkg-config, and the GTK 3 and WebKitGTK 4.1 development headers:

```bash
sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
make setup
make build
./build/bin/odoo-workspace-manager
```

| Command | Purpose |
| --- | --- |
| `make dev` | Run the app with live reload of the frontend |
| `make build` | Build the desktop binary in `build/bin` |
| `make desktop` | Register the launcher and icon for your user, so GNOME shows the app's icon when it runs from `build/bin` |
| `make test` | Go race tests and Vitest |
| `make lint` | gofmt, go vet, ESLint and TypeScript |
| `make package VERSION=0.1.0` | Build the Debian package |
| `make install` / `make uninstall` | Install or remove the package with apt |

Set `OWM_TEST_INITDB=/usr/lib/postgresql/16/bin/initdb` to also run the PostgreSQL tests against a temporary cluster. CI runs lint, tests and packaging on every push; pushing a tag such as `v0.1.0` publishes a release with the `.deb` and its checksum.

## Troubleshooting

- **Base revision missing.** Fetch the base branch in your clone. The remote is detected per repository (`odoo`, `ent`, `origin`) unless set in Settings.
- **Shared branches.** A branch checked out in two places is shared: a commit or pull in one shows up as changes in the other until you update it too.
- **Provisioning stopped halfway.** Fix the displayed error and choose **Retry provisioning**; existing worktrees are kept.
- **PostgreSQL authentication.** Use peer authentication or a `~/.pgpass` file; the app never stores passwords.
- **Port already in use.** Enter other ports in **Database**, or clear them to allocate free ones.
- **Claude's access.** Claude starts in the workspace with the same access as your usual sandboxed session (the folder holding the Odoo clones), so Git works on the worktrees.
- **No icon in the dock.** Run `make desktop` once when you use the app from `build/bin`.
- **`ENOSPC` file watchers.** Editors can exhaust inotify watches; `make dev` polls instead, and raising `fs.inotify.max_user_watches` helps everything else.

See [Architecture](ARCHITECTURE.md) and [Implementation status](TASKS.md).
