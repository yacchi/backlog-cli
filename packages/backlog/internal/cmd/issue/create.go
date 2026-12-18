package issue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var createCmd = &cobra.Command{
	Use:     "create",
	Aliases: []string{"new"},
	Short:   "Create a new issue",
	Long: `Create a new issue in the project.

Without the title or body text supplied through flags, the command will
interactively prompt for the required information. When standard input is
not a terminal, provide --title, --type, and --priority.

An @name in the body that matches exactly one project member is converted to a
Backlog mention so that the member is notified. Use --no-mention-convert to post
the body unchanged.

Backlog issues can be nested up to three levels: parent -> child ->
grandchild ("孫課題"). Whether the third (grandchild) level is allowed
depends on the project's own settings: a project must have subtasking
enabled, and the grandchild level enabled on top of that. If grandchild
nesting is not enabled for the project, the Backlog API rejects giving a
parent to an issue whose own parent is already set (that combination
would create a grandchild), so a --parent value that looks valid can
still be rejected by the server depending on the project's configuration.
Use --parent here to CREATE this issue as a child (or grandchild) of an
existing one; this is different from 'backlog issue list --parent', which
FILTERS existing issues by their parent rather than setting one.

Examples:
  # Interactive mode
  backlog issue create

  # Non-interactive mode
  backlog issue create --title "Bug fix" --body "Details here" --type Bug --priority 3 --assignee @me

  # Set the priority by name (高/中/低, or high/medium/low) instead of its ID
  backlog issue create --title "Bug fix" --type Bug --priority 中

  # Read body from file
  backlog issue create --title "Feature" --body-file spec.md

  # Read body from stdin
  cat description.md | backlog issue create --title "New feature" --body-file -

  # Open editor for body
  backlog issue create --title "Bug" --editor

  # Assign to yourself
  backlog issue create -t "Task" -a @me

  # Create a child issue under PROJ-1 (--parent accepts an issue key or numeric ID)
  backlog issue create --title "Sub-task" --type Task --priority 3 --parent PROJ-1

  # Create a child issue and get its numeric ID back for further scripting
  backlog issue create --title "Sub-task" --type Task --priority 3 --parent PROJ-1 --output json --jq .id`,
	RunE: runCreate,
}

var (
	createTitle       string
	createBody        string
	createBodyFile    string
	createType        string
	createPriority    string
	createAssignee    string
	createDueDate     string
	createEditor      bool
	createMilestones  string
	createCategories  string
	createParent      string
	createAttachFiles []string
)

type createPromptState struct {
	Title    string
	Type     string
	Priority string
}

func init() {
	createCmd.Flags().StringVarP(&createTitle, "title", "t", "", "Issue title (summary)")
	createCmd.Flags().StringVarP(&createBody, "body", "b", "", "Issue body (description)")
	createCmd.Flags().StringVarP(&createBodyFile, "body-file", "F", "", "Read body text from file (use \"-\" to read from standard input)")
	createCmd.Flags().StringVar(&createType, "type", "", "Issue type ID or name")
	createCmd.Flags().StringVar(&createPriority, "priority", "", "Priority ID or name (e.g. 3, 中, high)")
	createCmd.Flags().StringVarP(&createAssignee, "assignee", "a", "", "Assignee (user ID, userId, display name, or @me)")
	createCmd.Flags().StringVar(&createDueDate, "due", "", "Due date (YYYY-MM-DD)")
	createCmd.Flags().BoolVarP(&createEditor, "editor", "e", false, "Open editor to write the body")
	createCmd.Flags().StringVarP(&createMilestones, "milestone", "m", "", "Milestone IDs or names (comma-separated)")
	createCmd.Flags().StringVar(&createCategories, "category", "", "Category IDs or names (comma-separated)")
	createCmd.Flags().StringVar(&createParent, "parent", "", "Parent issue ID or key (e.g. PROJ-123 or 12345) to create this issue as a child (or grandchild) of")
	createCmd.Flags().StringArrayVar(&createAttachFiles, "attach", nil, "Attach local file(s) by path (can be specified multiple times)")
	addNoMentionConvertFlag(createCmd)
}

