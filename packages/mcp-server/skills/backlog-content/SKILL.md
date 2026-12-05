---
name: backlog-content
description: Use when writing or editing Backlog wiki pages, documents, issue descriptions or comments, or when attaching, embedding or downloading files. Covers patch editing, the project's text formatting rule (Markdown vs Backlog notation), and passing long text via the files parameter.
metadata:
  version: "1"
---

# Writing and editing Backlog content

Read with `backlog_query`, write with `backlog_mutate`. `args` is everything you would type after `backlog`. Exact flags: `backlog_help` with the command name (e.g. `wiki edit`).

## 1. Check the formatting rule first

Before writing any body, wiki page or comment, run `project view PROJ --json=textFormattingRule`. It returns `"markdown"` or `"backlog"`, and the two syntaxes are not interchangeable. Write in the project's syntax: [references/text-formatting.md](references/text-formatting.md) lists the Backlog-specific Markdown extensions (embedding attached images, issue and wiki links) and the native Backlog notation.

## 2. Pass long text through `files`

Inline `-b "..."` breaks on quotes and newlines. Put the text in the tool's `files` parameter and reference it as `$file[0]`, `$file[1]`, …:

```
backlog_mutate
  args:  wiki create -p PROJ -n "Meeting notes" --content-file $file[0]
  files: [{"content": "# 2026-12-05\n- decided ...", "encoding": "utf8"}]
```

The same works for `--body-file` (issues, comments), `--content-file` (wiki, documents), `--patch-file` and `--attach`.

## 3. Edit only what changes

For an existing wiki page, issue description or document body, do not regenerate the whole text. Pick the narrowest mode:

| Goal | Flag |
|---|---|
| Change specific text | `--patch '{"find":"old","replace":"new"}'` (array for several) |
| Add to the end / start | `--append "..."` / `--prepend "..."` |
| Rewrite, but keep others' concurrent edits | full `--content`/`--body` plus `--safe` |
| Overwrite (last resort) | full `--content`/`--body` |

`patch target not found` means the text changed since you read it: view it again and retry. Details, combinations and error handling: [references/patch-editing.md](references/patch-editing.md).

## Wiki and documents

- Wiki pages use **numeric IDs**: `wiki list -p PROJ` first, then `wiki view 12345`.
- Documents use **string IDs** (e.g. `01HXXXX…`): `document list -p PROJ` or `document tree -p PROJ`, then `document view <id>`. Document bodies are Markdown; `document edit` takes `--content`/`--content-file` and the patch flags. When patching a document, match against `document view <id> --markdown`. Document comments are read-only.

## Attachments

- Upload while creating or editing: `issue create ... --attach $file[0]`, `issue comment PROJ-1 -b "see log" --attach $file[0]`; give the file name in `files[].name` (e.g. `"name": "diagram.png"`, base64 content).
- Existing items: `issue attachment upload PROJ-1 $file[0]`, `wiki attachment upload <id> $file[0]`, `document attachment upload <id> $file[0]`.
- Embed an uploaded image in a Markdown body with `![alt][filename]` — not `![alt](url)`. See the text formatting reference.
- Download: `issue attachment download PROJ-1 <attachmentId> --link` (also `wiki attachment download`, `file download <id> -p PROJ`) returns `{file, url, headers}`; fetch the URL with those headers if you can make HTTP requests. Do not use the `api` subcommand for binary files.
- Project shared files (`file list` / `file download`) are read-only.
