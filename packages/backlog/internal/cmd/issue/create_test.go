package issue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

func TestCreateCheckDedupeFlags(t *testing.T) {
	tests := []struct {
		name     string
		dedupeBy string
		keySet   bool
		key      string
		want     string
		wantErr  string
	}{
		{name: "unset"},
		{name: "trim key", dedupeBy: "none", keySet: true, key: " job-1 ", want: "job-1"},
		{name: "title", dedupeBy: "title"},
		{name: "invalid policy", dedupeBy: "Title", wantErr: `invalid --dedupe-by value "Title" (must be title or none)`},
		{name: "empty key", keySet: true, wantErr: "--idempotency-key must not be empty"},
		{name: "blank key", keySet: true, key: "  ", wantErr: "--idempotency-key must not be empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := createCheckDedupeFlags(tt.dedupeBy, tt.keySet, tt.key)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("result = %q, %v; want %q, nil", got, err, tt.want)
			}
		})
	}
}

func TestCreateSubmit(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	marker := cmdutil.IdempotencyMarker("job-1")
	boom := errors.New("boom")
	keyHit := backlog.Issue{
		ID: backlog.NewOptInt(11), IssueKey: backlog.NewOptString("QQA-1"),
		Description: backlog.NewOptString("Old\n\n" + marker),
	}
	retryHit := createExistingIssue(now)
	warning := "warning: the idempotency marker was not kept in the description of QQA-2; a retry with the same --idempotency-key will not find it\n"
	tests := []struct {
		name        string
		mcp         bool
		key         string
		dedupeBy    string
		output      string
		dryRun      bool
		attachments []string
		issues      []backlog.Issue
		lookupErr   error
		uploadErr   error
		createErr   error
		dropMarker  bool
		wantReason  string
		wantCalls   []string
		wantLists   int
		wantStderr  string
		wantErr     error
		wantErrText string
	}{
		{
			name: "MCP key hit does not upload or create", mcp: true, key: "job-1",
			attachments: []string{"a.txt"}, issues: []backlog.Issue{keyHit},
			wantReason: cmdutil.ReasonIdempotencyKey, wantLists: 1,
		},
		{
			name: "MCP recent retry does not upload or create", mcp: true,
			attachments: []string{"a.txt"}, issues: []backlog.Issue{retryHit},
			wantReason: cmdutil.ReasonRecentRetry, wantLists: 1,
		},
		{
			name: "CLI explicit JSON hit uses full issue pointer", key: "job-1", output: "json",
			issues: []backlog.Issue{keyHit}, wantReason: cmdutil.ReasonIdempotencyKey, wantLists: 1,
		},
		{
			name: "dry run with hit and attachments", dryRun: true, key: "job-1",
			attachments: []string{"a.txt", "b.png"}, issues: []backlog.Issue{keyHit},
			wantReason: cmdutil.ReasonIdempotencyKey, wantLists: 1,
		},
		{name: "dry run without hit or attachments", dryRun: true},
		{
			name: "MCP creates one result line after upload", mcp: true, attachments: []string{"a.txt"},
			wantCalls: []string{"upload", "create"}, wantLists: 1,
		},
		{
			name: "none disables default lookup", mcp: true, dedupeBy: "none",
			wantCalls: []string{"create"},
		},
		{
			name: "marker is appended before creation", mcp: true, key: "job-1",
			wantCalls: []string{"create"}, wantLists: 1,
		},
		{
			name: "missing returned marker warns", mcp: true, key: "job-1", dropMarker: true,
			wantCalls: []string{"create"}, wantLists: 1, wantStderr: warning,
		},
		{
			name: "lookup failure prevents mutation", mcp: true, lookupErr: boom,
			attachments: []string{"a.txt"}, wantErr: boom, wantErrText: "duplicate check failed: boom", wantLists: 1,
		},
		{
			name: "upload failure prevents create", mcp: true, dedupeBy: "none", uploadErr: boom,
			attachments: []string{"a.txt"}, wantCalls: []string{"upload"}, wantErr: boom, wantErrText: "boom",
		},
		{
			name: "create failure is wrapped", mcp: true, dedupeBy: "none", createErr: boom,
			wantCalls: []string{"create"}, wantErr: boom, wantErrText: "failed to create issue: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mode := ""
			if tt.mcp {
				mode = "1"
			}
			t.Setenv("BACKLOG_MCP_MODE", mode)
			profile := &config.ResolvedProfile{Space: "example.backlog.jp", Output: tt.output}
			input := &api.CreateIssueInput{
				ProjectID: 10, Summary: "Nightly report", IssueTypeID: 2,
				PriorityID: 3, Description: "Details",
			}
			var stdout, stderr bytes.Buffer
			var calls []string
			var sent *api.CreateIssueInput
			lists := 0
			deps := createDeps{
				Lookup: cmdutil.DuplicateLookup{
					ListIssues: func(ctx context.Context, opts *api.IssueListOptions) ([]backlog.Issue, error) {
						lists++
						if len(calls) != 0 {
							t.Fatalf("lookup occurred after mutation: %v", calls)
						}
						return tt.issues, tt.lookupErr
					},
					CurrentUserID: func(ctx context.Context) (int, error) { return 7, nil },
				},
				Upload: func(ctx context.Context, paths []string) ([]int, error) {
					calls = append(calls, "upload")
					if !reflect.DeepEqual(paths, tt.attachments) {
						t.Fatalf("upload paths = %v, want %v", paths, tt.attachments)
					}
					return []int{99}, tt.uploadErr
				},
				Create: func(ctx context.Context, in *api.CreateIssueInput) (*backlog.Issue, error) {
					calls = append(calls, "create")
					snapshot := *in
					sent = &snapshot
					description := in.Description
					if tt.dropMarker {
						description = "Details"
					}
					return &backlog.Issue{
						ID: backlog.NewOptInt(12), IssueKey: backlog.NewOptString("QQA-2"),
						Description: backlog.NewOptString(description),
					}, tt.createErr
				},
				Stdout: &stdout, Stderr: &stderr,
			}
			var err error
			stray := createCaptureStdout(t, func() {
				err = createSubmit(context.Background(), deps, profile, createRequest{
					Input: input, AttachFiles: tt.attachments, IdempotencyKey: tt.key,
					DedupeBy: tt.dedupeBy, DryRun: tt.dryRun, Now: now,
				})
			})
			if stray != "" {
				t.Fatalf("unexpected process stdout: %q", stray)
			}
			if !reflect.DeepEqual(calls, tt.wantCalls) || lists != tt.wantLists {
				t.Fatalf("calls = %v, lists = %d; want %v, %d", calls, lists, tt.wantCalls, tt.wantLists)
			}
			wantStderr := tt.wantStderr
			if tt.wantReason != "" && !tt.dryRun {
				wantStderr = "already exists: QQA-1, skipped (" + tt.wantReason + ")\n"
			}
			if stderr.String() != wantStderr {
				t.Fatalf("stderr = %q, want %q", stderr.String(), wantStderr)
			}
			wantDescription := "Details"
			if tt.key != "" {
				wantDescription += "\n\n" + marker
			}
			if sent != nil {
				if sent.Description != wantDescription {
					t.Fatalf("sent description = %q, want %q", sent.Description, wantDescription)
				}
				if len(tt.attachments) > 0 && !reflect.DeepEqual(sent.AttachmentIDs, []int{99}) {
					t.Fatalf("attachment IDs = %v, want [99]", sent.AttachmentIDs)
				}
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) || err.Error() != tt.wantErrText {
					t.Fatalf("error = %v, want wrapped %v and text %q", err, tt.wantErr, tt.wantErrText)
				}
				if stdout.Len() != 0 {
					t.Fatalf("stdout on error = %q", stdout.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("createSubmit: %v", err)
			}
			if tt.dryRun {
				got := createDecodeJSON(t, stdout.String())
				want := map[string]any{
					"dryRun": true, "method": "POST", "path": "/api/v2/issues",
					"params": map[string]any{
						"projectId": float64(10), "summary": "Nightly report", "issueTypeId": float64(2),
						"priorityId": float64(3), "description": wantDescription,
					},
				}
				var notes []any
				if tt.wantReason != "" {
					want["existing"] = map[string]any{
						"issueKey": "QQA-1", "id": float64(11),
						"url": "https://example.backlog.jp/view/QQA-1", "created": false,
					}
					notes = append(notes, "an existing issue matched ("+tt.wantReason+"); the real run would return it without creating")
				}
				if len(tt.attachments) > 0 {
					notes = append(notes, "attachments not uploaded: "+strings.Join(tt.attachments, ", "))
				}
				if len(notes) > 0 {
					want["notes"] = notes
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("preview = %#v, want %#v", got, want)
				}
				return
			}
			if tt.output == "json" {
				got := createDecodeJSON(t, stdout.String())
				if got["issueKey"] != "QQA-1" {
					t.Fatalf("full issue key = %v, want QQA-1", got["issueKey"])
				}
				if _, ok := got["created"]; ok {
					t.Fatalf("full issue contains minimal created flag: %v", got)
				}
				return
			}
			want := "{\"issueKey\":\"QQA-2\",\"id\":12,\"url\":\"https://example.backlog.jp/view/QQA-2\",\"created\":true}\n"
			if tt.wantReason != "" {
				want = "{\"issueKey\":\"QQA-1\",\"id\":11,\"url\":\"https://example.backlog.jp/view/QQA-1\",\"created\":false}\n"
			}
			if stdout.String() != want {
				t.Fatalf("stdout = %q, want %q", stdout.String(), want)
			}
		})
	}
}