func runCreate(c *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	if err := cmdutil.RequireProject(cfg); err != nil {
		return err
	}

	projectKey := cmdutil.GetCurrentProject(cfg)
	ctx := c.Context()

	// プロジェクト情報取得
	project, err := client.GetProject(ctx, projectKey)
	if err != nil {
		return fmt.Errorf("failed to get project: %w", err)
	}

	// 課題種別を取得
	issueTypes, err := client.GetIssueTypes(ctx, projectKey)
	if err != nil {
		return fmt.Errorf("failed to get issue types: %w", err)
	}

	interactive := ui.IsInteractiveInput()
	if !interactive {
		if err := validateNonInteractiveCreateFlags(createPromptState{
			Title:    createTitle,
			Type:     createType,
			Priority: createPriority,
		}, issueTypes); err != nil {
			return err
		}
	}

	// 入力
	input := &api.CreateIssueInput{
		ProjectID: project.ID,
	}

	// 件名（タイトル）
	if createTitle != "" {
		input.Summary = createTitle
	} else if interactive {
		input.Summary, err = ui.Input("Title:", "")
		if err != nil {
			return err
		}
		if input.Summary == "" {
			return fmt.Errorf("title is required")
		}
	} else {
		return fmt.Errorf("--title is required when not running interactively")
	}

	// 課題種別
	if createType != "" {
		issueTypeIDs, err := cmdutil.ResolveIssueTypeIDs(ctx, client, projectKey, createType)
		if err != nil {
			return fmt.Errorf("failed to resolve issue type: %w", err)
		}
		input.IssueTypeID = issueTypeIDs[0]
	} else if interactive {
		typeOpts := make([]ui.SelectOption, len(issueTypes))
		for i, t := range issueTypes {
			typeOpts[i] = ui.SelectOption{
				Value:       fmt.Sprintf("%d", t.ID),
				Description: t.Name,
			}
		}

		selected, err := ui.SelectWithDesc("Issue type:", typeOpts)
		if err != nil {
			return err
		}
		input.IssueTypeID, _ = strconv.Atoi(selected)
	} else {
		return fmt.Errorf("--type is required when not running interactively")
	}

	// 優先度
	priorityID, err := resolveSingleFlagID(ctx, func(ctx context.Context, v string) ([]int, error) {
		return cmdutil.ResolvePriorityIDs(ctx, client, v)
	}, "priority", createPriority)
	if err != nil {
		return err
	}
	if priorityID > 0 {
		input.PriorityID = priorityID
	} else if interactive {
		// デフォルトは「中」(ID=3)
		priorityOpts := []ui.SelectOption{
			{Value: "2", Description: "高"},
			{Value: "3", Description: "中"},
			{Value: "4", Description: "低"},
		}

		selected, err := ui.SelectWithDesc("Priority:", priorityOpts)
		if err != nil {
			return err
		}
		input.PriorityID, _ = strconv.Atoi(selected)
	} else {
		return fmt.Errorf("--priority is required when not running interactively")
	}

	// 担当者
	if createAssignee != "" {
		assigneeID, err := cmdutil.ResolveProjectAssigneeID(ctx, client, projectKey, createAssignee)
		if err != nil {
			return fmt.Errorf("failed to resolve assignee: %w", err)
		}
		input.AssigneeID = assigneeID
	} else if interactive {
		// 担当者選択（オプション）
		users, err := client.GetProjectUsers(ctx, projectKey)
		if err == nil && len(users) > 0 {
			userOpts := make([]ui.SelectOption, len(users)+1)
			userOpts[0] = ui.SelectOption{Value: "0", Description: "(unassigned)"}
			for i, u := range users {
				userOpts[i+1] = ui.SelectOption{
					Value:       fmt.Sprintf("%d", u.ID),
					Description: u.Name,
				}
			}

			selected, err := ui.SelectWithDesc("Assignee:", userOpts)
			if err != nil {
				return err
			}
			input.AssigneeID, _ = strconv.Atoi(selected)
		}
	}

	// 説明（ボディ）
	var interactiveBodyInput func() (string, error)
	if interactive {
		interactiveBodyInput = func() (string, error) {
			return ui.Input("Body (optional):", "")
		}
	}
	input.Description, err = cmdutil.ResolveBody(
		createBody,
		createBodyFile,
		createEditor,
		openEditor,
		interactiveBodyInput,
	)
	if err != nil {
		return fmt.Errorf("failed to get body: %w", err)
	}
	input.Description = convertMentions(c, client, projectKey, input.Description)

	// 期限
	if createDueDate != "" {
		input.DueDate = createDueDate
	}

	// マイルストーン
	if createMilestones != "" {
		milestoneIDs, err := cmdutil.ResolveMilestoneIDs(ctx, client, projectKey, createMilestones)
		if err != nil {
			return fmt.Errorf("failed to resolve milestones: %w", err)
		}
		input.MilestoneIDs = milestoneIDs
	}

	// カテゴリ
	if createCategories != "" {
		categoryIDs, err := cmdutil.ResolveCategoryIDs(ctx, client, projectKey, createCategories)
		if err != nil {
			return fmt.Errorf("failed to resolve categories: %w", err)
		}
		input.CategoryIDs = categoryIDs
	}

	// 親課題（孫課題を含む3階層の親子付け）
	if createParent != "" {
		parentID, err := resolveParentIssueID(ctx, func(ctx context.Context, value string) ([]int, error) {
			return cmdutil.ResolveIssueIDs(ctx, client, value)
		}, createParent)
		if err != nil {
			return err
		}
		input.ParentIssueID = parentID
	}

	// 添付ファイルのアップロード
	if len(createAttachFiles) > 0 {
		attachmentIDs, err := cmdutil.UploadFiles(ctx, client, createAttachFiles)
		if err != nil {
			return err
		}
		input.AttachmentIDs = attachmentIDs
	}

	// 作成
	profile := cfg.CurrentProfile()
	if profile.Output != "json" {
		fmt.Println("Creating issue...")
	}
	issue, err := client.CreateIssue(ctx, input)
	if err != nil {
		return fmt.Errorf("failed to create issue: %w", err)
	}

	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(issue, profile.JSONFields, profile.JQ, profile.Template)
	default:
		ui.Success("Created issue %s", issue.IssueKey.Value)
		url := fmt.Sprintf("https://%s/view/%s", profile.Space, issue.IssueKey.Value)
		fmt.Printf("URL: %s\n", ui.Cyan(url))
		return nil
	}
}

