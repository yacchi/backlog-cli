package document

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
)

var attachmentCmd = &cobra.Command{
	Use:   "attachment",
	Short: "Manage document attachments",
}

var attachmentDownloadCmd = &cobra.Command{
	Use:   "download <document-id> <attachment-id>",
	Short: "Download a document attachment",
	Long: `Download an attachment from a document.

Examples:
  backlog document attachment download 01HXXXXXXXX 123
  backlog document attachment download 01HXXXXXXXX 123 -o report.pdf
  backlog document attachment download 01HXXXXXXXX 123 -o -`,
	Args: cobra.ExactArgs(2),
	RunE: runAttachmentDownload,
}

var attachmentUploadCmd = &cobra.Command{
	Use:   "upload <document-id> <file> [<file>...]",
	Short: "Upload and attach file(s) to a document",
	Long: `Upload one or more local files and attach them to a document.

The file is sent directly to the document (unlike wiki/issue attachments, there
is no pre-upload to the space). Files are uploaded in the given order; a file
that fails is reported on stderr and the remaining files are still attempted.
The exit status is non-zero if any file failed.

With -o json, a JSON array of the attached attachments (including "id") is
printed to stdout. Failed files are not included ("[]" when none succeeded).

Examples:
  backlog document attachment upload 01HXXXXXXXX report.pdf
  backlog document attachment upload 01HXXXXXXXX a.png b.png
  backlog document attachment upload 01HXXXXXXXX report.pdf -o json`,
	Args: cobra.MinimumNArgs(2),
	RunE: runAttachmentUpload,
}

var (
	attachmentOutput string
	attachmentLink   bool
)

func init() {
	attachmentDownloadCmd.Flags().StringVarP(&attachmentOutput, "output", "o", "", "Output file path (use \"-\" for stdout)")
	attachmentDownloadCmd.Flags().BoolVar(&attachmentLink, "link", false, "Output download link as JSON {file, headers, url} instead of file content")
	if !cmdutil.IsMCPMode() {
		_ = attachmentDownloadCmd.Flags().MarkHidden("link")
	}
	attachmentCmd.AddCommand(attachmentDownloadCmd)
	attachmentCmd.AddCommand(attachmentUploadCmd)
}

// attachmentUploadClient はドキュメント添付アップロードに必要な API の最小インターフェース。
type attachmentUploadClient interface {
	UploadDocumentAttachment(ctx context.Context, documentID, filename string, r io.Reader) (*api.Attachment, error)
}

// attachmentUploadOne は 1 ファイルを開いてアップロードし、直後に閉じる。
func attachmentUploadOne(ctx context.Context, client attachmentUploadClient, documentID, path string) (*api.Attachment, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return client.UploadDocumentAttachment(ctx, documentID, filepath.Base(path), f)
}

// attachmentUploadFiles は引数順にファイルをアップロードする。失敗しても残りを続行し、
// 成功した添付と、失敗があったかどうかを返す。
func attachmentUploadFiles(ctx context.Context, client attachmentUploadClient, documentID string, paths []string, stdout, stderr io.Writer, jsonMode bool) ([]api.Attachment, bool) {
	results := []api.Attachment{}
	failed := false
	for _, path := range paths {
		att, err := attachmentUploadOne(ctx, client, documentID, path)
		if err != nil {
			// ogen のエラーのままでは Backlog の message / moreInfo が表示されないため変換する
			if apiErr, ok := api.AsAPIError(err); ok {
				err = apiErr
			}
			_, _ = fmt.Fprintf(stderr, "✗ %s: %v\n", path, err)
			failed = true
			continue
		}
		results = append(results, *att)
		if !jsonMode {
			_, _ = fmt.Fprintf(stdout, "✓ Attached %s (ID: %d)\n", att.Name, att.ID)
		}
	}
	return results, failed
}

func runAttachmentUpload(c *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}
	profile := cfg.CurrentProfile()
	jsonMode := profile.Output == "json"
	out := c.OutOrStdout()

	results, failed := attachmentUploadFiles(c.Context(), client, args[0], args[1:], out, c.ErrOrStderr(), jsonMode)

	if jsonMode {
		opts := cmdutil.JSONOutputOptions{Pretty: true}
		if profile.JSONFields != "" {
			opts.Fields = strings.Split(profile.JSONFields, ",")
		}
		if profile.Template != "" {
			opts.Template = profile.Template
		} else if profile.JQ != "" {
			opts.JQFilter = profile.JQ
		}
		if err := cmdutil.OutputJSON(out, results, opts); err != nil {
			return err
		}
	}
	if failed {
		return errors.New("one or more files failed to upload")
	}
	return nil
}

func runAttachmentDownload(c *cobra.Command, args []string) error {
	documentID := args[0]
	attachmentID, err := strconv.Atoi(args[1])
	if err != nil {
		return fmt.Errorf("invalid attachment ID: %s", args[1])
	}

	client, _, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	fallback := fmt.Sprintf("attachment-%d", attachmentID)
	apiPath := fmt.Sprintf("/documents/%s/attachments/%d", documentID, attachmentID)
	return cmdutil.RunAttachmentDownload(c.Context(), attachmentOutput, attachmentLink, fallback, apiPath,
		func(ctx context.Context, w io.Writer) (string, int64, error) {
			return client.DownloadDocumentAttachment(ctx, documentID, attachmentID, w)
		})
}
