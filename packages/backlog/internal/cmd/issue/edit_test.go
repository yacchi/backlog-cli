package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

// TestValidateEditParentFlags_AllowsNeither is the common case: no parent
// flag at all.
func TestValidateEditParentFlags_AllowsNeither(t *testing.T) {
	editParent = ""
	editRemoveParent = false
	defer func() {
		editParent = ""
		editRemoveParent = false
	}()

	if err := validateEditParentFlags(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestValidateEditParentFlags_AllowsParentAlone verifies --parent alone is fine.
func TestValidateEditParentFlags_AllowsParentAlone(t *testing.T) {
	editParent = "PROJ-1"
	editRemoveParent = false
	defer func() {
		editParent = ""
		editRemoveParent = false
	}()

	if err := validateEditParentFlags(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestValidateEditParentFlags_AllowsRemoveParentAlone verifies --remove-parent
// alone is fine.
func TestValidateEditParentFlags_AllowsRemoveParentAlone(t *testing.T) {
	editParent = ""
	editRemoveParent = true
	defer func() {
		editParent = ""
		editRemoveParent = false
	}()

	if err := validateEditParentFlags(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestValidateEditParentFlags_RejectsBoth is an adversarial test derived from
// T3's contract requirement: "--parent and --remove-parent together is a
// usage error: fail before any API call with a message naming both flags."
func TestValidateEditParentFlags_RejectsBoth(t *testing.T) {
	editParent = "PROJ-1"
	editRemoveParent = true
	defer func() {
		editParent = ""
		editRemoveParent = false
	}()

	err := validateEditParentFlags()
	if err == nil {
		t.Fatal("expected error when --parent and --remove-parent are combined")
	}
	if !strings.Contains(err.Error(), "--parent") || !strings.Contains(err.Error(), "--remove-parent") {
		t.Fatalf("error %q must name both --parent and --remove-parent", err.Error())
	}
}

// TestEditFlags_AcceptsStatusAndPriorityNames reproduces the logged failure:
// `issue edit --status 完了 --priority 中` failed with a strconv.ParseInt error
// because both flags were integer-typed.
func TestEditFlags_AcceptsStatusAndPriorityNames(t *testing.T) {
	defer func() {
		editStatus = ""
		editPriority = ""
	}()

	if err := editCmd.Flags().Parse([]string{"--status", "完了", "--priority", "中"}); err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if editStatus != "完了" {
		t.Errorf("editStatus = %q, want %q", editStatus, "完了")
	}
	if editPriority != "中" {
		t.Errorf("editPriority = %q, want %q", editPriority, "中")
	}
}

// fakeEditLookups records the arguments of each lookup call.
type fakeEditLookups struct {
	statusProjects []string
	statusValues   []string
	priorityValues []string
	issueKeys      []string
	statusResult   []int
	priorityResult []int
	issueProjectID int
	issueErr       error
}

func (f *fakeEditLookups) lookups() editIDLookups {
	return editIDLookups{
		statusIDs: func(_ context.Context, projectIDOrKey, value string) ([]int, error) {
			f.statusProjects = append(f.statusProjects, projectIDOrKey)
			f.statusValues = append(f.statusValues, value)
			return f.statusResult, nil
		},
		priorityIDs: func(_ context.Context, value string) ([]int, error) {
			f.priorityValues = append(f.priorityValues, value)
			return f.priorityResult, nil
		},
		issueProjectID: func(_ context.Context, issueIDOrKey string) (int, error) {
			f.issueKeys = append(f.issueKeys, issueIDOrKey)
			return f.issueProjectID, f.issueErr
		},
	}
}

// TestResolveEditStatusPriority_NamesUseIssueKeyProject checks that names for
// PROJ-123 resolve against PROJ, and that the issue lookup is skipped.
func TestResolveEditStatusPriority_NamesUseIssueKeyProject(t *testing.T) {
	f := &fakeEditLookups{statusResult: []int{4}, priorityResult: []int{3}}

	statusID, priorityID, err := resolveEditStatusPriority(context.Background(), f.lookups(),
		"PROJ-123", "PROJ", "完了", "中")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if statusID != 4 || priorityID != 3 {
		t.Fatalf("got (%d, %d), want (4, 3)", statusID, priorityID)
	}
	if len(f.statusProjects) != 1 || f.statusProjects[0] != "PROJ" || f.statusValues[0] != "完了" {
		t.Errorf("statusIDs called with project=%v value=%v, want PROJ / 完了", f.statusProjects, f.statusValues)
	}
	if len(f.issueKeys) != 0 {
		t.Errorf("issueProjectID should not be called, got %v", f.issueKeys)
	}
}

// TestResolveEditStatusPriority_IssueKeyProjectWinsOverConfig checks that the
// project from the issue key (PROJ) is used even when another project (OTHER)
// is configured.
func TestResolveEditStatusPriority_IssueKeyProjectWinsOverConfig(t *testing.T) {
	_, projectKey := cmdutil.ResolveIssueKey("PROJ-123", "OTHER")
	f := &fakeEditLookups{statusResult: []int{4}}

	if _, _, err := resolveEditStatusPriority(context.Background(), f.lookups(),
		"PROJ-123", projectKey, "完了", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(f.statusProjects) != 1 || f.statusProjects[0] != "PROJ" {
		t.Errorf("statusIDs project = %v, want [PROJ]", f.statusProjects)
	}
}

// TestResolveEditStatusPriority_NumericStatusMakesNoLookup checks that a
// numeric --status with a bare numeric key and no project needs no API call.
func TestResolveEditStatusPriority_NumericStatusMakesNoLookup(t *testing.T) {
	f := &fakeEditLookups{}

	statusID, _, err := resolveEditStatusPriority(context.Background(), f.lookups(),
		"123", "", "2", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if statusID != 2 {
		t.Fatalf("statusID = %d, want 2", statusID)
	}
	if len(f.statusProjects) != 0 || len(f.issueKeys) != 0 {
		t.Errorf("unexpected lookups: statusIDs=%v issueProjectID=%v", f.statusProjects, f.issueKeys)
	}
}

// TestResolveEditStatusPriority_BareKeyFetchesProject checks that a name with
// a bare numeric key and no project scopes the status lookup to the issue's
// project ID.
func TestResolveEditStatusPriority_BareKeyFetchesProject(t *testing.T) {
	f := &fakeEditLookups{issueProjectID: 77, statusResult: []int{5}}

	statusID, _, err := resolveEditStatusPriority(context.Background(), f.lookups(),
		"123", "", "完了", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if statusID != 5 {
		t.Fatalf("statusID = %d, want 5", statusID)
	}
	if len(f.issueKeys) != 1 || f.issueKeys[0] != "123" {
		t.Errorf("issueProjectID called with %v, want [123]", f.issueKeys)
	}
	if len(f.statusProjects) != 1 || f.statusProjects[0] != "77" {
		t.Errorf("statusIDs project = %v, want [77]", f.statusProjects)
	}
}

// TestResolveEditStatusPriority_IssueLookupErrorIsWrapped checks that a failed
// issue lookup surfaces with --status context and keeps the original error.
func TestResolveEditStatusPriority_IssueLookupErrorIsWrapped(t *testing.T) {
	sentinel := errors.New("issue not found")
	f := &fakeEditLookups{issueErr: sentinel}

	statusID, priorityID, err := resolveEditStatusPriority(context.Background(), f.lookups(),
		"123", "", "完了", "")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("error %v does not wrap sentinel", err)
	}
	if !strings.Contains(err.Error(), "--status") {
		t.Errorf("error %q must name --status", err.Error())
	}
	if statusID != 0 || priorityID != 0 {
		t.Errorf("got (%d, %d), want (0, 0) on error", statusID, priorityID)
	}
}

// TestHasEditNonDescriptionUpdates_StatusOrPriorityOnly checks that a status-
// or priority-only update counts as an update in patch mode.
func TestHasEditNonDescriptionUpdates_StatusOrPriorityOnly(t *testing.T) {
	defer func() {
		editTitle = ""
		editDueDate = ""
		editComment = ""
		editAssignee = ""
		editMilestones = ""
		editCategories = ""
		editAddCategories = ""
		editRemoveCategories = ""
		editRemoveMilestone = false
		editAttachFiles = nil
		editParent = ""
		editRemoveParent = false
	}()

	if !hasEditNonDescriptionUpdates(2, 0) {
		t.Error("status-only update should count as a non-description update")
	}
	if !hasEditNonDescriptionUpdates(0, 3) {
		t.Error("priority-only update should count as a non-description update")
	}
	if hasEditNonDescriptionUpdates(0, 0) {
		t.Error("no updates should not count as a non-description update")
	}
}

func TestEditDryRunPlainRequest(t *testing.T) {
	input := &api.UpdateIssueInput{}
	if _, err := editDryRunPlainRequest("PROJ-1", input, false, nil); err == nil || err.Error() != "no updates specified" {
		t.Fatalf("expected no-updates error, got %v", err)
	}

	req, err := editDryRunPlainRequest("123", input, true, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "PATCH" || req.Path != "/api/v2/issues/123" {
		t.Fatalf("request = %#v, want PATCH /api/v2/issues/123", req)
	}
	if req.Params != input {
		t.Fatal("plain dry-run request did not retain the input pointer")
	}
}

func TestEditDryRunNotes(t *testing.T) {
	notes := editDryRunNotes([]string{"a.png", "b.txt"}, true, true)
	want := []string{
		"attachments not uploaded: a.png, b.txt",
		"--remove-milestone: milestoneId is an empty list (omitted from params)",
		"--remove-category: categoryId is an empty list (omitted from params)",
	}
	if strings.Join(notes, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notes = %#v, want %#v", notes, want)
	}
	if editDryRunNotes(nil, false, false) != nil {
		t.Fatal("expected nil notes when no dry-run caveat applies")
	}
}

func TestEditDryRunPatchRequest(t *testing.T) {
	ctx := context.Background()
	issue := &backlog.Issue{Description: backlog.NewOptString("old text")}
	calledKey := ""
	getIssue := func(_ context.Context, key string) (*backlog.Issue, error) {
		calledKey = key
		return issue, nil
	}

	badPatch, err := cmdutil.BuildPatchFn([]api.PatchOp{{Find: "nope", Replace: "y"}}, "", "", "")
	if err != nil {
		t.Fatalf("unexpected patch construction error: %v", err)
	}
	_, err = editDryRunPatchRequest(ctx, getIssue, "PROJ-1", badPatch, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "failed to update issue: patch target not found") {
		t.Fatalf("expected wrapped patch-target error, got %v", err)
	}

	replacePatch, err := cmdutil.BuildPatchFn([]api.PatchOp{{Find: "old", Replace: "new"}}, "", "", "")
	if err != nil {
		t.Fatalf("unexpected patch construction error: %v", err)
	}
	summary := "new summary"
	other := &api.UpdateIssueInput{Summary: &summary}
	req, err := editDryRunPatchRequest(ctx, getIssue, "PROJ-9", replacePatch, other, []string{"passed note"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	params, ok := req.Params.(*api.UpdateIssueInput)
	if !ok {
		t.Fatalf("params type = %T, want *api.UpdateIssueInput", req.Params)
	}
	if params.Description == nil || *params.Description != "new text" {
		t.Fatalf("description = %#v, want new text", params.Description)
	}
	if params.Summary == nil || *params.Summary != summary {
		t.Fatalf("summary = %#v, want %q", params.Summary, summary)
	}
	if other.Description != nil {
		t.Fatal("dry-run patch mutated the other input")
	}
	if calledKey != "PROJ-9" {
		t.Fatalf("getIssue key = %q, want PROJ-9", calledKey)
	}
	if len(req.Notes) != 3 || req.Notes[0] != "passed note" {
		t.Fatalf("notes = %#v, want passed note followed by real-run notes", req.Notes)
	}

	identityPatch, err := cmdutil.BuildPatchFn([]api.PatchOp{{Find: "old", Replace: "old"}}, "", "", "")
	if err != nil {
		t.Fatalf("unexpected patch construction error: %v", err)
	}
	req, err = editDryRunPatchRequest(ctx, getIssue, "PROJ-1", identityPatch, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	params = req.Params.(*api.UpdateIssueInput)
	if params.Description != nil {
		t.Fatal("unchanged patch should omit description")
	}
	if len(req.Notes) == 0 || req.Notes[0] != "description unchanged: the patch result equals the current description" {
		t.Fatalf("notes = %#v, want unchanged note first", req.Notes)
	}

	sentinel := errors.New("read failed")
	_, err = editDryRunPatchRequest(ctx, func(context.Context, string) (*backlog.Issue, error) {
		return nil, sentinel
	}, "PROJ-1", identityPatch, nil, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "failed to update issue: failed to read issue: ") {
		t.Fatalf("expected wrapped read error, got %v", err)
	}
}
