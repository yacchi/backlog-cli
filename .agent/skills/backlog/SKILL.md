---
name: backlog
description: Backlog CLI operations — issues, projects, wiki, pull requests, documents, milestones, issue types, categories, custom fields, users, files, notifications, watching, AI features, markdown migration, and authentication. Also use automatically when detecting issue key patterns like PROJECT-123, MYPROJ-456.
allowed-tools: Bash, Read
---

# Backlog Skill

Backlog operations via the `backlog` CLI (a gh-compatible command-line tool).

**Flags & usage**: run `backlog <command> --help` (e.g. `backlog wiki create --help`), or `backlog cli-ref` for the full Backlog-specific catalog across all commands. Only notes that are NOT obvious from `--help` are kept below.
**See also**: [docs/gh-command-mapping.md](../../../docs/gh-command-mapping.md) (gh CLI mapping & option compatibility).

If you get an authentication error, log in first: `backlog auth login --web` (also `--with-token`, `--reuse`, `--space <name>`).

## Issues

Triggered automatically by issue key patterns: `[A-Z0-9_]+-[0-9]+` — a project key (uppercase alphanumerics and underscores) followed by `-` and a number (e.g. `PROJECT-123`, `DEV_TEAM-1`).

- `backlog issue view <key>` — view one issue. `--brief` = quick overview (key, summary, status, assignee, URL); `-c default|N|all` includes comments; `--summary [--summary-with-comments]` = AI summary; `--markdown` converts Backlog notation to GFM. A bare number (`123`) uses the configured project.
- `backlog issue list` (alias `ls`) — list/filter issues. `-L 0` fetches ALL via auto-pagination. Filters follow gh: `-s open|closed|all`, `-a`/`-A @me`, `-T` type, `-l` category, `-m` milestone, `-S` search, `--mine`, `--count`.
- `backlog issue create` (alias `new`) — see **Creating an issue** below.
- `backlog issue comment <key>` — add (`-b` / `-F -` / `--editor`), edit (`--edit-last` / `--edit <id>`), or delete (`--delete-last`) a comment. To notify members, see **Mentions** in [references/text-formatting.md](references/text-formatting.md).
- `backlog issue comment list <key>` — list comments. `-L/--limit` (default 20, 0 = all), `--order asc|desc` (default desc). Supports `--json`/`--jq`.
- `backlog issue edit <key>` — update fields: `-t`, `-b`, `-a`, `--status` / `--priority` (ID or name), `--due`, `--milestone`, and `--category` / `--add-category` / `--remove-category`. **Patch mode**: `--patch '{"find":"old","replace":"new"}'`, `--append`, `--prepend`, `--safe`. See "Patch Editing" below.
- `backlog issue close <key>` / `reopen <key>` — change state; `-c` adds a comment, `--resolution` on close.
- `backlog issue delete <key>` — **irreversible**; requires admin or project-admin. `--yes` skips confirmation.
- `backlog issue status` — issues relevant to you (assigned, created, recently updated).

### Creating an issue (non-interactive)

Non-interactive create (MCP/script) requires **3 values resolved first**:

| Required   | Flag         | Accepts                  | Resolve with                                    |
|------------|--------------|--------------------------|-------------------------------------------------|
| Issue type | `--type`     | ID or name               | `backlog issue-type list --json`                |
| Priority   | `--priority` | ID or name               | `backlog priority list --json` (2=高, 3=中, 4=低) |
| Assignee   | `--assignee` | ID, userId, name, `@me`  | `backlog user list --json`, or `@me` for self   |

`--priority` / `--status` take one value (no commas). Numeric IDs skip the name lookup. Names: `--priority 中`, `--status 完了`.
`backlog user list` also works for non-admin users: it falls back to members of the projects you can access (a stderr Note is printed in table mode only).

```bash
backlog issue create -t "Title" -b "Desc" --type Bug --priority 3 --assignee @me
echo "Desc" | backlog issue create -t "Title" -F - --type Bug --priority 3 -a @me
```

For long bodies use `--body-file`; attach files with `--attach` (repeatable).

**Capture the key; never run create twice.** Each run of `issue create` makes a real issue, so a re-run duplicates it.

- Capture the key in the same call: `--json issueKey --jq .issueKey` prints the raw key (`PROJ-123`). `--jq` alone keeps the text output; always pair it with `--json issueKey` (or `-o json`).
- Never cut create output with `head` / `tail`: it can drop the key.
- Key lost? Find the issue with a read, never by re-running create: `backlog issue list -p PROJ -S "Title" --created-since YYYY-MM-DD --json issueKey,summary`.
- Safe retries: `--idempotency-key <key>` returns the issue that already carries the key (an invisible marker at the end of the description) instead of creating another; `--dedupe-by title` skips creating when an open issue with the same title exists in the project. A skipped create prints `already exists: <KEY>, skipped (<reason>)` on stderr.
- Preview with `--dry-run`: prints the resolved request as JSON and changes nothing. Available on the create commands and on `issue edit`, `close`, `reopen`, `delete` and `comment`.

