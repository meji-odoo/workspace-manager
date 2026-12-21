# Odoo Workspace Manager

Manage independent Odoo development workspaces on Ubuntu 24.04. Each workspace can use linked Community, Enterprise, and Upgrade worktrees, a PostgreSQL database, dedicated Odoo ports and data, and interactive terminal and Claude sessions.

## Install

Download the Ubuntu 24.04 amd64 package from a release or CI artifact, then run:

```bash
sudo apt install ./odoo-workspace-manager_0.1.0_amd64.deb
odoo-workspace-manager
```

The package registers an application-menu launcher. Uninstalling removes the installed program and launcher. Worktrees, databases, logs, and SQLite state remain on disk.

## First workspace

1. Open **Settings** and verify the repository paths, Python executable, PostgreSQL connection, editor, and Claude wrapper. Paths are configurable. The default worktree root follows the local Odoo project setting, `~/odoo-git-worktrees`.
2. Choose **New workspace**. Enter a task name, task ID, and base version. Leave the branch blank to generate it from those details. For each configured repository, the app uses the local branch if present, looks for it on the remotes, and creates it from the selected base version if it is absent. You can also enter a branch explicitly or load a pull request.
3. Leave the database and ports blank for generated values. Choose **Create new**, **Use existing**, **Copy from template**, **Restore backup directory**, or **Skip provisioning**. Restore expects a directory created by **Export database and filestore**.
4. Start Odoo or open a terminal in the workspace. Start a Claude conversation from **Claude**, or resume an existing conversation by its recorded ID.
5. Use **Tests** for Odoo test tags such as `/point_of_sale:TestPointOfSale.test_refund`. The runner initializes or updates modules explicitly named by the tags and writes output to **Server logs → Tests and module jobs**. Stop the workspace server before running a job against its database.
6. Use **Runbot** to link a PR or paste a public Runbot URL. Refresh shows commit verification, available build and child logs, and error records. Sending a failure to Claude requires clicking the dedicated action.
7. Closing or archiving a tab leaves its sessions running. Exiting the application stops its owned processes and preserves workspace records and conversation IDs.

**Ctrl+Shift+N** opens the workspace form. **Ctrl+,** opens Settings. In a terminal, **Ctrl+Shift+C** copies the selection and **Ctrl+Shift+V** pastes. **Ctrl+C** and **Ctrl+D** are sent to the shell or foreground program.

## Build from source

Use Go 1.25, Node.js 22, GCC, pkg-config, GTK 3 development headers, and WebKitGTK 4.1 development headers. For a standard Ubuntu 24.04 development machine:

```bash
sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
make setup
make build
./build/bin/odoo-workspace-manager
```

| Command | Purpose |
| --- | --- |
| `make setup` | Download Go and npm dependencies and install the pinned Wails CLI in Go's user bin directory |
| `make dev` | Run Wails with the Vite development server |
| `make build` | Compile the frontend and embed it in the desktop binary |
| `make test` | Run Go race tests and Vitest |
| `make lint` | Check Go formatting, Go vet, ESLint, and TypeScript |
| `make package VERSION=0.1.0` | Build the desktop app and produce a Debian package |
| `make clean` | Remove the built executable and the current version's package |
| `make install` | Build and install the package via apt |
| `make uninstall` | Remove the installed application via apt |

To include PostgreSQL isolation and restore tests, set `OWM_TEST_INITDB=/usr/lib/postgresql/16/bin/initdb` when running `make test` as an unprivileged user. The test starts and shuts down its own cluster in a temporary directory.

The workflows in `.github/workflows/` assume this directory is the root of the application's GitHub repository. CI builds and uploads a Debian package. A version tag such as `v0.1.0` builds a release package and checksum.

## Troubleshooting

- **Base revision missing.** Check the repository's configured remotes and fetch the base with Git. The app detects common upstream remote names independently in each repository unless a remote is set explicitly.
- **Branch already checked out.** Git enforces this constraint. Use an independent task branch, attach a previously created linked worktree directory, or use a detached secondary repository.
- **Provisioning stopped halfway.** The workspace is recorded with its error. Resolve the displayed error and choose **Retry provisioning** to keep existing linked worktrees and continue. A partial database restore requires inspection before retrying. You can also remove clean worktrees, reuse the remaining branches, or import an intact linked directory.
- **PostgreSQL authentication.** Configure a socket or host, user, and port. Use peer authentication or libpq authentication such as a private `.pgpass` file. The manager does not store passwords. A workspace keeps the connection coordinates it received on creation.
- **Port already in use.** In **Database**, enter new ports or clear the fields to allocate available ports again. The app will ask you to close that workspace's processes before reassigning ports.
- **Claude cannot see the shared Git metadata.** The existing wrapper receives `ODOO_BASE` pointing at just the selected workspace. Linked worktree files are visible there. The wrapper may leave the original clones' shared `.git` directories outside the sandbox. Use the app's Git panel or a normal workspace terminal for Git operations. Authentication and interactive resume depend on the installed Claude CLI and wrapper.
- **Runbot has limited detail.** Some builds and logs require access the public API cannot provide. Check the original page in your browser and obtain the failing job's error log before changing code.
- **Worktree removal refused.** Inspect untracked files, modified files, and commits outside known remote refs. Git removal runs without force. Workspace removal leaves databases, local branches, logs, and filestores in place. Database deletion is a separate action restricted to app-created databases with typed confirmation.

See [Architecture](ARCHITECTURE.md) and [Implementation status](TASKS.md).
