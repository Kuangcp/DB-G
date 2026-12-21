<p align="center">
  <img src="assets/icon-256.png" width="128" alt="DB-G icon">
</p>

<p align="center">
  <a href="Readme.md">简体中文</a> · <a href="README.en.md">English</a> ·
  <a href="Guide.md">功能指南</a> · <a href="Guide.en.md">Feature guide</a>
</p>

# DB-G
[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/db-g)

A local-first desktop database client built with Go + [mygo](https://github.com/egoist/mygo).
**See [`Guide.en.md`](Guide.en.md) for feature details and [`Roadmap.md`](Roadmap.md) for what is done and what comes next.**

## Why DB-G

**One executable, five protocols, eleven data sources, keyboard all the way.**

DB-G is a local-first desktop database client: no runtime to install, no cloud, no data collection. Double-click and you get a complete SQL workbench — connecting, querying, editing, and exporting all happen on your machine.

- **Ready out of the box**: one self-contained executable each for Windows, Linux and macOS (universal .app); no Java, no Electron, no WebView runtime. The UI is drawn natively and starts instantly.
- **Open SQL from the command line**: `db-g -o /path/to/aa.sql` (repeatable `-o`) is equivalent to dropping the file into the window. If an instance is already running, local IPC hands the file over and focuses the existing window instead of opening another; `db-g -version` prints the version.
- **Eleven data sources in one window**: SQLite, rqlite (SQLite over HTTP), MySQL, MariaDB and TiDB (MySQL protocol), PostgreSQL, TimescaleDB, Neon and Supabase (PostgreSQL protocol), ClickHouse and Redis (command console) share the same object tree, completion, result grid and export flow, so you don't have to juggle multiple clients.
- **Optional DuckDB plugin**: DuckDB stays out of the core binary. Install the sidecar plugin on demand to open local `.duckdb` files and `:memory:`, with the same object tree, DDL, statistics, result editing, execution plans and streaming export. The plugin center supports updates, version rollback and an automatic startup update check; the official catalog and plugin packages are Ed25519-signed.
- **Connections on demand**: click the top-bar connection switch or a sidebar data source to connect/disconnect. After disconnecting the dot turns grey and loaded trees stay; click again to reconnect and expand.
- **Designed for the keyboard**: `Ctrl+Enter` to run, `Ctrl+Tab` for the most recent console, `Ctrl+Q` or `Ctrl`+click a table name for DDL, `Ctrl+F` to find, `Ctrl+P` for the command palette (actions, consoles and SQL inside consoles). Every shortcut can be rebound.
- **Large catalogs stay smooth**: objects load page by page with a 24-hour disk cache; even tens of thousands of objects only query the page you need.
- **Results you can work with**: pin results for comparison, edit cells and commit in a single transaction, inspect JSON as a tree, export to CSV / JSON / JSONL / SQL INSERT.
- **Your data stays local**: connection passwords are encrypted with AES-256-GCM on this machine, logs are redacted automatically, and there is no telemetry or account.

## Screenshots

<p align="center">
  <a href="docs/snapshots/Snipaste_2026-12-05_10-25-58.png">
    <img src="docs/snapshots/Snipaste_2026-12-05_10-25-58.png"
         alt="DB-G main window: data source tree on the left, SQL editor in the center, result grid and database status bar below" width="100%">
  </a>
</p>

<table>
  <tr>
    <td width="33%" valign="top">
      <a href="docs/snapshots/Snipaste_2026-12-05_10-26-13.png">
        <img src="docs/snapshots/Snipaste_2026-12-05_10-26-13.png"
             alt="DB-G data source monitor: Redis connections, QPS, memory trend, and keyspace stats" width="100%">
      </a>
    </td>
    <td width="33%" valign="top">
      <a href="docs/snapshots/Snipaste_2026-12-05_10-27-18.png">
        <img src="docs/snapshots/Snipaste_2026-12-05_10-27-18.png"
             alt="DB-G new connection dialog: per-driver form with TLS, connection parameters, and import/export" width="100%">
      </a>
    </td>
    <td width="33%" valign="top">
      <a href="docs/snapshots/Snipaste_2026-12-05_10-27-35.png">
        <img src="docs/snapshots/Snipaste_2026-12-05_10-27-35.png"
             alt="DB-G settings: Git sync section with repository, branch, SSH key, and sync secret" width="100%">
      </a>
    </td>
  </tr>
</table>

## Download and run

Releases provide installers (GitHub / Gitee):

| Platform | File | Requirements |
|---|---|---|
| Windows x64 | `db-g-setup-<version>-amd64.exe` | Windows 10 / 11; per-user install with signed auto-updates |
| Linux x64 | `db-g-<version>-linux-amd64.tar.gz` (with `install.sh`), `db-g_<version>_amd64.deb`, or the Arch package `db-g-<version>-1-x86_64.pkg.tar.zst` | GTK 4.14 or newer (Arch `gtk4`, Debian/Ubuntu `libgtk-4-1`, Fedora `gtk4`); unpack the archive and run `sh install.sh` to install per user, or install the Arch package by double-clicking it or with `pacman -U` |
| macOS (universal) | `db-g-<version>.dmg` | macOS 12 or later, one package for Apple silicon and Intel; drag into Applications, signed auto-updates |

Configuration, logs, and consoles live in `~/.config/db-g/` (`%AppData%\db-g\` on Windows,
`~/Library/Application Support/db-g/` on macOS);
development builds (`make run` / `make install`, without the `releaseBuild` marker) use `~/.config/db-g.dev/`.

## Features

| Area | Core capabilities |
|---|---|
| Data sources and connections | SQLite, rqlite, MySQL, MariaDB, TiDB, PostgreSQL, TimescaleDB, Neon, Supabase, ClickHouse and Redis; profiles and folders, TLS, query timeouts; paged loading and a 24-hour metadata cache for large catalogs |
| Consoles and workspaces | Named consoles with autosave, tabs/workspaces, restart restore; external `.sql` files bound both ways with conflict protection |
| Editor | SQL highlighting, line numbers, find/replace, folding, multi-cursor, million-line viewport; selection/cursor-statement execution; conservative formatting |
| Query and results | Multi-statement runs, virtualized grid, cell selection/copy/export, sorting and filtering, fetch-more paging, pinned/refreshed results, SQL history |
| Object tree and table views | Lazily loaded object tree, DDL and table statistics, temporary table views (data/structure/DDL), index inspection |
| Data editing | Direct insert/update/delete on single-table results with a primary key; parameterized preview, single-transaction commit, rollback on failure |
| Completion and plans | Dialect-aware keyword/table/column completion, custom SQL snippets, inline AI completion; unified execution-plan tree, ANALYZE (PostgreSQL family / MySQL family) |
| AI assistant | Chat-to-SQL, optional read-only tool investigation (agent loop, multi-datasource, MCP-aligned tools, paging, tool cards and budgets), Skills / AGENTS.md context layer, context budgeting and redaction, SQL rewrite/error fix, local self-check, conversation management |
| MCP | Read-only MCP server over loopback HTTP with a bearer token and a stdio bridge, available only while the GUI runs; schema/DDL/query/plan tools, resources, prompts and completions, writes and DDL rejected |
| Safety | Destructive-SQL guard, local password encryption, log redaction, Git sync key checks and credential scanning |
| Import, export and sync | `.dbg` / DataGrip import, Git sync of connections and consoles, CSV / JSON / JSONL / SQL export |
| Appearance and i18n | Theme/accent/fonts/density, instant Chinese–English switching, window-state memory |
| Settings, shortcuts and diagnostics | Unified settings window (including SQL snippets), every shortcut rebindable, logging and developer tools |
| Install and updates | Single-file releases, universal macOS `.dmg`, Linux self-install, signed auto-updates |

See [`Guide.en.md`](Guide.en.md) for full feature details, entry points and boundaries; see [`Roadmap.md`](Roadmap.md) for unfinished work and plans.

## Build and test

The UI uses **mygo 1.0**'s signal model: the view is built once, state changes drive
signals/`Dynamic`, and dialogs stay mounted behind an open signal. `CGO_ENABLED=0` is used
everywhere (linking with cgo hits a `.sframe` issue here).

```bash
make run        # interactive window (development data dir db-g.dev)
make build      # release binary ./db-g (-version)
make ci         # gofmt + gen-check + go vet + mygo vet + i18n + short tests
make test       # full functional suite (skips *Perf)
make perf       # headless perf gate (3 rounds, 4 CPUs; report under the config dir perf/)
make release    # packaging + signed update manifests into dist/ (needs MYGO_UPDATER_PRIVATE_KEY)
```

Current headless p99 budgets are in `Guide.en.md` section 16; the migration plan and
acceptance record live in `docs/superpowers/plans/2026-12-07-mygo-1.0-migration-plan.md` and
`docs/design/2026-12-08-manual-acceptance.md`.

"Settings" in the top bar opens a separate singleton settings window. Developer tools live at the end of
the Debug section: editor info (lines/bytes/version) and the 3k/12k/100k demo presets (written to the
active console and saved immediately, for performance testing); the log directory and its open button
sit above them.
