package document

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var editCmd = &cobra.Command{
	Use:   "edit <document-id>",
	Short: "Edit a document",
	Long: `Edit an existing document's title, emoji and/or body.

Title and emoji:
  --title and --emoji are sent only when given; an explicit empty value is sent
  as is (--title "" empties the title, --emoji "" removes the emoji).

    backlog document edit <document-id> --title "New title"
    backlog document edit <document-id> --emoji ""

Body (content):
  The body is replaced as Markdown. Markdown that the API cannot convert
  without loss is rejected: the document stays unchanged and the API's reason
  (moreInfo) is shown in the error message. Empty or whitespace-only content
  is refused in direct mode so the body is never cleared by accident.

  Direct replacement (default, last write wins):
    backlog document edit <document-id> --content "# Heading"
    cat body.md | backlog document edit <document-id> --content-file -

  Safe replacement (conflict detection with three-way merge):
    backlog document edit <document-id> --content-file body.md --safe

  Search-and-replace patch (JSON):
    backlog document edit <document-id> --patch '{"find":"old","replace":"new"}'
    backlog document edit <document-id> --patch '[{"find":"A","replace":"A2"},{"find":"B","replace":"B2"}]'
    echo '[{"find":"old","replace":"new"}]' | backlog document edit <document-id> --patch-file -

  Append/Prepend:
    backlog document edit <document-id> --append "Text to add at end"
    backlog document edit <document-id> --prepend "Text to add at start"

Patch modes (--patch, --patch-file, --append, --prepend, --safe) read the
current body as Markdown (the document's "plain" field), apply the change and
write it back with conflict detection. If another user modified the document
concurrently, a three-way merge is attempted automatically; an unresolvable
conflict aborts without writing. Patch flags cannot be combined with
--content/--content-file unless --safe is given.

Title/emoji and content are updated by separate API calls: the content is
updated first, then the title/emoji. If the title/emoji update fails after the
content was updated, a warning is printed and the command fails.

Output:
  backlog document edit <document-id> --title "New title" -o json`,
	Args: cobra.ExactArgs(1),
	RunE: runEdit,
}

var (
	editTitle       string
	editEmoji       string
	editContent     string
	editContentFile string
	editPatch       string
	editPatchFile   string
	editAppend      string
	editPrepend     string
	editSafe        bool
)

func init() {
	editCmd.Flags().StringVarP(&editTitle, "title", "t", "", "New title (\"\" empties the title)")
	editCmd.Flags().StringVar(&editEmoji, "emoji", "", "New emoji (\"\" removes the emoji)")
	editCmd.Flags().StringVarP(&editContent, "content", "c", "", "New content (Markdown); replaces the whole body")
	editCmd.Flags().StringVarP(&editContentFile, "content-file", "F", "", "Read content from file (use \"-\" to read from standard input)")
	editCmd.Flags().BoolVar(&editSafe, "safe", false, "Use conflict detection with three-way merge for content replacement")
	editCmd.Flags().StringVar(&editPatch, "patch", "", "Search-and-replace as JSON: {\"find\":\"...\",\"replace\":\"...\"} or array")
	editCmd.Flags().StringVar(&editPatchFile, "patch-file", "", "Read patch JSON from file (use \"-\" for stdin)")
	editCmd.Flags().StringVar(&editAppend, "append", "", "Text to append to current content")
	editCmd.Flags().StringVar(&editPrepend, "prepend", "", "Text to prepend to current content")
}

// editValidateFlags は API 呼び出し前にフラグの組み合わせを検証する。
func editValidateFlags(hasTitleOrEmoji, hasContent, hasPatch, safe bool) error {
	if !hasTitleOrEmoji && !hasContent && !hasPatch && !safe {
		return errors.New("no changes specified. Use --title, --emoji, --content, --content-file, --patch, --append, or --prepend")
	}
	if hasPatch && hasContent && !safe {
		return errors.New("--patch/--append/--prepend cannot be combined with --content/--content-file (use --safe for safe full replacement)")
	}
	return nil
}

// editValidateDirectContent は直接置換モードで本文を空にする更新を拒否する。
func editValidateDirectContent(content string) error {
	if strings.TrimSpace(content) == "" {
		return errors.New("empty content: refusing to clear the document body")
	}
	return nil
}

// editTitleInput は指定されたフラグ（Changed）だけを含むタイトル・絵文字更新入力を返す。
// どちらも指定されていなければ nil。
func editTitleInput(fs *pflag.FlagSet) *api.UpdateDocumentInput {
	titleChanged := fs.Changed("title")
	emojiChanged := fs.Changed("emoji")
	if !titleChanged && !emojiChanged {
		return nil
	}
	input := &api.UpdateDocumentInput{}
	if titleChanged {
		v, _ := fs.GetString("title")
		input.Title = &v
	}
	if emojiChanged {
		v, _ := fs.GetString("emoji")
		input.Emoji = &v
	}
	return input
}

// editDocumentClient は editApply が使う *api.Client のサブセット。
type editDocumentClient interface {
	UpdateDocument(ctx context.Context, documentID string, input *api.UpdateDocumentInput) (*api.UpdatedDocument, error)
	UpdateDocumentContent(ctx context.Context, documentID, content string) (*api.UpdatedDocument, error)
	SafeUpdateDocumentContent(ctx context.Context, documentID string, patchFn func(current string) (string, error)) (*api.SafeUpdateDocumentResult, error)
}

