package issue

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

// maxCommentsPerRequest は1回のコメント一覧APIリクエストで取得できる最大件数
const maxCommentsPerRequest = 100

// commentSummaryMaxRunes はテーブル表示でコメント本文の1行目を切り詰める上限（rune数）
const commentSummaryMaxRunes = 60

var commentListCmd = &cobra.Command{
	Use:   "list <issue-key>",
	Short: "List comments on an issue",
	Long: `List comments on an issue.

Comments are listed newest first by default. Use --limit 0 to list all comments.

Examples:
  backlog issue comment list PROJ-123
  backlog issue comment list PROJ-123 -L 50
  backlog issue comment list PROJ-123 -L 0 --order asc
  backlog issue comment list PROJ-123 --json id,content,created`,
	Args: cobra.ExactArgs(1),
	RunE: runCommentList,
}

var (
	commentListLimit int
	commentListOrder string
)

func init() {
	commentCmd.AddCommand(commentListCmd)
	commentListCmd.Flags().IntVarP(&commentListLimit, "limit", "L", 20, "Maximum number of comments to list (0 = all)")
	commentListCmd.Flags().StringVar(&commentListOrder, "order", "desc", "Sort order: asc or desc (newest first)")
}

// validateCommentListFlags は --limit と --order の値を検証する
func validateCommentListFlags(limit int, order string) error {
	if order != "asc" && order != "desc" {
		return fmt.Errorf("invalid --order %q: must be asc or desc", order)
	}
	if limit < 0 {
		return fmt.Errorf("invalid --limit %d: must be 0 or greater", limit)
	}
	return nil
}

// commentFetchCount は1回のAPIリクエストで取得する件数を返す。
// 0 の場合は fetchAllComments でページネーションする必要がある。
func commentFetchCount(limit int) int {
	if limit >= 1 && limit <= maxCommentsPerRequest {
		return limit
	}
	return 0
}

// limitComments は先頭 limit 件に切り詰める。nil は JSON で [] になるよう空スライスに変換する。
func limitComments(comments []api.Comment, limit int) []api.Comment {
	if comments == nil {
		return []api.Comment{}
	}
	if limit > 0 && len(comments) > limit {
		return comments[:limit]
	}
	return comments
}

// commentSummary はコメント本文の1行目をテーブル表示用に切り詰める
func commentSummary(content string) string {
	line := strings.SplitN(content, "\n", 2)[0]
	line = strings.TrimRight(line, "\r")
	runes := []rune(line)
	if len(runes) > commentSummaryMaxRunes {
		return string(runes[:commentSummaryMaxRunes-3]) + "..."
	}
	return line
}

func runCommentList(c *cobra.Command, args []string) error {
	if err := validateCommentListFlags(commentListLimit, commentListOrder); err != nil {
		return err
	}

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	issueKey, _ := cmdutil.ResolveIssueKey(args[0], cmdutil.GetCurrentProject(cfg))

	ctx := c.Context()
	var comments []api.Comment
	if n := commentFetchCount(commentListLimit); n > 0 {
		comments, err = client.GetComments(ctx, issueKey, &api.CommentListOptions{
			Count: n,
			Order: commentListOrder,
		})
	} else {
		comments, err = fetchAllComments(ctx, client, issueKey, commentListOrder, 0)
	}
	if err != nil {
		return fmt.Errorf("failed to get comments: %w", err)
	}
	comments = limitComments(comments, commentListLimit)

	profile := cfg.CurrentProfile()
	if profile.Output == "json" || profile.JQ != "" || profile.Template != "" {
		return cmdutil.OutputJSONFromProfile(comments, profile.JSONFields, profile.JQ, profile.Template)
	}

	if len(comments) == 0 {
		fmt.Fprintln(os.Stderr, "No comments found")
		return nil
	}

	table := ui.NewTable("ID", "AUTHOR", "CREATED", "CONTENT")
	for _, cm := range comments {
		created := ""
		if len(cm.Created) >= 10 {
			created = cm.Created[:10]
		}
		table.AddRow(
			strconv.Itoa(cm.ID),
			cm.CreatedUser.Name,
			created,
			commentSummary(cm.Content),
		)
	}
	table.RenderWithColor(os.Stdout, ui.IsColorEnabled())
	return nil
}
