package user

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

const (
	// maxProjectMemberRequests は権限不足時のフォールバックで同時に送るプロジェクトユーザー取得リクエスト数の上限
	maxProjectMemberRequests = 4

	fallbackNote = "Note: showing members of your accessible projects (listing all space users requires administrator permission)."
)

// userSource は user list が利用する Backlog API の読み取り操作
type userSource interface {
	GetUsers(ctx context.Context) ([]backlog.User, error)
	GetProjects(ctx context.Context, opts *api.ProjectListOptions) ([]api.Project, error)
	GetProjectUsers(ctx context.Context, projectIDOrKey string) ([]api.User, error)
}

var userListSearch string

var listCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List users",
	Long: `List users in the space.

If listing all space users is not permitted (non-administrators), lists the members of the projects you can access instead.

Examples:
  backlog user list
  backlog user list --search 藤江
  backlog user list --output json
  backlog user list --json id,userId,name`,
	RunE: runList,
}

func init() {
	listCmd.Flags().StringVarP(&userListSearch, "search", "s", "", "Filter users by name or userId (case-insensitive substring match)")
}

func runList(cmd *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(cmd)
	if err != nil {
		return err
	}

	users, fallback, err := loadUsers(cmd.Context(), client, userListSearch)
	if err != nil {
		return err
	}

	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(users)
	default:
		if fallback {
			fmt.Fprintln(os.Stderr, fallbackNote)
		}
		if len(users) == 0 {
			fmt.Println("No users found")
			return nil
		}
		outputUserTable(users)
		return nil
	}
}

// loadUsers はスペース内の全ユーザーを取得し、権限不足の場合はアクセス可能なプロジェクトのメンバーで代替する。
// fallback は代替取得を使ったかどうかを返す。
func loadUsers(ctx context.Context, src userSource, search string) (users []backlog.User, fallback bool, err error) {
	users, err = src.GetUsers(ctx)
	if err != nil {
		if !isPermissionDenied(err) {
			return nil, false, fmt.Errorf("failed to get users: %w", err)
		}
		users, err = fetchProjectMembers(ctx, src)
		if err != nil {
			return nil, false, err
		}
		fallback = true
	}

	return filterUsers(users, search), fallback, nil
}

// isPermissionDenied は Backlog API が権限不足（HTTP 403 または エラーコード 5）を返したかを判定する
func isPermissionDenied(err error) bool {
	apiErr, ok := api.AsAPIError(err)
	if !ok {
		return false
	}
	if apiErr.StatusCode == 403 {
		return true
	}
	for _, detail := range apiErr.Errors {
		if detail.Code == 5 {
			return true
		}
	}
	return false
}

// fetchProjectMembers はアクセス可能な全プロジェクトのメンバーを重複なく ID 昇順で返す
func fetchProjectMembers(ctx context.Context, src userSource) ([]backlog.User, error) {
	projects, err := src.GetProjects(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get projects: %w", err)
	}

	results := make([][]api.User, len(projects))
	errs := make([]error, len(projects))
	sem := make(chan struct{}, maxProjectMemberRequests)
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func(i, projectID int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i], errs[i] = src.GetProjectUsers(ctx, strconv.Itoa(projectID))
		}(i, p.ID)
	}
	wg.Wait()

	seen := make(map[int]struct{})
	members := make([]backlog.User, 0)
	for i := range projects {
		if errs[i] != nil {
			if apiErr, ok := api.AsAPIError(errs[i]); ok && (apiErr.StatusCode == 403 || apiErr.StatusCode == 404) {
				continue
			}
			return nil, fmt.Errorf("failed to get project members: %w", errs[i])
		}
		for _, u := range results[i] {
			if _, dup := seen[u.ID]; dup {
				continue
			}
			seen[u.ID] = struct{}{}
			members = append(members, toBacklogUser(u))
		}
	}

	sort.Slice(members, func(i, j int) bool {
		return members[i].ID.Value < members[j].ID.Value
	})
	return members, nil
}

// toBacklogUser は api.User を生成済みの backlog.User に変換する。未設定の任意項目は省略される。
func toBacklogUser(u api.User) backlog.User {
	out := backlog.User{
		ID:          backlog.NewOptInt(u.ID),
		UserId:      backlog.NewOptString(u.UserID),
		Name:        backlog.NewOptString(u.Name),
		RoleType:    backlog.NewOptInt(u.RoleType),
		Lang:        backlog.NewOptString(u.Lang),
		MailAddress: backlog.NewOptString(u.MailAddress),
	}
	if u.NulabAccount != nil {
		out.NulabAccount = backlog.NewOptNilNulabAccount(backlog.NulabAccount{
			NulabId:  backlog.NewOptString(u.NulabAccount.NulabID),
			Name:     backlog.NewOptString(u.NulabAccount.Name),
			UniqueId: backlog.NewOptString(u.NulabAccount.UniqueID),
		})
	}
	if u.LastLoginTime != "" {
		out.LastLoginTime = backlog.NewOptString(u.LastLoginTime)
	}
	return out
}

// filterUsers は name / userId / mailAddress の大文字小文字を区別しない部分一致でユーザーを絞り込む
func filterUsers(users []backlog.User, search string) []backlog.User {
	if search == "" {
		return users
	}
	query := strings.ToLower(search)
	filtered := make([]backlog.User, 0, len(users))
	for _, u := range users {
		if strings.Contains(strings.ToLower(u.Name.Value), query) ||
			strings.Contains(strings.ToLower(u.UserId.Value), query) ||
			strings.Contains(strings.ToLower(u.MailAddress.Value), query) {
			filtered = append(filtered, u)
		}
	}
	return filtered
}

func outputUserTable(users []backlog.User) {
	table := ui.NewTable("ID", "USER ID", "NAME", "MAIL", "ROLE")

	for _, u := range users {
		role := roleTypeName(u.RoleType.Value)
		table.AddRow(
			fmt.Sprintf("%d", u.ID.Value),
			u.UserId.Value,
			u.Name.Value,
			u.MailAddress.Value,
			role,
		)
	}

	table.RenderWithColor(os.Stdout, ui.IsColorEnabled())
}

func roleTypeName(roleType int) string {
	switch roleType {
	case 1:
		return "Admin"
	case 2:
		return "User"
	case 3:
		return "Reporter"
	case 4:
		return "Viewer"
	case 5:
		return "GuestReporter"
	case 6:
		return "GuestViewer"
	default:
		return fmt.Sprintf("Unknown(%d)", roleType)
	}
}