```bash
key=$(backlog issue create -t "Title" -b "Desc" --type Bug --priority 3 -a @me --idempotency-key release-2026-12 --json issueKey --jq .issueKey)
backlog issue create -t "Title" -b "Desc" --type Bug --priority 3 -a @me --dry-run
```

## Other Commands

- **status** — `backlog status` (gh status equivalent: notifications, watched & assigned issues).
- **project** — `list`, `view <key>`, `edit [<key>]`, `current`, `init <key>` (creates `.backlog.yaml`). `edit` changes only the flags given; enable grandchild issues with `backlog project edit PROJ --subtasking-enabled --grandchild-issue-enabled` (needs project-admin rights). Set a global default with `backlog config set client.default.project PROJ`.
- **pr** — `list`/`view`/`create`/`edit`/`comment`/`close`/`merge`, all requiring `-R <repo>`. `--issue` links a related issue; `--markdown` on view converts Backlog notation.
- **document** — `list`/`tree`/`view`/`create`/`edit`/`delete`/`comment list`/`tag`/`attachment upload`/`attachment download`. **IDs are strings** (e.g. `01HXXXX`), unlike issue/wiki. Comments are read-only. `edit` updates title/emoji (`-t`, `--emoji`) and body (`--content`/`--content-file`, Markdown) and supports the patch flags (see "Patch Editing"); lossy Markdown is rejected with the reason shown. `attachment upload <id> <file>...` attaches directly.
- **wiki** — `list`/`view`/`create`/`edit`/`delete`. `--notify` on edit sends mail. **Patch mode**: `edit --patch '{"find":"old","replace":"new"}'`, `--append`, `--prepend`, `--safe`. See "Patch Editing" below.
- **milestone** — `list`/`view`/`create`/`edit`/`delete`. Filter issues with `backlog issue list -m`.
- **issue-type** — `list`/`view`/`create`/`edit`/`delete`. Backlog-specific; **required single value** on issue create.
- **category** — `list`/`create`/`delete`. Equivalent to GitHub labels (`backlog issue list -l`, `issue edit --category`).
- **custom-field** (alias `cf`) — `list`.
- **repo** — `list`/`view <name>`.
- **user** — `list`/`view <id>`.
- **space** — `backlog space` (space info).
- **priority** / **resolution** — `list` (master data for create/edit/close).
- **notification** (alias `notif`) — `list`/`read <id>`.
- **watching** (alias `watch`) — `list`/`add <key>`/`remove <key>`.
- **ai** — `prompt optimize`/`prompt apply` (tune AI summary prompts).
- **api** — direct authenticated requests like `gh api` (`-X`, `-F`, `-i`, `--input -`, `-s`). METHOD is optional and may come first: `backlog api [METHOD] <endpoint>` (GET/POST/PUT/PATCH/DELETE, case-insensitive, same as `-X`), e.g. `backlog api GET /api/v2/issues/PROJ-1/comments --jq '.[0].id'`. Read-only mode still blocks non-GET methods.
- `-L` is the `--limit` shorthand on every list command (`project list` / `wiki list` default 0 = all).
- **markdown migrate** — `init`/`list`/`status`/`apply`/`rollback`/`clean`/`snapshot`; `backlog markdown logs` for conversion logs.

## Patch Editing (Wiki, Issue Description & Document)

Partial updates (`--patch`, `--append`, `--prepend`, `--safe`) for wiki pages, issue descriptions and document bodies: mode selection guide, examples, error handling — see [references/patch-editing.md](references/patch-editing.md). Prefer the narrowest mode: `--patch` > `--append`/`--prepend` > `--safe` > direct replacement.

## File Operations

- **Space attachment** (upload foundation): `backlog space attachment upload <file>` → returns attachment ID as JSON.
- **Issue / Wiki / PR attachments**: `<noun> attachment list|upload|download|delete`. Upload auto-uploads via space attachment. (`pr` requires `-R <repo>`.)
- **Document attachments**: `backlog document attachment upload <id> <file>...` sends files directly to the document (no space-attachment step); `-o json` returns the attachment IDs. `attachment download <id> <attachment-id>` to fetch.
- **Attach at create/edit**: `backlog issue create --attach f.png` / `backlog issue edit <key> --attach f.pdf`.
- **Shared file links** (link existing project files): `issue|wiki sharedfile list|link|unlink`.
- **Project shared files**: `backlog file list|download -p <proj>` — **read-only** (Backlog has no upload/delete API for these).

## Global Flags

Available on all commands: `-p/--project`, `--output table|json`, `--json <fields>`, `--jq <expr>`, `--profile <name>`, `--space <host>`, `--no-color`, `--debug`.

## Text Formatting

**Check the project's rule before posting content** — `backlog project view PROJ --json textFormattingRule` returns `"backlog"` or `"markdown"`. Backlog-specific Markdown extensions (attached image embedding, issue/wiki links) and Backlog native notation are in [references/text-formatting.md](references/text-formatting.md).

## JSON Output (gh-compatible)

`--output json` (full), `--json field1,field2` (selected fields), `--json field -q '.[].field'` (jq filter).
Common fields: `issueKey`, `summary`, `description`, `status`, `assignee`, `priority`, `created`, `updated`, `projectKey`, `name`, `textFormattingRule`.
