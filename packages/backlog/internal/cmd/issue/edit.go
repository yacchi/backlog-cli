package issue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var editCmd = &cobra.Command{
	Use:   "edit <issue-key>",
	Short: "Edit an issue",
	Long: `Edit an existing issue.

Backlog issues can be nested up to three levels: parent -> child ->
grandchild ("孫課題"). Whether the third (grandchild) level is allowed
depends on the project's own settings: a project must have subtasking
enabled, and the grandchild level enabled on top of that. If grandchild
nesting is not enabled for the project, the Backlog API rejects giving a
parent to an issue whose own parent is already set (that combination
would create a grandchild). Use --parent to set or change an issue's
parent at any time (not only at creation, see 'backlog issue create
--parent'), and --remove-parent to detach it. --parent and --remove-parent
cannot be combined. This is different from 'backlog issue list --parent',
which FILTERS existing issues by their parent rather than setting one.

An @name in the description or comment text (--body, --body-file, --comment,
--append, --prepend, --patch replacement) that matches exactly one project member
is converted to a Backlog mention so that the member is notified. Use
--no-mention-convert to post the text unchanged.

Examples:
  # Update title and body
  backlog issue edit PROJ-123 --title "New title" --body "Updated description"

  # Read body from file
  backlog issue edit PROJ-123 --body-file description.md

  # Read body from stdin
  cat new-description.md | backlog issue edit PROJ-123 --body-file -

  # Assign to yourself
  backlog issue edit PROJ-123 --assignee @me

  # Change status and priority (ID or name)
  backlog issue edit PROJ-123 --status 2
  backlog issue edit PROJ-123 --status 完了 --priority 中

  # Patch description (search-and-replace via JSON)
  backlog issue edit PROJ-123 --patch '{"find":"old text","replace":"new text"}'
  backlog issue edit PROJ-123 --patch '[{"find":"A","replace":"A2"},{"find":"B","replace":"B2"}]'

  # Append/Prepend to description
  backlog issue edit PROJ-123 --append "Additional notes"
  backlog issue edit PROJ-123 --prepend "> Updated 2024-01-01"

  # Safe body replacement with conflict detection
  backlog issue edit PROJ-123 --body "New body" --safe

  # Preview the request without changing anything
  backlog issue edit PROJ-123 --status 完了 --dry-run

  # Move PROJ-123 under PROJ-1 (make it a child, or grandchild if PROJ-1 already has a parent)
  backlog issue edit PROJ-123 --parent PROJ-1

  # Detach PROJ-123 from its parent
  backlog issue edit PROJ-123 --remove-parent

  # Set the parent and read back the new parentIssueId
  backlog issue edit PROJ-123 --parent PROJ-1 --output json --jq .parentIssueId`,
	Args: cobra.ExactArgs(1),
	RunE: runEdit,
}

var (
	editTitle            string
	editBody             string
	editBodyFile         string
	editStatus           string
	editPriority         string
	editAssignee         string
	editDueDate          string
	editComment          string
	editMilestones       string
	editCategories       string
	editAddCategories    string
	editRemoveCategories string
	editRemoveMilestone  bool
	editAttachFiles      []string
	editSafe             bool
	editPatch            string
	editPatchFile        string
	editAppend           string
	editPrepend          string
	editParent           string
	editRemoveParent     bool
)

