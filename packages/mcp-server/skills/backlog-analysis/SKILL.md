---
name: backlog-analysis
description: Use when a Backlog question needs many calls or aggregation — counts per assignee or status, cross-project reports, trends over time. Covers choosing backlog_query_script vs backlog_mutate_script, calling backlog() correctly, and ready-made script templates.
metadata:
  version: "1"
---

# Analysing Backlog data with scripts

When answering takes more than two or three `backlog_query` calls — loops over projects or issues, counting, grouping, joining — do it in one Python script instead.

| Tool | Allowed | Use for |
|---|---|---|
| `backlog_query_script` | read-only commands (list, view, GET) | reports, counts, trends |
| `backlog_mutate_script` | reads and writes | bulk updates, e.g. reassign every issue matching a condition |

Prefer `backlog_query_script` unless the task must change data. Confirm bulk writes with the user before running them.

## The `backlog()` helper

- Takes the CLI arguments as **one string**, exactly as after `backlog` on the command line:
  `backlog('issue list -p PROJ -L 0 --json=issueKey,status,assignee')`.
  It is not an HTTP client: `backlog('GET /api/v2/issues')` is wrong (raw API calls are `backlog('api /api/v2/...')`).
- With `--json` it returns parsed Python lists/dicts — do **not** `json.loads()` the result. Without `--json` it returns text.
- It is a normal synchronous function: no `await`. It works inside functions, loops and comprehensions, and you can index the result directly.
- A failing command raises `RuntimeError` with the CLI's message. Catch it when a loop should continue past one bad item.
- The number of `backlog()` calls per run is capped by the server. Fetch lists with `-L 0` and `--json=<fields>` once, then aggregate in Python — don't call `issue view` per issue unless you need fields the list lacks.
- Standard library only (`json`, `collections`, `datetime`, `re`, `statistics`, …). Network, files and subprocesses are blocked.
- Output: `print()` what you want returned. If nothing is printed, the value of the last expression is returned.

## Fetching tips

- `issue list` defaults to 30 open issues. Add `-L 0` for all, `-s all` to include closed ones.
- Cross-project: `-p all` (every accessible project) or `-p A,B,C`.
- Narrow on the server, not in Python, when a flag exists: `--updated-since`, `--created-since`, `--status`, `-a`, `--involved @me`.
- `--status`, `-T/--type`, `--category` and `-m/--milestone` work only with a **single** project. For `-p all` or several projects, use `-s open|closed|all` and filter status or type in Python, or loop over projects.
- Request only needed fields: `--json=issueKey,summary,status,assignee,updated`. Nested values come back as dicts, e.g. `issue['status']['name']`, and `assignee` may be `None`.

## Templates

[templates/aggregate-by-assignee.py](templates/aggregate-by-assignee.py) — open issues per assignee and status. Adapt it and pass it as the `script` of `backlog_query_script`; it is not meant to run anywhere else.
