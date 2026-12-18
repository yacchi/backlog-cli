---
name: backlog-issues
description: Use when viewing, searching, creating or updating Backlog issues and their comments, or when an issue key such as PROJ-123 appears. Covers resolving issue type, priority and assignee before creating, reading all comments, and cross-project search.
metadata:
  version: "1"
---

# Backlog issues

Read with `backlog_query`, write with `backlog_mutate`. `args` is everything you would type after `backlog` on the command line. For exact flags of any command, call `backlog_help` with the command name (e.g. `issue list`).

## Viewing an issue

- `issue view PROJ-123` — full issue. `--brief` for key/summary/status/assignee/URL only.
- Comments: `-c` takes an **optional** value, so a value must be joined with `=`:
  - `issue view PROJ-123 -c=all` — all comments (`-c all` with a space does NOT work)
  - `-c=50` — latest 50; `--comments-order asc` for oldest first; `--comments-since <commentId>` for new ones only
- `issue comment list PROJ-123 -L 0` lists comments on their own (`-L 0` = all) and supports `--json`.
- `--markdown` converts Backlog notation to GFM when the body is hard to read.

## Searching

- `issue list` needs a project: `-p PROJ`, several `-p PROJ1,PROJ2`, or every accessible project `-p all`.
- Default limit is 30. Use `-L 0` for all matches, or `--count` when only the number matters.
- Default state is open. `-s closed` / `-s all` to widen.
- Common filters: `--mine`, `-a @me|<name>`, `--involved @me` (assignee or author), `-S <keyword>`, `--status 処理中,完了`, `--priority 高`, `-T <type>`, `--updated-since YYYY-MM-DD`, `--parent PROJ-1`.
- `--status`, `-T`, `--category` and `-m` need a single `-p PROJ`; they fail with `-p all` or a project list.
- Ask for only the fields you need: `--json=issueKey,summary,status,assignee`. `--jq` filters the JSON.
- More than a couple of calls (per-project loops, counting, grouping)? Use the `backlog-analysis` skill.

## Creating an issue

Creation needs **type** and **priority**; resolve them before calling, don't guess:

1. Issue type: `project view PROJ --json=issueTypes` (or `issue-type list -p PROJ --json`). `--type` accepts the name or ID.
2. Priority: `--priority` accepts a name (`高` / `中` / `低`, or English such as `high`) or ID (2=高, 3=中, 4=低; `priority list --json` to confirm).
3. Assignee (optional): use the `who` tool to find the person, then `-a <userId or name>`; `@me` for yourself.
4. Body: check the project's text formatting rule first (see the `backlog-content` skill), and pass multi-line bodies through the `files` parameter:
   `issue create -p PROJ -t "Title" --type タスク --priority 中 --body-file $file[0]` with `files: [{content: "...", encoding: "utf8"}]`.

Child / grandchild issues: add `--parent PROJ-1`. Three levels are possible only when the project has grandchild issues enabled.

After `issue create` returns, use its result; never call create again for the same issue:

- Without output flags the result is one JSON line, e.g. `{"issueKey":"PROJ-123","id":123,"url":"https://example.backlog.jp/view/PROJ-123","created":true}`. `created:false` means an existing issue was returned and nothing was created. Leave out `--json` / `--jq` / `--format`: with them an existing issue comes back without the `created` flag.
- Repeating the same create (same title, type, assignee and parent; open; created by you within the last 10 minutes) returns that issue with `created:false`. Add `--dedupe-by none` only when a second issue with the same title is intended.
- `--idempotency-key <key>` returns the issue that already carries the key instead of creating another; `--dedupe-by title` skips creating when an open issue with the same title exists in the project.
- Result lost? Look the issue up with `backlog_query` (`issue list -p PROJ -S "Title" --json=issueKey,summary`) instead of creating again.
- Preview without writing: run the same args plus `--dry-run` through `backlog_query`; it prints the resolved request as JSON. `--dry-run` also works on the other create commands and on `issue edit` / `close` / `reopen` / `delete` / `comment`.

## Updating

- `issue edit PROJ-123 --status 処理中` / `--priority 高` / `-a <user>` / `--due YYYY-MM-DD` / `--milestone <name>`. Status and priority take one value (name or ID).
- Description: prefer partial edits (`--patch`, `--append`) over replacing the whole body — see the `backlog-content` skill.
- Comment: `issue comment PROJ-123 --body-file $file[0]`; fix your last comment with `--edit-last`.
- Close / reopen: `issue close PROJ-123 -c "reason"` (`--resolution <ID>`, IDs from `resolution list --json`), `issue reopen PROJ-123`.
- Related issues (flat "see also" links, not parent/child): `issue view PROJ-123 --related`, `issue related PROJ-123`, `issue related add|remove ...`.

## Pitfalls

- Status, priority and type names are case-insensitive and fuzzy-matched, but unknown names fail — look them up instead of retrying variations.
- Deleting an issue is irreversible and needs admin rights; confirm with the user first.
- If a write is rejected as read-only, the space was connected read-only; tell the user instead of retrying.