func init() {
	editCmd.Flags().StringVarP(&editTitle, "title", "t", "", "Set the new title (summary)")
	editCmd.Flags().StringVarP(&editBody, "body", "b", "", "Set the new body (description)")
	editCmd.Flags().StringVarP(&editBodyFile, "body-file", "F", "", "Read body text from file (use \"-\" to read from standard input)")
	editCmd.Flags().StringVar(&editStatus, "status", "", "Status ID or name (e.g. 2, 処理中, 完了)")
	editCmd.Flags().StringVar(&editPriority, "priority", "", "Priority ID or name (e.g. 3, 中, high)")
	editCmd.Flags().StringVarP(&editAssignee, "assignee", "a", "", "Assignee (user ID, userId, display name, or @me)")
	editCmd.Flags().StringVar(&editDueDate, "due", "", "Due date (YYYY-MM-DD)")
	editCmd.Flags().StringVarP(&editComment, "comment", "c", "", "Comment to add")
	editCmd.Flags().StringVarP(&editMilestones, "milestone", "m", "", "Milestone IDs or names (comma-separated)")
	editCmd.Flags().StringVar(&editCategories, "category", "", "Category IDs or names (comma-separated)")
	editCmd.Flags().StringVar(&editAddCategories, "add-category", "", "Add categories by name (comma-separated)")
	editCmd.Flags().StringVar(&editRemoveCategories, "remove-category", "", "Remove categories by name (comma-separated)")
	editCmd.Flags().BoolVar(&editRemoveMilestone, "remove-milestone", false, "Remove milestone from the issue")
	editCmd.Flags().StringArrayVar(&editAttachFiles, "attach", nil, "Attach local file(s) by path (can be specified multiple times)")
	editCmd.Flags().BoolVar(&editSafe, "safe", false, "Use conflict detection with three-way merge for body replacement")
	editCmd.Flags().StringVar(&editPatch, "patch", "", "Search-and-replace as JSON: {\"find\":\"...\",\"replace\":\"...\"} or array")
	editCmd.Flags().StringVar(&editPatchFile, "patch-file", "", "Read patch JSON from file (use \"-\" for stdin)")
	editCmd.Flags().StringVar(&editAppend, "append", "", "Text to append to description")
	editCmd.Flags().StringVar(&editPrepend, "prepend", "", "Text to prepend to description")
	editCmd.Flags().StringVar(&editParent, "parent", "", "Parent issue ID or key (e.g. PROJ-123 or 12345) to set as this issue's parent")
	editCmd.Flags().BoolVar(&editRemoveParent, "remove-parent", false, "Remove this issue's parent (cannot be combined with --parent)")
	addNoMentionConvertFlag(editCmd)
	cmdutil.AddDryRunFlag(editCmd)
}

// validateEditParentFlags rejects the mutually exclusive --parent /
// --remove-parent combination before any API call, per the contract:
// "--parent and --remove-parent together is a usage error: fail before any
// API call with a message naming both flags."
func validateEditParentFlags() error {
	if editParent != "" && editRemoveParent {
		return fmt.Errorf("cannot use --parent and --remove-parent together")
	}
	return nil
}

// editIDLookups holds the API lookups used to turn --status/--priority values into IDs.
type editIDLookups struct {
	statusIDs      func(ctx context.Context, projectIDOrKey, value string) ([]int, error)
	priorityIDs    func(ctx context.Context, value string) ([]int, error)
	issueProjectID func(ctx context.Context, issueIDOrKey string) (int, error)
}

func newEditIDLookups(client *api.Client) editIDLookups {
	return editIDLookups{
		statusIDs: func(ctx context.Context, projectIDOrKey, value string) ([]int, error) {
			return cmdutil.ResolveStatusIDs(ctx, client, projectIDOrKey, value)
		},
		priorityIDs: func(ctx context.Context, value string) ([]int, error) {
			return cmdutil.ResolvePriorityIDs(ctx, client, value)
		},
		issueProjectID: func(ctx context.Context, issueIDOrKey string) (int, error) {
			issue, err := client.GetIssue(ctx, issueIDOrKey)
			if err != nil {
				return 0, fmt.Errorf("failed to get issue %s: %w", issueIDOrKey, err)
			}
			if !issue.ProjectId.IsSet() {
				return 0, fmt.Errorf("issue %s has no projectId", issueIDOrKey)
			}
			return issue.ProjectId.Value, nil
		},
	}
}

