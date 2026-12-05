package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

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