func createExistingIssue(now time.Time) backlog.Issue {
	return backlog.Issue{
		ID: backlog.NewOptInt(11), IssueKey: backlog.NewOptString("QQA-1"),
		Summary:   backlog.NewOptString("Nightly report"),
		IssueType: backlog.NewOptIssueType(backlog.IssueType{ID: backlog.NewOptInt(2)}),
		Status:    backlog.NewOptStatus(backlog.Status{ID: backlog.NewOptInt(1)}),
		Created:   backlog.NewOptString(now.Add(-5 * time.Minute).Format(time.RFC3339)),
	}
}

func createDecodeJSON(t *testing.T, output string) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("decode output %q: %v", output, err)
	}
	return got
}

func createCaptureStdout(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	defer func() {
		os.Stdout = original
		_ = writer.Close()
		_ = reader.Close()
	}()
	result := make(chan string, 1)
	go func() {
		data, readErr := io.ReadAll(reader)
		if readErr != nil {
			result <- "stdout capture failed: " + readErr.Error()
			return
		}
		result <- string(data)
	}()
	fn()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdout = original
	return <-result
}

func TestValidateNonInteractiveCreateFlags(t *testing.T) {
	err := validateNonInteractiveCreateFlags(
		createPromptState{},
		[]api.IssueType{
			{ID: 1, Name: "Bug"},
			{ID: 2, Name: "Task"},
		},
	)
	if err == nil {
		t.Fatal("expected error")
	}

	msg := err.Error()
	for _, want := range []string{
		"--title, --type, and --priority required when not running interactively",
		"Use --title <text> to set the issue title.",
		"  --type Bug # ID: 1",
		"  --priority 3 # 中",
		"  Names are accepted too, e.g. --priority 中 or --priority high",
		"Run 'backlog issue create --help' for usage.",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error message missing %q:\n%s", want, msg)
		}
	}
}