// resolveEditStatusPriority turns --status and --priority into IDs. Status
// names are looked up in projectKey (taken from the issue key when present);
// without a project, the issue's project is fetched to scope the lookup.
func resolveEditStatusPriority(ctx context.Context, lookups editIDLookups,
	issueKey, projectKey, status, priority string) (statusID, priorityID int, err error) {
	statusResolve := func(ctx context.Context, v string) ([]int, error) {
		pk := projectKey
		if pk == "" {
			id, err := lookups.issueProjectID(ctx, issueKey)
			if err != nil {
				return nil, err
			}
			pk = strconv.Itoa(id)
		}
		return lookups.statusIDs(ctx, pk, v)
	}

	statusID, err = resolveSingleFlagID(ctx, statusResolve, "status", status)
	if err != nil {
		return 0, 0, err
	}
	priorityID, err = resolveSingleFlagID(ctx, lookups.priorityIDs, "priority", priority)
	if err != nil {
		return 0, 0, err
	}
	return statusID, priorityID, nil
}

// hasEditNonDescriptionUpdates reports whether any flag other than the
// description patch flags requests an update to the issue.
func hasEditNonDescriptionUpdates(statusID, priorityID int) bool {
	return editTitle != "" || statusID > 0 || priorityID > 0 ||
		editDueDate != "" || editComment != "" || editAssignee != "" ||
		editMilestones != "" || editCategories != "" || editAddCategories != "" ||
		editRemoveCategories != "" || editRemoveMilestone || len(editAttachFiles) > 0 ||
		editParent != "" || editRemoveParent
}

// editDryRunNotes returns the notes for a dry-run of issue edit, in this order.
func editDryRunNotes(attachFiles []string, milestonesCleared, categoriesCleared bool) []string {
	var notes []string
	if len(attachFiles) > 0 {
		notes = append(notes, "attachments not uploaded: "+strings.Join(attachFiles, ", "))
	}
	if milestonesCleared {
		notes = append(notes, "--remove-milestone: milestoneId is an empty list (omitted from params)")
	}
	if categoriesCleared {
		notes = append(notes, "--remove-category: categoryId is an empty list (omitted from params)")
	}
	return notes
}

// editDryRunPlainRequest builds the request preview for a regular issue edit.
func editDryRunPlainRequest(key string, input *api.UpdateIssueInput, hasUpdate bool, notes []string) (cmdutil.DryRunRequest, error) {
	if !hasUpdate {
		return cmdutil.DryRunRequest{}, fmt.Errorf("no updates specified")
	}
	return cmdutil.DryRunRequest{
		DryRun: true,
		Method: "PATCH",
		Path:   "/api/v2/issues/" + key,
		Params: input,
		Notes:  notes,
	}, nil
}

// editDryRunPatchRequest builds the request preview for a description patch.
func editDryRunPatchRequest(ctx context.Context,
	getIssue func(ctx context.Context, issueIDOrKey string) (*backlog.Issue, error),
	key string, patchFn func(string) (string, error),
	other *api.UpdateIssueInput, notes []string) (cmdutil.DryRunRequest, error) {
	issue, err := getIssue(ctx, key)
	if err != nil {
		return cmdutil.DryRunRequest{}, fmt.Errorf("failed to update issue: failed to read issue: %w", err)
	}

	current := issue.Description.Value
	desc, err := patchFn(current)
	if err != nil {
		return cmdutil.DryRunRequest{}, fmt.Errorf("failed to update issue: %w", err)
	}

	params := &api.UpdateIssueInput{}
	if other != nil {
		otherCopy := *other
		params = &otherCopy
	}
	var allNotes []string
	if desc != current {
		params.Description = &desc
	} else {
		allNotes = append(allNotes, "description unchanged: the patch result equals the current description")
	}
	allNotes = append(allNotes, notes...)
	allNotes = append(allNotes,
		"the real run writes the description first with conflict detection (re-read and three-way merge)",
	)
	if other != nil {
		allNotes = append(allNotes, "the real run sends the other fields in a second PATCH after the description")
	}

	return cmdutil.DryRunRequest{
		DryRun: true,
		Method: "PATCH",
		Path:   "/api/v2/issues/" + key,
		Params: params,
		Notes:  allNotes,
	}, nil
}

