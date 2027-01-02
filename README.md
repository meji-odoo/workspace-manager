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

A workspace is a folder in `~/odoo/odoo-git-worktrees` with its own Git repository for Community, Enterprise and (optionally) Upgrade: a shared clone of your main clone, a few megabytes that read its objects. Branches belong to the workspace, so the same branch (`master`, say) can be checked out in every workspace at once, and your main clones are never switched. The main clone is the remote `local`; its other remotes (`odoo`, `odoo-dev`…) are copied, so fetch and push work as usual.

| You give | Each repository gets |
| --- | --- |
| **No branch** | The base version as a branch (`master`, `19.0`…), created from the remote if needed. Upgrade is opt-in. |
| **A branch that exists locally** | A copy of that branch with its upstream, even when it is checked out in your main clone. |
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
| 🌳 **Own Git per task** | Community, Enterprise and Upgrade repositories per workspace, from a local branch, a new branch, the base branch or a pull request. |
| 🗄️ **Databases** | Create, reuse, copy from a template, or restore a backup. Export the database and filestore in one click. Drop the database in one click, even with sessions still connected. |
| 🧩 **Changed modules** | The modules your branch and uncommitted changes touch, as test tags, as modules to install or upgrade, or updated (`-u`) as Odoo restarts. |
| 🔄 **Update from base** | Fetches the base branches and rebases your branch on them. A conflict stops the update: hand it to Claude or abort the rebase. Odoo restarts updating the modules that changed. |
| ⏱️ **Background fetch** | The base branches of your workspaces are fetched every 30 minutes (Settings › Git), so "behind base" counts and new workspaces are up to date. Only remote branches such as `odoo/master` move. |
| 🔀 **Forward-port conflicts** | With a GitHub token, the forward-ports of your pull requests that stopped on a conflict show in the sidebar, with a desktop notification. One click prepares a workspace on the forward-port branch, with Claude asked to resolve it. |
| 🖥️ **Terminals** | Tabs for the workspace, each repository, `psql` and the Odoo shell, all with the virtual environment active. Split view, full screen, Ctrl+= / Ctrl+− to zoom. |
| 🤖 **Claude** | Start, resume or delete conversations inside the workspace, through your sandbox wrapper, with Git working on the worktrees. The CLAUDE.md imports from outside the workspace are allowed without asking. |
| 🔍 **Self review** | Claude reviews the branch with the skills you tick, in a conversation of its own shown in the section, so the Claude tab keeps going. Each finding can be sent to the workspace's Claude to fix, skipped, or shown on the running Odoo: Claude records a video or takes a screenshot with Playwright and Chrome, and the files appear under the finding, to view in a popup. Record all videos asks for every finding not skipped in one message. |
| 💬 **PR comments** | With a GitHub token (Settings › GitHub), the review threads, review summaries and conversation of the branch's pull requests, resolved threads hidden. Hand one comment, or all open ones, to Claude to implement. |
| 🟢 **Runbot** | The latest batch of the branch as coloured build tiles, failing builds opened with their errors, and every past batch on a click. Checks that Runbot tested your current commits. |
| ➕ **Diff totals** | Lines added and removed since the base version, across all repositories, in the sidebar and the header. |
| 🧹 **Clean removal** | Removing a workspace stops its processes, drops the database it created and deletes the folder. Uncommitted changes and commits found nowhere else ask first. |
| 🎨 **Light and dark** | Follows the system or your choice, with three text sizes. |
| ↔️ **Sidebar** | Drag its edge to make it wider or narrower (double-click for the default), or hide it to give the whole window to the workspace. Both are remembered. |

## Keyboard shortcuts