// editPlan は edit コマンドが実行する更新内容。
type editPlan struct {
	direct     bool                         // 本文を content で直接置換する
	content    string                       // 直接置換する本文
	patchFn    func(string) (string, error) // 非 nil なら競合検知付き（safe/patch）で本文を更新する
	titleInput *api.UpdateDocumentInput     // nil ならタイトル・絵文字は更新しない
}

// editApply は本文 → タイトル・絵文字の順で更新を実行し、最後に成功した応答と三方マージの有無を返す。
func editApply(ctx context.Context, client editDocumentClient, documentID string, plan editPlan, errOut io.Writer) (*api.UpdatedDocument, bool, error) {
	var doc *api.UpdatedDocument
	merged := false
	contentUpdated := false

	switch {
	case plan.patchFn != nil:
		result, err := client.SafeUpdateDocumentContent(ctx, documentID, plan.patchFn)
		if err != nil {
			var conflictErr *api.ConflictError
			if errors.As(err, &conflictErr) {
				_, _ = fmt.Fprintf(errOut, "%s %s\n", ui.Red("✗"), conflictErr.Error())
				_, _ = fmt.Fprintf(errOut, "  Hint: resolve the conflict manually, or use --content without --safe to force overwrite.\n")
				return nil, false, err
			}
			return nil, false, fmt.Errorf("failed to update document content: %w", err)
		}
		doc = result.Document
		merged = result.Merged
		contentUpdated = true
	case plan.direct:
		updated, err := client.UpdateDocumentContent(ctx, documentID, plan.content)
		if err != nil {
			return nil, false, fmt.Errorf("failed to update document content: %w", err)
		}
		doc = updated
		contentUpdated = true
	}

	if contentUpdated {
		if doc.Code != "" && plan.titleInput != nil {
			_, _ = fmt.Fprintf(errOut, "%s document content was not updated (%s); updating title/emoji\n", ui.Yellow("!"), doc.Code)
		}
		if doc.MarkdownIsFallback {
			_, _ = fmt.Fprintf(errOut, "%s the response's plain text is fallback text, not Markdown; do not reuse it as document content\n", ui.Yellow("!"))
		}
	}

	if plan.titleInput != nil {
		updated, err := client.UpdateDocument(ctx, documentID, plan.titleInput)
		if err != nil {
			if contentUpdated {
				_, _ = fmt.Fprintf(errOut, "%s document content was updated, but updating the title/emoji failed\n", ui.Yellow("!"))
				return nil, false, fmt.Errorf("content updated but failed to update title/emoji: %w", err)
			}
			return nil, false, fmt.Errorf("failed to update document: %w", err)
		}
		doc = updated
	}

	return doc, merged, nil
}

// editPrintResult は更新結果を出力形式に応じて表示する。
func editPrintResult(out io.Writer, profile *config.ResolvedProfile, doc *api.UpdatedDocument, merged bool) error {
	if profile.Output == "json" {
		return cmdutil.OutputJSONFromProfileTo(out, doc, profile)
	}
	if doc.Code != "" {
		if _, err := fmt.Fprintf(out, "%s Document not updated (%s): %s (ID: %s)\n", ui.Yellow("!"), doc.Code, doc.Title, doc.ID); err != nil {
			return err
		}
	} else {
		label := "Document updated"
		if merged {
			label = "Document updated (auto-merged)"
		}
		if _, err := fmt.Fprintf(out, "%s %s: %s (ID: %s)\n", ui.Green("✓"), label, doc.Title, doc.ID); err != nil {
			return err
		}
	}
	url := fmt.Sprintf("https://%s/document/%s", profile.Space, doc.ID)
	_, err := fmt.Fprintf(out, "URL: %s\n", ui.Cyan(url))
	return err
}

func runEdit(c *cobra.Command, args []string) error {
	flags := c.Flags()
	hasTitleOrEmoji := flags.Changed("title") || flags.Changed("emoji")
	hasContent := flags.Changed("content") || editContentFile != ""
	hasPatch := editPatch != "" || editPatchFile != "" || editAppend != "" || editPrepend != ""

	if err := editValidateFlags(hasTitleOrEmoji, hasContent, hasPatch, editSafe); err != nil {
		return err
	}

	var plan editPlan
	if hasPatch || editSafe {
		var ops []api.PatchOp
		if editPatch != "" || editPatchFile != "" {
			patchJSON, err := cmdutil.ResolveBody(editPatch, editPatchFile, false, nil, nil)
			if err != nil {
				return fmt.Errorf("failed to read patch: %w", err)
			}
			ops, err = cmdutil.ParsePatchOps(patchJSON)
			if err != nil {
				return err
			}
		}

		var fullReplace string
		if editSafe && hasContent {
			content, err := cmdutil.ResolveBody(editContent, editContentFile, false, nil, nil)
			if err != nil {
				return fmt.Errorf("failed to read content: %w", err)
			}
			fullReplace = content
		}

		patchFn, err := cmdutil.BuildPatchFn(ops, editPrepend, editAppend, fullReplace)
		if err != nil {
			return err
		}
		plan.patchFn = patchFn
	} else if hasContent {
		content, err := cmdutil.ResolveBody(editContent, editContentFile, false, nil, nil)
		if err != nil {
			return fmt.Errorf("failed to read content: %w", err)
		}
		if err := editValidateDirectContent(content); err != nil {
			return err
		}
		plan.direct = true
		plan.content = content
	}
	plan.titleInput = editTitleInput(flags)

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	doc, merged, err := editApply(c.Context(), client, args[0], plan, os.Stderr)
	if err != nil {
		return err
	}

	profile := cfg.CurrentProfile()
	return editPrintResult(os.Stdout, profile, doc, merged)
}