func runEdit(c *cobra.Command, args []string) error {
	issueKey := args[0]

	if err := validateEditParentFlags(); err != nil {
		return err
	}

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	hasPatchFlags := editPatch != "" || editPatchFile != "" || editAppend != "" || editPrepend != ""

	// Description patch mode
	if hasPatchFlags || editSafe {
		return runEditWithPatch(c, args)
	}

	input := &api.UpdateIssueInput{}
	hasUpdate := false
	resolvedKey, projectKey := cmdutil.ResolveIssueKey(issueKey, cmdutil.GetCurrentProject(cfg))
	ctx := c.Context()

	if editTitle != "" {
		input.Summary = &editTitle
		hasUpdate = true
	}

	// body/body-file の処理
	if editBody != "" || editBodyFile != "" {
		body, err := cmdutil.ResolveBody(editBody, editBodyFile, false, nil, nil)
		if err != nil {
			return fmt.Errorf("failed to read body: %w", err)
		}
		body = convertMentions(c, client, projectKey, body)
		if body != "" {
			input.Description = &body
			hasUpdate = true
		}
	}

	statusID, priorityID, err := resolveEditStatusPriority(ctx, newEditIDLookups(client),
		resolvedKey, projectKey, editStatus, editPriority)
	if err != nil {
		return err
	}
	if statusID > 0 {
		input.StatusID = &statusID
		hasUpdate = true
	}
	if priorityID > 0 {
		input.PriorityID = &priorityID
		hasUpdate = true
	}
	if editDueDate != "" {
		input.DueDate = &editDueDate
		hasUpdate = true
	}
	if editComment != "" {
		comment := convertMentions(c, client, projectKey, editComment)
		input.Comment = &comment
		hasUpdate = true
	}

	// 担当者
	if editAssignee != "" {
		assigneeID, err := cmdutil.ResolveProjectAssigneeID(ctx, client, projectKey, editAssignee)
		if err != nil {
			return fmt.Errorf("failed to resolve assignee: %w", err)
		}
		input.AssigneeID = &assigneeID
		hasUpdate = true
	}

	// 親課題（孫課題を含む3階層の親子付け）
	if editRemoveParent {
		input.RemoveParent = true
		hasUpdate = true
	} else if editParent != "" {
		parentID, err := resolveParentIssueID(ctx, func(ctx context.Context, value string) ([]int, error) {
			return cmdutil.ResolveIssueIDs(ctx, client, value)
		}, editParent)
		if err != nil {
			return err
		}
		input.ParentIssueID = &parentID
		hasUpdate = true
	}

	// 差分操作が必要な場合は現在の課題情報を取得
	needsFetch := editAddCategories != "" || editRemoveCategories != "" || editRemoveMilestone
	var currentIssue *backlog.Issue
	if needsFetch {
		var err error
		currentIssue, err = client.GetIssue(ctx, resolvedKey)
		if err != nil {
			return fmt.Errorf("failed to get current issue: %w", err)
		}
	}

	// マイルストーン
	if editRemoveMilestone {
		// 空配列を設定してマイルストーンを解除
		input.MilestoneIDs = []int{}
		hasUpdate = true
	} else if editMilestones != "" {
		milestoneIDs, err := cmdutil.ResolveMilestoneIDs(ctx, client, projectKey, editMilestones)
		if err != nil {
			return fmt.Errorf("failed to resolve milestones: %w", err)
		}
		input.MilestoneIDs = milestoneIDs
		hasUpdate = true
	}

	// カテゴリ（完全置換）
	if editCategories != "" {
		categoryIDs, err := cmdutil.ResolveCategoryIDs(ctx, client, projectKey, editCategories)
		if err != nil {
			return fmt.Errorf("failed to resolve categories: %w", err)
		}
		input.CategoryIDs = categoryIDs
		hasUpdate = true
	}

	// カテゴリ追加（差分操作）
	if editAddCategories != "" {
		addIDs, err := cmdutil.ResolveCategoryIDs(ctx, client, projectKey, editAddCategories)
		if err != nil {
			return fmt.Errorf("failed to resolve categories to add: %w", err)
		}
		// 現在のカテゴリIDを取得
		currentIDs := make(map[int]bool)
		for _, cat := range currentIssue.Category {
			if cat.ID.IsSet() {
				currentIDs[cat.ID.Value] = true
			}
		}
		// 追加するIDをマージ
		for _, id := range addIDs {
			currentIDs[id] = true
		}
		// mapをsliceに変換
		result := make([]int, 0, len(currentIDs))
		for id := range currentIDs {
			result = append(result, id)
		}
		input.CategoryIDs = result
		hasUpdate = true
	}

	// カテゴリ削除（差分操作）
	if editRemoveCategories != "" {
		removeIDs, err := cmdutil.ResolveCategoryIDs(ctx, client, projectKey, editRemoveCategories)
		if err != nil {
			return fmt.Errorf("failed to resolve categories to remove: %w", err)
		}
		// 削除するIDをset化
		removeSet := make(map[int]bool)
		for _, id := range removeIDs {
			removeSet[id] = true
		}
		// 現在のカテゴリから削除対象を除外
		var result []int
		for _, cat := range currentIssue.Category {
			if cat.ID.IsSet() && !removeSet[cat.ID.Value] {
				result = append(result, cat.ID.Value)
			}
		}
		input.CategoryIDs = result
		hasUpdate = true
	}

	// 添付ファイルのアップロード
	if len(editAttachFiles) > 0 {
		if cmdutil.IsDryRun(c) {
			hasUpdate = true
		} else {
			attachmentIDs, err := cmdutil.UploadFiles(ctx, client, editAttachFiles)
			if err != nil {
				return err
			}
			input.AttachmentIDs = attachmentIDs
			hasUpdate = true
		}
	}

	if cmdutil.IsDryRun(c) {
		notes := editDryRunNotes(editAttachFiles, editRemoveMilestone,
			editRemoveCategories != "" && len(input.CategoryIDs) == 0)
		req, err := editDryRunPlainRequest(issueKey, input, hasUpdate, notes)
		if err != nil {
			return err
		}
		return cmdutil.OutputDryRun(os.Stdout, req)
	}

	if !hasUpdate {
		return fmt.Errorf("no updates specified")
	}

	issue, err := client.UpdateIssue(ctx, issueKey, input)
	if err != nil {
		return fmt.Errorf("failed to update issue: %w", err)
	}

	return printIssueEditResult(cfg, issue, false)
}

