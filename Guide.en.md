<p align="center">
  <a href="Guide.md">简体中文</a> · <a href="Guide.en.md">English</a>
</p>

# DB-G Feature Guide

This guide describes what DB-G **already supports**, where to find it, and its boundaries, organized by
feature area. For the short overview see [README.en.md](README.en.md); for plans and unfinished work see
[Roadmap.md](Roadmap.md). UI copy follows Settings → Appearance → Language.

## Contents

- [1. Data sources and connections](#1-data-sources-and-connections)
- [2. Consoles, workspaces and external files](#2-consoles-workspaces-and-external-files)
- [3. Editor](#3-editor)
- [4. Execution, results and history](#4-execution-results-and-history)
- [5. Object tree, table views and DDL](#5-object-tree-table-views-and-ddl)
- [6. Data writes](#6-data-writes)
- [7. Completion and execution plans](#7-completion-and-execution-plans)
- [8. AI assistant](#8-ai-assistant)
- [9. SQL safety](#9-sql-safety)
- [10. Import, export and Git sync](#10-import-export-and-git-sync)
- [11. Appearance, fonts, language and windows](#11-appearance-fonts-language-and-windows)
- [12. Settings window](#12-settings-window)
- [13. Shortcuts](#13-shortcuts)
- [14. Logging and diagnostics](#14-logging-and-diagnostics)
- [15. Install, release and updates](#15-install-release-and-updates)
- [16. Performance and known limits](#16-performance-and-known-limits)

## 1. Data sources and connections

### 1.1 Supported data sources

| Data source | Access | Writes | Multiple schemas / databases | Execution plan |
|---|---|---|---|---|
| SQLite | Local file | Writable; results editable | — | `EXPLAIN QUERY PLAN` |
| MySQL | TCP | Writable; results editable | Switch database | JSON / TREE |
| MariaDB | TCP (MySQL driver) | Writable; results editable | Switch database | JSON |
| TiDB | TCP (MySQL driver, default 4000) | Writable; results editable | Switch database | Row tree / TiDB row format |
| PostgreSQL | pgx | Writable; results editable | Switch “database.schema” | JSON |
| TimescaleDB / Neon / Supabase | pgx (hosted PostgreSQL; enable TLS as required by the provider) | Writable; results editable | Switch “database.schema” | JSON |
| ClickHouse | native / HTTP / HTTPS | Read-only | Switch database | JSON |
| rqlite | HTTP API | SQL writable; result editing off | — | SQLite dialect |
| DuckDB | Local file / `:memory:` (official sidecar plugin, install on demand) | SQL writable; results editable | Switch schema | `EXPLAIN` / `EXPLAIN ANALYZE` |
| Redis | TCP (standalone / Cluster / Sentinel) | Writable through the command console and key editor | Switch DB 0–15 (Cluster: db0 only) | — |

DuckDB is not part of the core binary. It ships as an official sidecar plugin:
Enter a new `.duckdb` path or click “New…” to create a database; zero-byte placeholder files are initialized automatically.
`make duckdb-plugin-install` for development builds (requires `libduckdb` or
`DUCKDB_LIB`). The plugin binary and shared library are installed and upgraded
independently. See `plugins/duckdb/README.md` for capabilities and limits.
At startup the saved catalog is checked once for updates; available updates appear next to the Plugins
navigation item and as a toast. Updates keep the old version, and installed plugins list older versions
with a switch-back action. The default catalog is the GitHub Release `plugin-catalog.json`; catalogs and
plugin packages are verified with SHA-256 and the built-in Ed25519 release key, and the plugin center shows
the signature-verification state.
Settings → Plugins accepts a catalog URL (loaded once when the section opens), installs/updates/uninstalls plugins with download progress, opens an installed plugin directory, and imports
`.dbgp` files offline. Installed connection kinds appear in the new-connection list immediately.
Packages are checked against their SHA-256; when trusted keys are configured, catalog and
artifact Ed25519 signatures are verified too. Plugin development rules are in `docs/plugin.md`.

Shared capabilities:

- Connect, execute, object tree, column catalog (including primary keys), completion and result export.
- Every data source supports object DDL viewing and table statistics: estimated row/column counts,
  data and index size, plus the SQL that was actually run. The exact `COUNT(*)` is provided only as a
  commented statement, never executed automatically; the SQL is collapsed by default and copyable.
- Index lists: MySQL family (including MariaDB / TiDB), PostgreSQL family (including TimescaleDB /
  Neon / Supabase), SQLite and rqlite; ClickHouse returns an empty list.
- Foreign keys: SQLite, the MySQL family, the PostgreSQL family and rqlite implement foreign-key
  lookup, used only for one-hop expansion in AI retrieval, never on the completion or object-tree
  hot path; ClickHouse and TiDB have none.
- The MySQL family can lazily load objects and columns per database even without a default database.
  The PostgreSQL family, the MySQL family and ClickHouse can switch schema/database from the top bar
  (MySQL/CK show the database name, PG shows “database.schema”); completion, DDL and unqualified table
  queries follow the current schema.
- Transport encryption: every data source except local SQLite can enable SSL/TLS, specify a custom CA
  (PEM), and choose whether to skip certificate verification (self-signed debugging only). ClickHouse
  HTTPS implies TLS. Hosted services such as Neon / Supabase / Timescale Cloud need the provider's
  `sslmode` in the connection parameters (for example `sslmode=require`).
- rqlite accepts a read-consistency level and server timeout in its connection parameters.
- Redis uses a **command console**: one command per line with quote/backslash escaping, `#` comments and
  `\` continuation; the toolbar history panel lists the last 100 commands per data source and can run a
  command directly. Commands and subcommands complete, `MULTI`/`EXEC`/`DISCARD` keep transaction semantics,
  and destructive commands such as `FLUSHALL` / `SHUTDOWN` / `CONFIG SET` go through the same confirmation
  as risky SQL (`KEYS` suggests `SCAN`). Standalone, Cluster (comma-separated seed hosts, DB 0 only) and
  Sentinel are supported; `rediss://` enables TLS.
- Redis databases list in the sidebar; expanding one shows its key count, expired keys and average TTL
  from `INFO keyspace` (refreshed with the sidebar), and the double-click hint appears on hover.
  Double-clicking a database opens a key browser tab: a `SCAN`-paged key tree with `MATCH` filtering
  and virtual folders derived from the configurable key separator on the left, typed details on the right,
  and per-database key tabs. The key editor supports string/hash/list/set/zset/stream values, TTL, rename
  and delete, with `DUMP` fingerprint conflict checks before saving and `\xNN` escaping for binary data.
  Each database tab can create a key of any supported type and open an inline command REPL.

### 1.2 Plugin tools

- Manifest v3 `tools[]` lets a plugin provide a **non-datasource feature**: the plugin declares its UI
  as a declarative native tree (`toolui`) and action bindings, and the host renders it with mygo
  widgets. There is no database connection, session, or persistence.
- A tool tab is a peer of console tabs: one temporary tab per `(pluginID, toolID)`, input/output survive
  tab switches, and closing the tab or restarting discards them; uninstalling or switching the plugin
  version closes its tool tabs.
- Entries: the top “Tools” tray and Settings → Plugins → Open under an installed plugin.
- The official `string` plugin (`make string-plugin-install`) has four pages: line conversion
  (dedupe, sort, quote, JOIN), a character-level diff, escaping (literal `\n` ↔ real newlines,
  a JSON string literal ↔ its raw text; input on top, two action rows in the middle — escape above,
  restore below, same kind in one column — and copyable output below), and JSON (input on the left,
  the same collapsible highlighted tree as the result preview on the right; invalid JSON shows the
  line/column, parser message and offending line instead of a tree).
  Line/diff/JSON pages convert as you type (250 ms debounce); the escape page runs on button click.
  `Ctrl+Enter` reruns, `Ctrl+Shift+C` copies the output, and reset restores defaults.
- Plugins only implement the stateless `tool.run` (`ToolRunner` / `ToolPlugin` in `plugin/sdk`); the UI
  and options live in `manifest.json` under `tools[].ui`. See `plugins/string/manifest.json` and
  `docs/superpowers/specs/2026-12-23-plugin-tools-string-design.md`.

### 1.3 Connection management

- Connection profiles persist in `connections.json`; create, edit, delete, status dots and parent folders
  all live in the sidebar.
- **No data source is connected at startup.** Clicking a sidebar data source connects it and expands the
  tree; the top-bar connection switch toggles connect/disconnect. After disconnecting, loaded trees are
  kept and refreshed on demand.
- Connections are opened on demand; at most 6 sessions stay open, evicted by LRU. Sessions currently
  running a statement are never closed.
- Folders can be nested: create, rename, delete, with duplicate names blocked per level. Deleting a folder
  moves its connections and subfolders to the parent.
- Sidebar search filters by connection name, folder name and **already-loaded object names**, and
  auto-expands matches (loaded objects only).
- **Ctrl+drag** reorders connections/folders and drops connections or folders into folders.
- Connection row context menu: refresh metadata, edit, **Duplicate data source** (copy in the same folder,
  name deduplicated automatically), **Delete connection** (asks for confirmation).
- The connection dialog configures: name, kind, target address/file, parent folder, query timeout, TLS,
  tags and the connection-level AI context policy (schema + current SQL only).
- Query timeout is per data source: empty/0 means the default 30 seconds, up to 24 hours. On timeout the
  driver statement is cancelled and the result pane shows “Query timed out (Ns), cancelled”.
- Up to 3 colored tags per data source: type and press Enter to add (fuzzy search reuses existing tags),
  × removes, clicking the color swatch cycles colors. Tags appear in the result status bar.
- “Copy” in the connection dialog copies `key: value` pairs, **including the plaintext password**.
  “Test connection” can be cancelled while waiting.
- Status dots: grey = not connected, yellow = connecting, green = connected, red = last open failed
  (hover for the reason).
- Connection passwords are encrypted on this machine with AES-256-GCM (key
  `<config>/db-g/secret.key`, 0600). Existing plaintext is encrypted and written back on load; if a
  changed key cannot decrypt, the app warns and asks you to re-enter.

### 1.4 Large catalogs and caching

- Object-group counts are loaded first; groups load pages on expand: 1000 per page, at most 5000 per group,
  all on background threads.
- The completion catalog reads at most the first 2000 entries, so databases with tens of thousands of
  tables do not freeze the UI or completion.
- Metadata cache: `<config>/db-g/meta/<connID>.json`, 24-hour TTL. Expanding is query-free while the
  connection fingerprint matches; stale data is used first and refreshed in the background. Deleting a
  connection, changing the target address or using “Reload object tree” clears the cache.

## 2. Consoles, workspaces and external files

### 2.1 Consoles and workspaces

- Each data source can have multiple named consoles, each backed by
  `~/.config/db-g/consoles/<connectionID>-<consoleID>.sql`.
- Debounced auto-save (default 5 seconds, range 1–60), `Ctrl+S` saves immediately; restart restores the
  workspace, console text and cursor.
- **Closing a tab (×) only removes it from the current workspace; the file stays.** The context-menu
  “Delete…” removes both metadata and `.sql`. The sidebar lists every console of each data source so you
  can reopen them.
- Tabs show “data source / console” (console name omitted when there is only one). Overflowing tabs scroll
  horizontally; the workspace switcher stays visible; **new consoles are created only from the sidebar
  entry under each data source**.
- **Ctrl+drag a tab** reorders it within the workspace; **Ctrl+Tab** switches between the two most recently
  used consoles (Alt-Tab style).
- **Tab settings** (gear at the left of the tab row): tab position top/left/right. In left/right layouts
  the tabs become a separate panel with a control row (new/search/settings/collapse) and searchable,
  Ctrl-draggable console rows; collapsed, only data-source kind icons remain (hover for the full name).
  The panel divider is draggable and its width is remembered with the position (`console.json`).

### 2.2 External SQL files

- Drop a `.sql` file or use “Open SQL file…” in the top bar, pick a data source, and it opens as a
  temporary console. The same path is reused; the file is **never copied**.
- Limit 8 MiB; non-UTF-8, NUL-containing or non-`.sql` files are rejected.
- Writes preserve the original BOM, line-ending style and permissions; edits are debounce-saved back.
- Disk changes are checked every second, on window focus, and before execute/save: a clean buffer reloads
  automatically; with local edits autosave pauses and a banner offers “Reload / Keep local / Save as…”,
  while execute/save asks first.
- The tab context menu “Reload” manually reloads from disk, confirming first when there are unsaved edits.
- Writes verify the on-disk content and never overwrite an external edit; a missing file is not silently
  recreated (offer recreate/save-as) and is removed from the workspace at startup. Deleting the console
  only unbinds it and keeps the user's file.
- Command line `db-g -o /path/to/aa.sql` (repeatable `-o`) is equivalent to dropping the file. A
  missing file reports an error in the terminal without focusing an existing window. If an instance
  is already running, the file is handed over through local IPC and the existing window is focused;
  otherwise the window starts in the background detached from the current terminal, so closing the
  terminal does not quit it. `db-g -version` prints the version.

## 3. Editor

- Built on mygo `ui/editor`: SQL highlighting, line numbers, `Ctrl+F` find/replace, code folding,
  multi-cursor and undo.
- Viewport layout for millions of lines; benchmarks are in `docs/spike-results.md` section A1.
- The editor/result split follows window height; `Alt+D` shows or hides the result pane at any time.
- Highlighting and completion share the same dialect vocabulary: MySQL `AUTO_INCREMENT`/`ENGINE`/
  `GROUP_CONCAT`, PostgreSQL `RETURNING`/`SERIAL`, ClickHouse `LowCardinality`/`DateTime64`,
  SQLite `AUTOINCREMENT`, etc.
- Line shortcuts: `Ctrl+Y` duplicates the current line, `Ctrl+D` deletes the current line/selection,
  `Ctrl+/` comments or uncomments the current line (moves down one line with a single cursor).
- **Conservative SQL formatting** (`Ctrl+Shift+F`): only whitespace and keyword case, undoable.
- Execution: a selection runs the statements split from the selection; without a selection only the
  statement under the cursor runs, never the whole console by accident.
- For multi-statement runs, the editor gutter marks each statement's state.

## 4. Execution, results and history

### 4.1 Execution

- `Ctrl+Enter` or `F5` executes. Queries run in the background, the UI stays interactive, and execution can
  be stopped/cancelled.
- Multiple statements run sequentially, stopping at the first error; each statement gets a result tab and a
  gutter state.
- Query timeout is configured per connection (see 1.2).
- The active console is saved before execution (external files check for disk conflicts first).

### 4.2 Result grid

- Virtualized grid: row numbers, truncation badge, error banner, stop/cancel, and a 1 MiB per-cell limit.
- Result budget defaults to 8 MB and is configurable; page size defaults to 500 rows (range 50–5000), with
  paging and an explicit total row count.
- **Cell-level selection**: two-level highlighting (selected cell darkest, its row lighter, other rows
  zebra-striped); `Ctrl+C` copies the selection (a single cell copies just that cell); whole-row copy and
  context-menu “Copy row → INSERT” are available.
- `Ctrl+Shift+N` sets selected cells (including multiple cells) to NULL; primary-key/read-only and
  NOT NULL columns are skipped automatically.
- Right-click a multi-row/multi-column selection: **Copy selection** (TSV / TSV with header / CSV) or
  **Export selection** (CSV / JSON / JSONL / SQL INSERT).
- Right-click a header to sort (NULLs last) and filter per column.
- **Fetch more** appends later rows through a derived-table page query.
- Cells render only the first 512 characters (long text ends with `…` to avoid laying out huge fields every
  frame); copy, viewer and editor always use the full content.
- **View full content**: double-click a cell. Valid JSON renders as a collapsible tree (sorted keys,
  expand/collapse, type coloring); the format dropdown can also switch to rendered Markdown (copy keeps the
  source text), and other content shows as text. Copy/close buttons sit in the title bar,
  auto-wrap toggles left of Copy, and the bottom-right corner resizes the dialog. Initial size adapts to
  content (small for short text, up to 880×660 for long text/complex JSON).
- **Ctrl+double-click to edit**: short content edits inline in the grid (Enter/blur commits, Escape
  cancels); long or multi-line content opens a resizable editor of the same size as the viewer.
- MySQL `DATETIME`/`TIMESTAMP` display and copy uniformly as `YYYY-MM-DD HH:MM:SS[.ffffff]`;
  “Copy row → INSERT” uses that literal. `DATE` and other data sources keep their original format.

### 4.3 Result tabs and toolbar

- **Pin results**: the pin button fixes a query result as the leftmost result tab (query results only, up to
  10). Pinned tabs stay on the left across new runs while new results append to the right; each console
  keeps its own pins, which are in-memory and disappear on restart.
- **Refresh query**: the leftmost toolbar button re-runs the SQL behind that result in the same tab. It is
  hidden for write statements/DDL and other runs without a result set.
- **Result visibility**: the rightmost toolbar buttons maximize (fill the console, cover the editor) or
  hide the pane (`Alt+D` does the same). While hidden, a borderless restore button with the same icon
  floats in the bottom-right corner. On startup (no connection, no run) the pane starts collapsed and
  expands automatically on the first statement.

### 4.4 Status bar

A permanent status bar at the bottom of the result pane shows the current database name, data-source
version (read asynchronously after connecting), data-source tags, and the last run's timing (queries split
“execute / read”, with the driver reporting read progress). It stays visible in the execution-plan view.

### 4.5 SQL history

- One `history/<connectionID>.jsonl` per data source, capped at 5000 entries with a lazy trim at 6000.
- The panel shows the latest 100 with insert/copy; the full file is available directly.

### 4.6 Result export

- **Export current result**: CSV / JSON / JSONL / SQL INSERT.
- **Full streaming export** re-runs the query and writes as it reads, not limited to the current page.
  Progress and written-row count appear next to the button; closing the window asks first. After success,
  double-click the status row to reveal the file in the system file manager.
- Selection export is covered in 4.2.

## 5. Object tree, table views and DDL

### 5.1 Object tree

- Groups load on demand (see 1.3). Double-clicking an object inserts preview SQL: it reuses an existing
  console for that data source and appends a semicolon-terminated `SELECT ... LIMIT 200`, creating a
  console only when none exists. It is **never run automatically**.
- Right-click “View DDL”; `Ctrl`+click an object in the tree, `Ctrl`+click a table/view name in the editor,
  or select an object and press `Ctrl+Q`.
- DDL opens in a read-only SQL editor: conservative formatting, syntax highlighting, and mouse-selection
  copy.
- Table context menu “View statistics”: see 1.1. The dialog includes the SQL actually run and the exact
  `COUNT(*)` statement that was not executed.

### 5.2 Table view tabs

- Double-click a table/view to open a temporary tab (Data / Structure / DDL). `connID|schema|name|kind` is
  unique; double-clicking again only activates it. Nothing is written to `connections.json`/`consoles/`;
  it disappears on exit.
- The Data page uses server-side SQL: `SELECT * FROM <object> [WHERE] [ORDER BY] LIMIT/OFFSET`. WHERE is
  user input and must split into exactly one statement before it is sent.
- The Data page supports column sorting, paging and direct grid editing committed in one transaction. It
  keeps editability but hides pin, rerun and full export.
- The Structure page shows columns (name/type/nullable/primary key/comment) and indexes
  (name/columns/unique/primary/type/condition).
- Copy SQL or send it to a console in one click.
- Console actions (execute/save/format/AI) do not apply in table views; `Ctrl+Enter` refreshes the Data
  page and `Ctrl+Q` switches to DDL.
- Deleting a connection or a sync refresh closes the corresponding table view tabs.

### 5.3 Data-source monitor

- Right-click a data source in the sidebar and choose **Monitor** to open a transient tab (not persisted,
  one per connection; opening it again only activates the existing tab).
- **Overview**: server identity/version, connections, running sessions, QPS/TPS, traffic, cache hit,
  CPU/memory when the data source exposes them, uptime; trends over the last 60 samples; a collapsible,
  searchable raw-status table.
- Refresh interval: off / 1 / 2 / 5 / 10 seconds, default 5s. Polling stops while the tab is hidden;
  failures back off at 3/6/12/30 seconds and a manual refresh resets it.
- **Processes**: search by PID/user/database/state/wait/SQL, sort by column, show only running sessions
  (or all sessions), inspect the full SQL, or **Kill selected query** after confirmation (the connection
  stays open).
- Support matrix: full monitoring for PostgreSQL / MySQL / ClickHouse; rqlite shows `/status` node and
  runtime information; SQLite shows file size, pages and `journal_mode`.
- PostgreSQL/MySQL CPU and PostgreSQL memory have no reliable SQL source and display “not supported”;
  MySQL memory depends on `sys.memory_global_total` or `performance_schema`.
- The monitor uses its own connection, separate from console sessions; deleting a connection, changing
  its target, syncing, or disconnecting closes the monitor.

## 6. Data writes

- Result editing requires all of: a **single table**, the **primary key present in the result columns**, and
  a session that declares `CapEditableResult` and implements transactions (SQLite / MySQL / PostgreSQL;
  rqlite / ClickHouse do not).
- Operations: `Ctrl+double-click` edits a cell (inline for short content, dialog for long), add row, delete
  row, undo. New rows can edit any column (including primary-key columns); empty columns use database
  defaults; new rows can be removed directly.
- Undo/commit appear next to the delete-row button only after data was actually changed.
- Before committing, every statement is previewed as parameterized SQL and executed in **one transaction**;
  if the affected row count ≠ 1, everything rolls back.
- JOINs / views / missing primary key / aliased expression columns are read-only, and the toolbar shows why.
- Writes are still subject to the destructive-SQL check (see 9).

## 7. Completion and execution plans

### 7.1 SQL completion

- SQL keywords/functions/types plus tables/views of the current data source; pops up while typing,
  `Ctrl+Space` triggers explicitly.
- Table/view catalogs are cached per connection (TTL 5 minutes) and invalidated on reconnect/schema switch.
- Keywords/types/functions follow the data-source dialect (see 3).
- Column completion follows the tables referenced by the **statement/subquery under the cursor**
  (FROM · JOIN · UPDATE · INTO, with multi-table JOINs, aliases and CTE expansion). Columns are still
  offered inside function/expression parentheses (`sum`, `avg`, `coalesce`, `WHERE (…)`); no columns when
  the statement references no table.
- After FROM/JOIN/UPDATE/INTO, table/view names are offered first while typing a relation name.
- Adjacent statements missing a semicolon are separated at line-leading `SELECT`/`INSERT` keywords, so the
  next statement's tables do not leak into the current completion.
- Custom SQL snippets: Settings → Snippets maps a trigger key to content (e.g. `ccount` →
  `select count(*) from `). Typing a prefix of the key offers it in completion; accepting replaces the
  typed word with the plain-text content. Snippets win over same-named built-in candidates and work even
  without an open connection.
- The completion catalog reads at most 2000 entries (see 1.3).

### 7.2 Inline AI completion

- The entry points (`Alt+\` and the toolbar button) are temporarily disabled while the async flow is
  redesigned; the request, suggestion and remembered-caret insertion code is kept for the redesign.

### 7.3 Execution plans

- The top-bar “Execution plan” action `EXPLAIN`s the current statement/selection and shows a unified plan
  tree; nodes are colored by cost and show estimated rows, actual time/rows/loops, and PostgreSQL BUFFERS.
- Supports SQLite `EXPLAIN QUERY PLAN`, PostgreSQL-family JSON, MySQL JSON/TREE, MariaDB JSON,
  TiDB row trees and ClickHouse JSON; parsing failures fall back to the raw result.
- ANALYZE asks every time and is limited to SELECT/WITH; the PostgreSQL family / MySQL / MariaDB / TiDB
  show “ANALYZE rerun” (SQLite / ClickHouse / rqlite do not).
- The plan tree can be sent to AI for diagnosis.

## 8. AI assistant

### 8.1 Chat-to-SQL and service configuration

- A collapsible, resizable right-side panel; local Ollama by default, or any OpenAI-compatible service.
- Settings → AI takes the base URL and API key, then fetches the model list through the OpenAI `/models`
  endpoint; if that fails or returns nothing, manual model entry remains. The API key is encrypted locally.
- Replies stream; generated SQL enters the editor only when the user clicks “Insert SQL”.
- Each connection can enable “AI sends only schema and current SQL”, overriding the global DDL/sample/
  history/error switches.

### 8.2 Context, privacy and budget

- By default only schema + the current SQL are sent; history, error logs, sample rows and DDL are opt-in.
- The model context window is configurable (0 = 8192); prompts are trimmed by budget in layers
  (samples → history → errors → conversation → DDL → columns → tables → SQL/plan text).
- Schema uses a compact one-line format with foreign keys after columns; provider-reported prompt tokens
  calibrate later budgets, and the panel shows estimated/actual tokens plus session totals.
- “Preview context” shows the full prompt before sending; “View context” keeps the last 12 AI requests
  (chat/fix/completion/plan/rewrite), memory only, never logged or written to disk.
- Preview toggles can disable DDL/samples/history/errors for the current request only.
- Retrieval uses table/column names, the current SQL, Chinese/English tokens and real foreign keys for
  one-hop expansion.
- The current result sends only columns/row count/duration by default; sample rows and related-table DDL
  are opt-in; the plan tree is included when the plan panel is open.
- Requests have a connect timeout and a 60-second idle watchdog; a failed first packet is retried once.
- History/errors are sent only when enabled and are redacted for URL credentials, Bearer tokens and
  password/token key-values.
- Long conversations keep the last 8 messages plus a deterministic summary of earlier questions; each
  request carries the last 8 messages (~4 turns), dropping the oldest when over budget while always keeping
  the current question.
- AI replies follow the interface language.

### 8.3 Generated-SQL self-check and insertion

- Before inserting/fixing/rewriting, generated SQL is checked locally against the loaded catalog: missing
  tables/columns produce warnings only, never a block, and destructive rules are applied too.
- Clicking a yellow/red warning opens the full report (issues, rules, SQL, copy).

### 8.4 Rewrite and error fix

- **AI rewrite**: select SQL in the editor and press `Ctrl+K` (without a selection, the statement under the
  cursor) to open a dialog; describe the goal (e.g. “keep only needed columns”, “make it parameterized”)
  and press `Ctrl+Enter`. A diff is previewed; “Replace selection” or “Append after selection” is confirmed
  by the user, and application is refused if the original text changed. Generated SQL is never run
  automatically. Each rewrite is recorded in the AI assistant's conversation history (title starts with
  the rewrite request); execution history still records only real runs.
- **SQL error fix**: “AI fix” on a failed-execution banner sends the failed SQL, driver error and involved
  table schemas. The suggestion is shown as a diff and only applied after “Apply fix” or “Apply and run”;
  a reply without a SQL code block is reported as an error.

### 8.5 Conversations and task parameters

- Conversations are saved per workspace (`ai/conversations/<workspaceID>.json`), with multiple histories
  (search, scroll paging); only text is stored, no context snapshots or sample rows.
- Titles truncate the first message by default; AI-generated titles can be enabled in Settings.
- Settings support task-level completion/fix models, chat temperature and per-task output limits
  (chat/completion/fix/rewrite Max Tokens).
- The AI panel shows this request's prompt/completion/total tokens and the session total.

### 8.6 Read-only MCP server

- Enable it under Settings → MCP. It binds only to `127.0.0.1` and **runs only while the db-g window is
  open**; closing the window stops it immediately, with no background or headless mode.
- The default port is 17831. Enabling generates a 32-byte bearer token (encrypted locally); every request
  must send `Authorization: Bearer <token>`. Settings can show/copy/rotate the token and copy a client
  JSON config.
- Only checked datasources are visible; the allow list has a fixed height and scrolls internally, so many datasources do not stretch the settings page. An empty allow list exposes nothing. SQLite, the MySQL family
  (MySQL/MariaDB/TiDB), the PostgreSQL family (PostgreSQL/TimescaleDB/Neon/Supabase) and ClickHouse are
  supported; rqlite, Redis and plugin datasources are not exposed yet.
- Tools: `list_connections`, `list_schemas`, `list_tables`, `search_objects`, `describe_table`,
  `table_ddl`, `table_stats`, `run_query`, `fetch_more`, `explain_query`.
- Read-only end to end: drivers open sessions read-only (SQLite `query_only`, MySQL/PG read-only
  transactions, ClickHouse `readonly=1`), and a SQL classifier rejects writes, DDL, multiple statements
  and locking reads.
- Clients that only support command/stdio can run `db-g mcp-bridge`: it reads the port and encrypted
  token from `mcp.json` and transparently forwards the full MCP JSON-RPC protocol (initialize,
  tools/resources/prompts, notifications, progress and server-initiated requests) to the local HTTP
  server; the GUI must still be running. `--config-path`, `--url` and `--token` override the config;
  Settings offers a ready-made stdio JSON config.
- Metadata tools (schemas/tables/search/describe/DDL/stats) use an in-memory 60-second cache,
  cleared when a connection changes or is removed, the allow list changes, or the server stops.
  `run_query` and `explain_query` are never cached.
- Metadata lists and queries support `offset` + `nextOffset` paging; a truncated query result also
  returns `nextCursor`, and `fetch_more` reads the next page from it. Results default to 100 rows
  (max 200) and 32 KiB, cells to 4 KiB, queries to 30 seconds. Every tool call
  (including rejected ones) and dynamic resource read is appended to the datasource history with
  `source=mcp`, client and tool name.
- When a client supplies a `progressToken` for a tool call, db-g sends start/finish progress
  notifications without SQL or result content; resource reads do not emit tool progress.
- Resources: `db-g://connections` lists visible datasources; the templates
  `db-g://connections/{connection}/schemas`, `.../tables`,
  `.../schemas/{schema}/tables`, `.../schemas/{schema}/tables/{table}` and
  `.../schemas/{schema}/tables/{table}/ddl` return read-only metadata JSON (never rows, DSNs or passwords).
- Prompts: `investigate_database` (question + optional datasource), `diagnose_query` (SQL + error +
  optional datasource) and `schema_overview` (optional datasource and focus) generate investigation
  steps; they do not execute database operations themselves.
- Completions: prompt `connection` arguments return allowlisted datasource names; resource templates
  complete `connection`, `schema` and `table` from already-resolved context. Results cap at 100 values
  with `total`/`hasMore`; metadata completions share the 60-second cache.

### 8.7 Read-only tool investigation (agent loop)

- Enable “Allow read-only tool use” under Settings → AI. The assistant may call read-only tools
  before answering; the model must support OpenAI tool calling. If it does not, the turn reports an
  error; disable the switch to return to plain single-turn answers.
- The agent shares the same `app` read-only executor as the built-in MCP server:
  `list_connections`, `list_schemas`, `list_tables`, `search_objects`, `describe_table`,
  `table_ddl`, `table_stats`, `run_query`, `fetch_more`, `explain_query`, plus `load_skill` when skills are
  enabled. `list_connections` exposes every non-strict datasource with session-level read-only
  support; tools accept a `connection` name for cross-datasource investigation and omit it for the
  current datasource. This path does not require the Settings → MCP switch or token.
- Pagination is uniform `limit/offset`: `list_tables`, `search_objects` and `run_query` return
  `nextOffset` (`run_query` only for SELECT/WITH/VALUES/TABLE). A truncated query result also returns
  `nextCursor`; `fetch_more` reads the next page, bound to the datasource, query and offset. Queries
  return at most 100 rows / 32 KiB, with 4 KiB per cell.
- Settings → AI → “Agent budgets” configures “Ask before running queries/plans/statistics” plus max
  rounds, calls per round, total calls and the tool-result token budget. Query/plan/statistics calls
  wait at the bottom of the panel for Allow or Deny; a denial is fed back to the model as an error.
  The panel can check “Allow all for this request”; the default shortcut is `Ctrl+Shift+Enter`
  (rebindable under Settings → Shortcuts).
- Every call is a card showing running/ok/error/stopped status, arguments, duration, result bytes and
  a result preview; expand it for the full result. Identical name + arguments in one round reuse the
  previous result instead of executing again.
- The agent toolbox caches schema/table/search/describe/DDL/statistics results for 60 seconds within one
  investigation, so repeats skip both the database and session open; queries, fetch-more and skills are
  never cached.
- Budgets: the prompt reserves room for output and counts tool definitions with history. Over budget,
  the oldest tool round is dropped first; if it still exceeds the limit the turn stops with an error.
  Tool results are capped at 6000 tokens per request and clipped when needed. The panel shows round,
  prompt budget, tool-call count and tool-result budget.
- `run_query` / `fetch_more` still pass `app.ReadOnlyIssue`: exactly one SELECT/SHOW/DESCRIBE/EXPLAIN-style
  statement; writes, DDL, multiple statements and locking reads are rejected.
- Tool calls and result summaries are shown under the answer and saved in the AI conversation file;
  only the preview is persisted, never full result rows. Tool results are fed back to the model for
  later rounds, subject to the prompt and result budgets. Every `run_query` / `fetch_more` / `explain_query` is
  appended to execution history with `source=ai` and the tool name (rejected calls too).
- The agent uses its own read-only session and does not occupy a GUI session slot. A connection-level
  “schema and current SQL only” policy disables tool investigation because it would send query results
  to the model. Only datasources with session-level read-only support (SQLite, MySQL family, PostgreSQL
  family, ClickHouse) enable it; rqlite, Redis and plugin datasources fall back to plain chat.

### 8.8 Skills and AGENTS.md context

- Settings → AI has “Send AGENTS.md instructions” and “Enable project skills”, both off by default.
  A connection-level “schema and current SQL only” policy forces both off so local instructions and query
  results are not sent.
- AGENTS.md order: config directory `AGENTS.md` → workspace `ai/instructions/<workspace>.md` → the
  explicit project root (`AGENTS.override.md`, else `AGENTS.md`, then `CLAUDE.md`). The project root is read
  only at that level; ancestors are not scanned. Limit: 16 KiB per file, 32 KiB total.
  Content is marked as lower-priority context that cannot override system rules; the preview shows the
  files actually sent.
- Skills are scanned from `<config>/skills/**/SKILL.md`,
  `<config>/ai/skills/<workspace>/**/SKILL.md`, and the explicit project root's `.agents/skills/**/SKILL.md` (max 200). `SKILL.md` follows Agent Skills frontmatter
  (`name`, `description`, `disable-model-invocation`). The prompt lists only name/description/path; the model
  calls `load_skill` to read the body (max 8 KiB).
- Skills require read-only tool investigation; without tools they are not listed. A
  `disable-model-invocation` skill is never listed or loadable by the model.
- Settings → AI → “Skills & AGENTS.md” edits and saves the global/workspace instruction files. The skill
  list shows name, description, path and disabled state, with body preview and open-folder actions;
  “Preview effective context” shows the instructions and skill descriptions currently visible to the model.

## 9. SQL safety

- Local deterministic rules flag UPDATE/DELETE without WHERE, tautological conditions, and DROP/TRUNCATE.
- A dialog warns by default; a connection profile can enable “block destructive SQL”.
- AI is never in the allow/deny path, only used for explanation; AI self-check applies the same rules.

## 10. Import, export and Git sync

### 10.1 Connection profile export/import

- `.dbg` binary (PBKDF2 + AES-GCM); **exports include passwords** and require a passphrase; import needs
  the same passphrase.
- Imports deduplicate and remap conflicting ids; available in Settings → Workspace.

### 10.2 DataGrip project import

- Reads a DataGrip project `.idea` (`dataSources.xml` + `dataSources.local.xml`), imports connections and
  copies associated SQL consoles; deduplicated per target and idempotent on repeated imports.

### 10.3 Git sync

- Settings → Sync takes a repository URL, custom branch and SSH private key (empty uses the system
  ssh/agent); “Pull” / “Commit and push” synchronize both ways.
- Synced: connections, folders, workspaces and internal console SQL.
- Not synced: external-file consoles, execution history, caches, cursor, theme/shortcuts/AI config.
- Connection data is encrypted as a whole with AES-GCM inside the repo
  (`db-g/connections/<id>.enc`); console SQL is plaintext.
- Local `sync.key` and repo `key.kcv` double-check the key; a wrong key aborts before decrypting/committing.
- Before committing, SQL is scanned for suspected plaintext credentials (URL credentials, DDL passwords,
  private keys, known key prefixes, etc.) and requires a second confirmation on a hit. Placeholders,
  variables and column names do not produce false positives, and confirmed items are deduplicated by HMAC
  fingerprint.
- The first pull clones the repo, checks out the configured branch and imports; later pulls fetch/merge
  then import.
- **Pull never deletes local-only data** (same ids use the remote version; everything else is kept with a
  count notice and can coexist on the next commit).
- Commit is local snapshot commit → merge remote (abort on conflict) → push; empty repos and first
  overwrites have guards.

### 10.4 Query result export

CSV / JSON / JSONL / SQL INSERT, selection export and full streaming export are described in 4.2 and 4.6.

## 11. Appearance, fonts, language and windows

### 11.1 Appearance

- Unified color and hierarchy based on [Lobe UI](https://github.com/lobehub/lobe-ui) design tokens
  (generated in light/dark pairs).
- Follow system / light / dark; color schemes (Default/Ocean/Forest/Sunset/Custom); Custom sets light and
  dark background/container/border/text/muted text separately; accent color (Default/presets/custom hex).
- Density, corner radius and UI font size apply immediately and save to `theme.json`; Settings →
  Appearance previews live.
- Theme files can be exported/imported (with app/version validation, colors included, invalid fields
  ignored individually).
- The system title bar is hidden; a draggable custom title bar (double-click maximizes) sits at the top
  with open SQL, history, AI assistant, settings and minimize/maximize/close on the right. Frameless
  windows are clipped to the theme radius (macOS / Windows 11); Windows keeps left/right/bottom resize
  edges.

### 11.2 Fonts

Four font sets: editor, result grid, console tabs and the rest of the UI (family + size; the UI size follows
Appearance). Changes apply immediately and save to `fonts.json` (old `editor.json` migrates automatically).

### 11.3 Interface language

- Settings → Appearance, first item: System / 简体中文 / English, applied immediately and saved to
  `locale.json`.
- Covers the main window, every dialog, settings, the AI panel, sync and error messages, and the update
  window; AI replies follow the interface language.
- Copy lives in `locales/en.json` (source) and `locales/zh-Hans.json`; `make i18n-check` reports
  untranslated copy and catalog drift.
- Logs, driver/database server errors, SQL/identifiers/data and persisted enum IDs are not translated.

### 11.4 Window state

The normal position/size of the main and settings windows is saved on exit and restored on startup
(`window-state.json`); release and development builds use separate directories.

## 12. Settings window

- Left/right layout: Appearance (including language) / Fonts / Workspace / Snippets / AI / Shortcuts /
  Sync / Debug, with the version in the bottom-left corner.
- “Workspace” groups result settings, console autosave, profile export/import and DataGrip import;
  “Snippets” maps editor completion trigger keys to SQL content (`snippets.json`, edits apply
  immediately); “Debug” groups the rendering options (GPU rendering, Linux Vulkan presentation), health
  checks, the debug-log switch, the log entry point, developer tools and a performance-report comparison
  (choose an A baseline and B current report from the perf / perf-ui directories; a dedicated window shows red/green deltas).
  GPU, Vulkan presentation and the GTK accessibility bridge switch take effect after restarting db-g.
  On Linux, Settings → Debug → Rendering can set `GTK_A11Y=none` at startup to skip GTK's accessibility
  tree; this can significantly speed up object-tree scrolling and large UI rebuilds. Leave it off if you
  use a screen reader or other assistive technology. An explicit `GTK_A11Y` environment value wins.
- The same frameless custom title bar as the main window (draggable, double-click maximizes); size and
  position are remembered in `window-state.json`.
- The top-bar “Settings” button opens a singleton settings window.

## 13. Shortcuts

All actions live in one action table; Settings → Shortcuts can “Record” a new binding. Conflicting bindings
in the same scope automatically unbind the old action. Only non-default actions are saved to `keymap.json`.

| Action | Default keys | Scope |
|---|---|---|
| Execute | `Ctrl+Enter` / `F5` | Global |
| Save console | `Ctrl+S` | Global |
| Command palette | `Ctrl+P` | Global |
| Switch to recent console | `Ctrl+Tab` | Global |
| Toggle result pane | `Alt+D` | Global |
| View DDL of selected object | `Ctrl+Q` | Global |
| Copy cell | `Ctrl+C` | Results |
| Set selected cell to NULL | `Ctrl+Shift+N` | Results |
| Duplicate current line | `Ctrl+Y` | Editor |
| Delete current line/selection | `Ctrl+D` | Editor |
| Comment/uncomment | `Ctrl+/` | Editor |
| Format | `Ctrl+Shift+F` | Editor |
| Trigger completion | `Ctrl+Space` | Editor |
| AI rewrite selected SQL | `Ctrl+K` | Editor |
| Find/replace | `Ctrl+F` | Editor |

Result-grid double-click gestures are rebindable too: double-click previews full content by default, and
`Ctrl`+double-click edits a cell.

The command palette searches actions, consoles and SQL inside consoles.

## 14. Logging and diagnostics

- Logs live in `~/.config/db-g/logs/YYYY-MM/YYYY-MM-DD_N.log`: plain text (time, level, tag, message,
  key=value), one file per launch, mode 0600.
- Records startup / connect / execute (SQL truncated to 200 characters, results never logged) / console /
  completion load failures / panic stacks. DSNs and password fields are redacted automatically; AI logs
  only provider/model/duration/tokens, never prompt bodies, API keys or DSNs. Debug logging additionally
  records context section sizes/counts, the budget limit and trimming statistics.
- Settings → Debug opens the log directory; a log write failure never breaks the app.
- The “Debug logging” switch (off by default) is saved to `logging.json`. Turning it on records DEBUG
  lines immediately: finer connection/execution/catalog and completion context, AI context and budget,
  stage timings, plus view-build time percentiles (p50/p95/max/over 16 ms) every 5 seconds. While off,
  hot paths cost one atomic read and skip formatting and disk writes.
- DEBUG output stops after 64 MiB per launch and writes one WARN; INFO/WARN/ERROR are unaffected. Turn it
  off after reproducing an issue; debug logs grow faster.
- Background/non-active-console errors appear as bottom toasts (4-second auto-dismiss, hover pauses,
  closable); per-data-source failure reasons appear in the sidebar red-dot tooltip.

## 15. Install, release and updates

- Pre-release automated checks: `make ci`, `make test`, `make perf`, `make build`, plus Linux
  packaging and a temporary-HOME install/uninstall smoke of `packaging/install.sh`; recorded in
  `docs/design/2026-12-08-manual-acceptance.md`. The GUI checklist that needs a real window is
  in the same file.
- Release builds use mygo: pushing a `v*` tag makes GitHub Actions build Linux/Windows (`ubuntu-latest`)
  and a universal macOS bundle (`macos-latest`) in parallel, sign the update archives and publish a
  Release. The app ships mygo's native update window, checks automatically, downloads, verifies
  signatures and applies the update on next launch.
- Linux self-install/upgrade (release builds only): when `~/.config/db-g/bin/db-g` or `version` is missing,
  or the running version is newer, an install/upgrade icon appears next to Settings in the top bar.
  Confirming atomically copies the current executable to `bin/db-g`, writes `version` (`build=10000` plus
  the display version), and creates `~/.local/share/applications/db-g.desktop` and
  `~/.local/share/icons/db-g.png` (the desktop entry uses the icon's absolute path, so no icon-cache
  refresh is needed). Paths honor `XDG_CONFIG_HOME` / `XDG_DATA_HOME`.
- The Windows installer supports per-user install and signed auto-updates; Linux ships tar.gz (with
  `install.sh`), `.deb`, and an Arch package (`.pkg.tar.zst`) that installs by double-click or
  `pacman -U`; package-manager installs do not self-update.
- macOS ships `db-g-<version>.dmg` with a universal `DB-G.app` (Apple silicon and Intel); drag it into
  Applications, or install the latest version with
  `curl -fsSL https://github.com/Kuangcp/DB-G/releases/latest/download/install-macos.sh | sh`
  (the script verifies the signature and sets no quarantine flag, so an ad-hoc signed build opens).
  Auto-updates replace the whole `/Applications/DB-G.app`, so there is no self-install step.
- Configuration, logs and consoles live in `~/.config/db-g/` (`%AppData%\db-g\` on Windows,
  `~/Library/Application Support/db-g/` on macOS); development builds use `~/.config/db-g.dev/`.

## 16. Performance and known limits

- The editor supports viewport layout for millions of lines. The headless gate is `make perf`
  (`*Perf` in the `ui` package, 3 rounds, median; report under the config dir `perf/`). Current
  100k-row p99: typing ~2ms, scroll ~0.5ms, steady frame ~80µs, first frame ~5ms; the 12k
  first-frame budget is 8ms, other budgets live in `ui/perf_test.go`.
- Objects load page by page with a 24-hour disk cache; the completion catalog is capped at 2000 entries;
  results are read by budget and page size.
- Cells preview only the first 512 characters and cap at 1 MiB each; the result budget defaults to 8 MB
  and the page size to 500 rows. Use “Fetch more” or full export for larger ranges.

Known boundaries:

- Indentation and clause wrapping for complex CTEs/subqueries are not finished yet (conservative
  formatting works; see `Roadmap.md`).
- Result sorting is single-column and there is no global quick filter.
- ClickHouse is read-only; rqlite does not offer result editing, ANALYZE rerun or interactive transactions.
- Result editing requires a single table with a primary key; JOINs, views and aliased expression columns
  are read-only.
- SSH tunnels, cloud sync, multiple windows, GUI table designers, ER diagrams, visual query builders and a
  manual transaction editor are explicitly out of the current plan (see `Roadmap.md`).