| Keys | Action |
| --- | --- |
| `Ctrl+P` (`Ctrl+Shift+P` in a terminal) | Command palette: any action or workspace, by typing |
| `Ctrl+Tab` / `Ctrl+Shift+Tab` | Next or previous open workspace |
| `Ctrl+K` (`Ctrl+Shift+K` in a terminal) | Find a workspace; `Enter` opens the first match |
| `Alt+0` · `Alt+1` … `Alt+9` | Odoo server · terminal of that number |
| `Alt+C` · `Alt+G` | Claude · Git |
| `Ctrl+Shift+T` / `Ctrl+Shift+W` | Open a terminal in the workspace / close the current one |
| `Ctrl+Shift+R` · `Ctrl+Shift+S` | Restart (or start) Odoo · start or stop Odoo |
| `Ctrl+Shift+N` · `Ctrl+,` | New workspace · Settings |
| `Ctrl+Shift+B` | Hide or show the sidebar (drag its edge to resize it) |
| `Ctrl+click` in a terminal | Open a link in the browser |

Terminals take the keyboard when shown. A tab shows a dot when its terminal printed something while hidden, and a ring when its program ended; double-click a tab to rename it, middle-click to close it. Drag workspaces in the sidebar to reorder them. The arrow next to Open Odoo opens it in debug mode, with assets or with tests. The disk button in the sidebar shows the folder and database size of every workspace. The star button opens Skills: your own skills in `~/.claude/skills` can be created, edited and deleted there; linked and Community skills are read-only. Settings › Appearance sets the accent colour and a background pattern or picture, and Settings › Git an ending for suggested branch names, such as your handle. A desktop notification tells when Odoo stops on its own or a test or module job ends while the window is not in front.

## Install

Download the `.deb` from the [latest release](https://github.com/meji-odoo/workspace-manager/releases/latest) (Ubuntu 24.04, amd64), then:

```bash
sudo apt install ./odoo-workspace-manager_*_amd64.deb
odoo-workspace-manager
```

The package adds an application-menu launcher. Uninstalling keeps your worktrees, databases and settings.

When a newer release is out, a download button appears next to Settings: it shows the release notes, downloads the package, checks it against the release's `SHA256SUMS`, installs it after asking for your password, and restarts the app when you choose.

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
| `make package VERSION=0.10.1` | Build the Debian package |
| `make install` / `make uninstall` | Install or remove the package with apt |

Set `OWM_TEST_INITDB=/usr/lib/postgresql/16/bin/initdb` to also run the PostgreSQL tests against a temporary cluster. CI runs lint, tests and packaging on every push; pushing a tag such as `v0.10.1` publishes a release with the `.deb` and its checksum.

## Troubleshooting

- **Base revision missing.** Fetch the base branch in your clone. The remote is detected per repository (`odoo`, `ent`, `origin`) unless set in Settings.
- **Branches are per workspace.** A commit made in a workspace is on its own copy of the branch: push it, or fetch it into the main clone, to have it elsewhere. Removing a workspace asks first when it holds commits found nowhere else.
- **Older workspaces.** Workspaces created before 0.2 use linked worktrees and keep working as before; their branches cannot be checked out in two places at once.
- **Provisioning stopped halfway.** Fix the displayed error and choose **Retry provisioning**; existing worktrees are kept.
- **PostgreSQL authentication.** Use peer authentication or a `~/.pgpass` file; the app never stores passwords.
- **Port already in use.** Enter other ports in **Database**, or clear them to allocate free ones.
- **Claude's access.** Claude starts in the workspace with the same access as your usual sandboxed session (the folder holding the Odoo clones), so Git works on the worktrees.
- **No update button.** The app checks for releases when it starts and every six hours, and needs access to github.com. Development builds (`build/bin`) point to the release page instead of installing.
- **The menu opens an older version.** `make desktop` adds a launcher for `build/bin` that hides the installed one: remove `~/.local/share/applications/odoo-workspace-manager.desktop`.
- **No icon in the dock.** Run `make desktop` once when you use the app from `build/bin`.
- **`ENOSPC` file watchers.** Editors can exhaust inotify watches; `make dev` polls instead, and raising `fs.inotify.max_user_watches` helps everything else.

## Contributing

`master` only changes through pull requests. Fork the repository, make your change on a branch, run `make lint test`, and open a pull request against `master`; CI runs the same checks on it.

See [Architecture](ARCHITECTURE.md) and [Implementation status](TASKS.md).