func editBuildPatchOtherInput(c *cobra.Command, client *api.Client, projectKey string, statusID, priorityID int, upload bool) (*api.UpdateIssueInput, error) {
	ctx := c.Context()
	input := &api.UpdateIssueInput{}

	if editTitle != "" {
		input.Summary = &editTitle
	}
	if statusID > 0 {
		input.StatusID = &statusID
	}
	if priorityID > 0 {
		input.PriorityID = &priorityID
	}
	if editDueDate != "" {
		input.DueDate = &editDueDate
	}
	if editComment != "" {
		comment := convertMentions(c, client, projectKey, editComment)
		input.Comment = &comment
	}
	if editAssignee != "" {
		assigneeID, err := cmdutil.ResolveProjectAssigneeID(ctx, client, projectKey, editAssignee)
		if err != nil {
			return nil, fmt.Errorf("description patched but failed to resolve assignee: %w", err)
		}
		input.AssigneeID = &assigneeID
	}
	if editRemoveMilestone {
		input.MilestoneIDs = []int{}
	} else if editMilestones != "" {
		milestoneIDs, err := cmdutil.ResolveMilestoneIDs(ctx, client, projectKey, editMilestones)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve milestones: %w", err)
		}
		input.MilestoneIDs = milestoneIDs
	}
	if editCategories != "" {
		categoryIDs, err := cmdutil.ResolveCategoryIDs(ctx, client, projectKey, editCategories)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve categories: %w", err)
		}
		input.CategoryIDs = categoryIDs
	}
	if upload && len(editAttachFiles) > 0 {
		attachmentIDs, err := cmdutil.UploadFiles(ctx, client, editAttachFiles)
		if err != nil {
			return nil, err
		}
		input.AttachmentIDs = attachmentIDs
	}
	if editRemoveParent {
		input.RemoveParent = true
	} else if editParent != "" {
		parentID, err := resolveParentIssueID(ctx, func(ctx context.Context, value string) ([]int, error) {
			return cmdutil.ResolveIssueIDs(ctx, client, value)
		}, editParent)
		if err != nil {
			return nil, err
		}
		input.ParentIssueID = &parentID
	}

	return input, nil
}