func validateNonInteractiveCreateFlags(state createPromptState, issueTypes []api.IssueType) error {
	var missing []string
	if state.Title == "" {
		missing = append(missing, "--title")
	}
	if state.Type == "" {
		missing = append(missing, "--type")
	}
	if strings.TrimSpace(state.Priority) == "" {
		missing = append(missing, "--priority")
	}
	if len(missing) == 0 {
		return nil
	}

	lines := []string{
		fmt.Sprintf("%s required when not running interactively", joinCreateFlags(missing)),
	}

	if slices.Contains(missing, "--title") {
		lines = append(lines, "", "Use --title <text> to set the issue title.")
	}
	if slices.Contains(missing, "--type") {
		lines = append(lines, "", "Use one of the following for --type:")
		if len(issueTypes) == 0 {
			lines = append(lines, "  --type <issue-type-id|issue-type-name>")
		} else {
			for _, issueType := range issueTypes {
				lines = append(lines, fmt.Sprintf("  --type %s # ID: %d", issueType.Name, issueType.ID))
			}
		}
	}
	if slices.Contains(missing, "--priority") {
		lines = append(lines, "",
			"Use one of the following for --priority:",
			"  --priority 2 # 高",
			"  --priority 3 # 中",
			"  --priority 4 # 低",
			"  Names are accepted too, e.g. --priority 中 or --priority high",
		)
	}

	lines = append(lines, "", "Run 'backlog issue create --help' for usage.")
	return errors.New(strings.Join(lines, "\n"))
}

// resolveParentIssueID resolves a --parent flag value (an issue key such as
// "PROJ-123" or a numeric issue ID) to a numeric issue ID using resolve,
// which is normally cmdutil.ResolveIssueIDs bound to a live API client.
// Taking the resolver as a function value keeps this logic unit-testable
// without a live client. An empty value resolves to 0 (no parent), which
// callers must treat as "field not set" — never emit parentIssueId=0.
func resolveParentIssueID(ctx context.Context, resolve func(ctx context.Context, value string) ([]int, error), value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	ids, err := resolve(ctx, value)
	if err != nil {
		return 0, fmt.Errorf("failed to resolve parent issue %q: %w", value, err)
	}
	if len(ids) == 0 {
		return 0, fmt.Errorf("failed to resolve parent issue %q", value)
	}
	return ids[0], nil
}

// resolveSingleFlagID resolves the value of a single-valued flag (flag is the
// flag name without dashes, e.g. "priority") to one numeric ID. Numeric input
// is used as-is without calling resolve; names go through resolve, which is
// normally a cmdutil.Resolve*IDs function bound to a live API client. An empty
// value (after trimming) returns 0 without calling resolve, and 0 means "flag
// not set" to callers.
func resolveSingleFlagID(ctx context.Context, resolve func(ctx context.Context, value string) ([]int, error), flag, value string) (int, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return 0, nil
	}
	if strings.Contains(v, ",") {
		return 0, fmt.Errorf("--%s accepts a single value, got %q", flag, v)
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return n, nil
	}
	ids, err := resolve(ctx, v)
	if err != nil {
		return 0, fmt.Errorf("failed to resolve --%s %q: %w", flag, v, err)
	}
	if len(ids) != 1 {
		return 0, fmt.Errorf("failed to resolve --%s %q", flag, v)
	}
	return ids[0], nil
}

func joinCreateFlags(flags []string) string {
	switch len(flags) {
	case 0:
		return ""
	case 1:
		return flags[0]
	case 2:
		return flags[0] + " and " + flags[1]
	default:
		return strings.Join(flags[:len(flags)-1], ", ") + ", and " + flags[len(flags)-1]
	}
}

func openEditor(initial string) (string, error) {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}

	// 一時ファイル作成
	tmpfile, err := os.CreateTemp("", "backlog-*.md")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmpfile.Name()) }()

	if initial != "" {
		_, _ = tmpfile.WriteString(initial)
	}
	_ = tmpfile.Close()

	// エディタ起動
	editorCmd := exec.Command(editor, tmpfile.Name())
	editorCmd.Stdin = os.Stdin
	editorCmd.Stdout = os.Stdout
	editorCmd.Stderr = os.Stderr

	if err := editorCmd.Run(); err != nil {
		return "", err
	}

	// 内容読み込み
	content, err := os.ReadFile(tmpfile.Name())
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(content)), nil
}
