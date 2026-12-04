package notification

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List notifications",
	Long: `List your notifications.

Examples:
  backlog notification list
  backlog notification list --unread
  backlog notification list -L 50
  backlog notification list --sender @me
  backlog notification list --order asc`,
	RunE: runList,
}

var (
	listLimit  int
	listUnread bool
	listOrder  string
	listSender string
	listMinID  int
	listMaxID  int
)

func init() {
	listCmd.Flags().IntVarP(&listLimit, "limit", "L", 20, "Maximum number of notifications to fetch")
	listCmd.Flags().BoolVar(&listUnread, "unread", false, "Show only unread notifications")
	listCmd.Flags().StringVar(&listOrder, "order", "desc", "Sort order: asc or desc")
	listCmd.Flags().StringVar(&listSender, "sender", "", "Filter by sender (user ID, userId, display name, or @me)")
	listCmd.Flags().IntVar(&listMinID, "min-id", 0, "Return notifications with ID greater than this value")
	listCmd.Flags().IntVar(&listMaxID, "max-id", 0, "Return notifications with ID less than this value")
}

func runList(c *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	profile := cfg.CurrentProfile()
	display := cfg.Display()
	ctx := c.Context()

	// 通知一覧取得
	opts := &api.NotificationListOptions{
		Count: listLimit,
		Order: listOrder,
		MinID: listMinID,
		MaxID: listMaxID,
	}

	// 送信者フィルター
	if listSender != "" {
		senderID, err := cmdutil.ResolveUserID(ctx, client, listSender)
		if err != nil {
			return fmt.Errorf("failed to resolve sender: %w", err)
		}
		opts.SenderID = senderID
	}

	notifications, err := client.GetNotifications(ctx, opts)
	if err != nil {
		return fmt.Errorf("failed to get notifications: %w", err)
	}

	// 未読のみフィルタ
	if listUnread {
		var unread []api.UserNotification
		for _, n := range notifications {
			if !n.AlreadyRead {
				unread = append(unread, n)
			}
		}
		notifications = unread
	}

	// 出力
	switch profile.Output {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(notifications)
	default:
		return renderNotificationList(notifications, profile, display)
	}
}

func renderNotificationList(notifications []api.UserNotification, profile *config.ResolvedProfile, display *config.ResolvedDisplay) error {
	if len(notifications) == 0 {
		fmt.Println("No notifications")
		return nil
	}

	// ハイパーリンク設定
	ui.SetHyperlinkEnabled(display.Hyperlink)

	// フィールドフォーマッター
	formatter := ui.NewFieldFormatter(display.Timezone, display.DateTimeFormat, nil)

	for _, n := range notifications {
		// 既読/未読マーカー
		marker := " "
		if !n.AlreadyRead {
			marker = ui.Yellow("●")
		}

		// 通知理由
		reason := formatReason(n.Reason)

		// ターゲット情報
		var target, targetURL string
		if n.Issue != nil {
			target = fmt.Sprintf("%s %s", n.Issue.IssueKey, truncate(n.Issue.Summary, 40))
			targetURL = fmt.Sprintf("https://%s/view/%s", profile.Space, n.Issue.IssueKey)
		} else if n.PullRequest != nil {
			target = fmt.Sprintf("PR #%d", n.PullRequest.Number)
			targetURL = "" // PRのURLは project/repo が必要で複雑なためスキップ
		}

		// 日時
		created := formatter.FormatDateTime(n.Created, "created")

		// 出力
		if targetURL != "" {
			fmt.Printf("%s %s %s %s %s\n",
				marker,
				ui.Cyan(fmt.Sprintf("[%d]", n.ID)),
				reason,
				ui.Hyperlink(targetURL, target),
				ui.Gray(created))
		} else {
			fmt.Printf("%s %s %s %s %s\n",
				marker,
				ui.Cyan(fmt.Sprintf("[%d]", n.ID)),
				reason,
				target,
				ui.Gray(created))
		}

		// コメント内容（あれば）
		if n.Comment != nil && n.Comment.Content != "" {
			content := truncate(strings.ReplaceAll(n.Comment.Content, "\n", " "), 60)
			fmt.Printf("    %s\n", ui.Gray(content))
		}
	}

	return nil
}

func formatReason(reasonID int) string {
	switch reasonID {
	case 1:
		return ui.Green("Assigned")
	case 2:
		return ui.Blue("Commented")
	case 3:
		return ui.Yellow("Issue added")
	case 4:
		return ui.Yellow("Issue updated")
	case 5:
		return ui.Gray("File added")
	case 6:
		return ui.Gray("Project user added")
	case 9:
		return ui.Gray("Other")
	case 10:
		return ui.Green("PR assigned")
	case 11:
		return ui.Blue("PR commented")
	case 12:
		return ui.Yellow("PR added")
	case 13:
		return ui.Yellow("PR updated")
	case 14:
		return ui.Blue("Document commented")
	case 15:
		return ui.Blue("Document comment replied")
	case 17:
		return ui.Cyan("Document mention")
	default:
		return ui.Gray("Notification")
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