func runEditWithPatch(c *cobra.Command, args []string) error {
	issueKey := args[0]

	if err := validateEditParentFlags(); err != nil {
		return err
	}

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	resolvedKey, projectKey := cmdutil.ResolveIssueKey(issueKey, cmdutil.GetCurrentProject(cfg))
	ctx := c.Context()

	// Resolve status/priority before the description is patched, so an
	// unresolvable name fails without a partial update.
	statusID, priorityID, err := resolveEditStatusPriority(ctx, newEditIDLookups(client),
		resolvedKey, projectKey, editStatus, editPriority)
	if err != nil {
		return err
	}

	// Parse patch ops
	var patchOps []api.PatchOp
	if editPatch != "" || editPatchFile != "" {
		patchJSON, err := cmdutil.ResolveBody(editPatch, editPatchFile, false, nil, nil)
		if err != nil {
			return fmt.Errorf("failed to read patch: %w", err)
		}
		patchOps, err = cmdutil.ParsePatchOps(patchJSON)
		if err != nil {
			return err
		}
	}
	for i := range patchOps {
		patchOps[i].Replace = convertMentions(c, client, projectKey, patchOps[i].Replace)
	}

	// Safe full replacement content
	var fullReplace string
	if editSafe && (editBody != "" || editBodyFile != "") {
		body, err := cmdutil.ResolveBody(editBody, editBodyFile, false, nil, nil)
		if err != nil {
			return fmt.Errorf("failed to read body: %w", err)
		}
		fullReplace = convertMentions(c, client, projectKey, body)
	}

	prependText := convertMentions(c, client, projectKey, editPrepend)
	appendText := convertMentions(c, client, projectKey, editAppend)

	patchFn, err := cmdutil.BuildPatchFn(patchOps, prependText, appendText, fullReplace)
	if err != nil {
		return err
	}

	if cmdutil.IsDryRun(c) {
		var other *api.UpdateIssueInput
		if hasEditNonDescriptionUpdates(statusID, priorityID) {
			other, err = editBuildPatchOtherInput(c, client, projectKey, statusID, priorityID, false)
			if err != nil {
				return err
			}
		}
		req, err := editDryRunPatchRequest(ctx, client.GetIssue, resolvedKey, patchFn, other,
			editDryRunNotes(editAttachFiles, editRemoveMilestone && other != nil, false))
		if err != nil {
			return err
		}
		return cmdutil.OutputDryRun(os.Stdout, req)
	}

	issue, merged, err := client.SafeUpdateIssueDescription(ctx, resolvedKey, patchFn)
	if err != nil {
		var conflictErr *api.ConflictError
		if errors.As(err, &conflictErr) {
			fmt.Fprintf(os.Stderr, "%s %s\n", ui.Red("✗"), conflictErr.Error())
			fmt.Fprintf(os.Stderr, "  Hint: resolve the conflict manually, or use --body without --safe to force overwrite.\n")
			return err
		}
		return fmt.Errorf("failed to update issue: %w", err)
	}

	// Apply non-description updates if any
	if hasEditNonDescriptionUpdates(statusID, priorityID) {
		input, err := editBuildPatchOtherInput(c, client, projectKey, statusID, priorityID, true)
		if err != nil {
			return err
		}

		issue, err = client.UpdateIssue(ctx, resolvedKey, input)
		if err != nil {
			return fmt.Errorf("description patched but failed to update other fields: %w", err)
		}
	}

	return printIssueEditResult(cfg, issue, merged)
}

func printIssueEditResult(cfg *config.Store, issue *backlog.Issue, merged bool) error {
	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(issue, profile.JSONFields, profile.JQ, profile.Template)
	default:
		if merged {
			ui.Success("Updated %s (auto-merged)", issue.IssueKey.Value)
		} else {
			ui.Success("Updated %s", issue.IssueKey.Value)
		}
		url := fmt.Sprintf("https://%s/view/%s", profile.Space, issue.IssueKey.Value)
		fmt.Printf("URL: %s\n", ui.Cyan(url))
		return nil
	}
}