func TestValidateNonInteractiveCreateFlags_AllowsExplicitInput(t *testing.T) {
	err := validateNonInteractiveCreateFlags(
		createPromptState{
			Title:    "title",
			Type:     "Bug",
			Priority: "3",
		},
		nil,
	)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
}

func TestValidateNonInteractiveCreateFlags_WhitespacePriorityIsMissing(t *testing.T) {
	err := validateNonInteractiveCreateFlags(
		createPromptState{
			Title:    "title",
			Type:     "Bug",
			Priority: "  ",
		},
		nil,
	)
	if err == nil {
		t.Fatal("expected error for whitespace-only --priority")
	}
	firstLine := strings.SplitN(err.Error(), "\n", 2)[0]
	if firstLine != "--priority required when not running interactively" {
		t.Fatalf("first line = %q, want the --priority missing error", firstLine)
	}
}

// TestCreatePriorityFlag_AcceptsName is a regression test for the logged
// failure `issue create --priority 中`, which the old IntVar flag rejected
// with a strconv.ParseInt error.
func TestCreatePriorityFlag_AcceptsName(t *testing.T) {
	flag := createCmd.Flags().Lookup("priority")
	if flag == nil {
		t.Fatal("--priority flag not registered")
	}
	t.Cleanup(func() {
		createPriority = ""
	})

	if err := flag.Value.Set("中"); err != nil {
		t.Fatalf("Set(\"中\") returned error: %v", err)
	}
	if createPriority != "中" {
		t.Fatalf("createPriority = %q, want %q", createPriority, "中")
	}
}

func TestResolveSingleFlagID(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name         string
		value        string
		resolveIDs   []int
		resolveErr   error
		wantID       int
		wantCalled   bool
		wantValueArg string
		wantErrText  string
		wantErrIs    error
	}{
		{
			name:   "unset is zero without resolving",
			value:  "",
			wantID: 0,
		},
		{
			name:   "whitespace only is zero without resolving",
			value:  "  ",
			wantID: 0,
		},
		{
			name:   "numeric value is used as-is without resolving",
			value:  "3",
			wantID: 3,
		},
		{
			name:   "surrounding whitespace is trimmed before numeric parse",
			value:  " 3 ",
			wantID: 3,
		},
		{
			name:         "name is resolved",
			value:        "中",
			resolveIDs:   []int{3},
			wantID:       3,
			wantCalled:   true,
			wantValueArg: "中",
		},
		{
			name:         "alias is resolved with the trimmed value",
			value:        " high ",
			resolveIDs:   []int{2},
			wantID:       2,
			wantCalled:   true,
			wantValueArg: "high",
		},
		{
			name:        "comma-separated value fails without resolving",
			value:       "高,低",
			wantErrText: `--priority accepts a single value, got "高,低"`,
		},
		{
			name:         "resolver error is wrapped with flag and value",
			value:        "urgent",
			resolveErr:   boom,
			wantCalled:   true,
			wantValueArg: "urgent",
			wantErrText:  `failed to resolve --priority "urgent": boom`,
			wantErrIs:    boom,
		},
		{
			name:         "resolver returning no IDs is an error",
			value:        "x",
			resolveIDs:   []int{},
			wantCalled:   true,
			wantValueArg: "x",
			wantErrText:  `failed to resolve --priority "x"`,
		},
		{
			name:         "resolver returning several IDs is an error",
			value:        "x",
			resolveIDs:   []int{2, 3},
			wantCalled:   true,
			wantValueArg: "x",
			wantErrText:  `failed to resolve --priority "x"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			gotValue := ""
			resolve := func(ctx context.Context, value string) ([]int, error) {
				called = true
				gotValue = value
				return tt.resolveIDs, tt.resolveErr
			}

			id, err := resolveSingleFlagID(context.Background(), resolve, "priority", tt.value)

			if called != tt.wantCalled {
				t.Fatalf("resolver called = %v, want %v", called, tt.wantCalled)
			}
			if tt.wantCalled && gotValue != tt.wantValueArg {
				t.Fatalf("resolver value = %q, want %q", gotValue, tt.wantValueArg)
			}
			if tt.wantErrText == "" && tt.wantErrIs == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if id != tt.wantID {
					t.Fatalf("id = %d, want %d", id, tt.wantID)
				}
				return
			}
			if err == nil {
				t.Fatal("expected error")
			}
			if tt.wantErrText != "" && err.Error() != tt.wantErrText {
				t.Fatalf("error = %q, want %q", err.Error(), tt.wantErrText)
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Fatalf("error %v does not wrap %v", err, tt.wantErrIs)
			}
			if id != 0 {
				t.Fatalf("id = %d, want 0 on error", id)
			}
		})
	}
}

func TestResolveParentIssueID_EmptyValueSendsNoParent(t *testing.T) {
	resolveCalled := false
	resolve := func(ctx context.Context, value string) ([]int, error) {
		resolveCalled = true
		return []int{999}, nil
	}

	id, err := resolveParentIssueID(context.Background(), resolve, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 0 {
		t.Fatalf("id = %d, want 0 (no parentIssueId field should be emitted)", id)
	}
	if resolveCalled {
		t.Fatal("resolver must not be called for an empty --parent value")
	}
}

func TestResolveParentIssueID_ResolvesKeyToNumericID(t *testing.T) {
	var gotValue string
	resolve := func(ctx context.Context, value string) ([]int, error) {
		gotValue = value
		return []int{42}, nil
	}

	id, err := resolveParentIssueID(context.Background(), resolve, "PROJ-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 42 {
		t.Fatalf("id = %d, want 42", id)
	}
	if gotValue != "PROJ-1" {
		t.Fatalf("resolver called with %q, want %q", gotValue, "PROJ-1")
	}
}

// TestResolveParentIssueID_ResolverErrorIsWrapped is an adversarial test derived
// from the repo preamble's coding rule "Wrap errors: fmt.Errorf(\"context: %w\",
// err)" and the contract's requirement that an unresolvable --parent value
// "exit with a clear error naming the value that could not be resolved". A
// resolver failure must propagate as a wrapped error the caller can unwrap
// with errors.Is, not be swallowed or replaced.
func TestResolveParentIssueID_ResolverErrorIsWrapped(t *testing.T) {
	sentinel := errors.New("boom")
	resolve := func(ctx context.Context, value string) ([]int, error) {
		return nil, sentinel
	}

	_, err := resolveParentIssueID(context.Background(), resolve, "PROJ-404")
	if err == nil {
		t.Fatal("expected error for a resolver failure")
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("error %v does not wrap the underlying resolver error", err)
	}
	if !strings.Contains(err.Error(), "PROJ-404") {
		t.Fatalf("error %q does not name the unresolvable value", err.Error())
	}
}

func TestResolveParentIssueID_UnresolvableValueErrors(t *testing.T) {
	resolve := func(ctx context.Context, value string) ([]int, error) {
		return nil, errors.New("issue not found")
	}

	id, err := resolveParentIssueID(context.Background(), resolve, "NOPE-999")
	if err == nil {
		t.Fatal("expected error for an unresolvable --parent value")
	}
	if id != 0 {
		t.Fatalf("id = %d, want 0 on error", id)
	}
	if !strings.Contains(err.Error(), "NOPE-999") {
		t.Fatalf("error %q does not name the unresolvable value", err.Error())
	}
}
