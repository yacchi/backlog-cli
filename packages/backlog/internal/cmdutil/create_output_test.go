package cmdutil

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	backlog "github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

func createOutputIssue() *backlog.Issue {
	return &backlog.Issue{
		IssueKey: backlog.NewOptString("QQA-3397"),
		ID:       backlog.NewOptInt(123),
	}
}

func TestExplicitJSONRequested(t *testing.T) {
	tests := []struct {
		name    string
		mode    string
		profile *config.ResolvedProfile
		want    bool
	}{
		{name: "nil outside MCP", mode: "", want: false},
		{name: "empty outside MCP", mode: "", profile: &config.ResolvedProfile{}, want: false},
		{name: "output JSON outside MCP", mode: "", profile: &config.ResolvedProfile{Output: "json"}, want: true},
		{name: "jq outside MCP", mode: "", profile: &config.ResolvedProfile{JQ: "."}, want: false},
		{name: "nil in MCP", mode: "1", want: false},
		{name: "output JSON in MCP", mode: "1", profile: &config.ResolvedProfile{Output: "json"}, want: true},
		{name: "jq in MCP", mode: "1", profile: &config.ResolvedProfile{JQ: "."}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BACKLOG_MCP_MODE", tt.mode)
			if got := ExplicitJSONRequested(tt.profile); got != tt.want {
				t.Fatalf("ExplicitJSONRequested() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCreateOutputUsesTextOutput(t *testing.T) {
	tests := []struct {
		name    string
		mode    string
		profile *config.ResolvedProfile
		want    bool
	}{
		{name: "nil outside MCP", mode: "", want: true},
		{name: "jq outside MCP", mode: "", profile: &config.ResolvedProfile{JQ: "."}, want: true},
		{name: "JSON outside MCP", mode: "", profile: &config.ResolvedProfile{Output: "json"}, want: false},
		{name: "nil in MCP", mode: "1", want: false},
		{name: "JSON in MCP", mode: "1", profile: &config.ResolvedProfile{Output: "json"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BACKLOG_MCP_MODE", tt.mode)
			if got := UsesTextOutput(tt.profile); got != tt.want {
				t.Fatalf("UsesTextOutput() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCreateOutput(t *testing.T) {
	full := createOutputIssue()
	minimal := NewIssueCreated("example.backlog.jp", full, true)
	line := `{"issueKey":"QQA-3397","id":123,"url":"https://example.backlog.jp/view/QQA-3397","created":true}` + "\n"

	tests := []struct {
		name       string
		mode       string
		profile    *config.ResolvedProfile
		want       string
		wantText   bool
		wantFields map[string]any
	}{
		{name: "text outside MCP nil profile", mode: "", wantText: true},
		{name: "text outside MCP jq alone", mode: "", profile: &config.ResolvedProfile{JQ: ".issueKey"}, wantText: true},
		{name: "full JSON outside MCP", mode: "", profile: &config.ResolvedProfile{Output: "json"}, want: "pretty"},
		{name: "minimal JSON in MCP", mode: "1", want: line},
		{name: "minimal ignores fields and template in MCP", mode: "1", profile: &config.ResolvedProfile{JSONFields: "id", Template: "{{.id}}"}, want: line},
		{name: "jq full object in MCP", mode: "1", profile: &config.ResolvedProfile{JQ: ".issueKey"}, want: "QQA-3397\n"},
		{name: "explicit fields in MCP", mode: "1", profile: &config.ResolvedProfile{Output: "json", JSONFields: "issueKey"}, wantFields: map[string]any{"issueKey": "QQA-3397"}},
		{name: "explicit template in MCP", mode: "1", profile: &config.ResolvedProfile{Output: "json", Template: "{{.issueKey}}"}, want: "QQA-3397\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BACKLOG_MCP_MODE", tt.mode)
			textCalled := false
			var buf bytes.Buffer
			err := OutputCreate(&buf, tt.profile, CreateOutput{
				Full:    full,
				Minimal: minimal,
				Text: func() error {
					textCalled = true
					return nil
				},
			})
			if err != nil {
				t.Fatalf("OutputCreate() error = %v", err)
			}
			if textCalled != tt.wantText {
				t.Errorf("text called = %v, want %v", textCalled, tt.wantText)
			}
			if tt.want == "pretty" {
				if !strings.Contains(buf.String(), `"issueKey": "QQA-3397"`) {
					t.Errorf("output = %q, want pretty full issue JSON", buf.String())
				}
				return
			}
			if len(tt.wantFields) > 0 {
				var got map[string]any
				if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
					t.Fatalf("output is not JSON: %v", err)
				}
				if len(got) != len(tt.wantFields) || got["issueKey"] != tt.wantFields["issueKey"] {
					t.Errorf("JSON output = %#v, want %#v", got, tt.wantFields)
				}
				return
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCreateOutputNilText(t *testing.T) {
	t.Setenv("BACKLOG_MCP_MODE", "")
	var buf bytes.Buffer
	if err := OutputCreate(&buf, nil, CreateOutput{}); err != nil {
		t.Fatalf("OutputCreate() error = %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("output = %q, want empty", buf.String())
	}
}

func TestCreateOutputTextError(t *testing.T) {
	t.Setenv("BACKLOG_MCP_MODE", "")
	wantErr := errors.New("boom")
	var buf bytes.Buffer
	err := OutputCreate(&buf, nil, CreateOutput{Text: func() error { return wantErr }})
	if !errors.Is(err, wantErr) {
		t.Fatalf("OutputCreate() error = %v, want %v", err, wantErr)
	}
}

func TestNewIssueCreated(t *testing.T) {
	issue := createOutputIssue()
	for _, created := range []bool{true, false} {
		t.Run(map[bool]string{true: "created", false: "existing"}[created], func(t *testing.T) {
			got := NewIssueCreated("example.backlog.jp", issue, created)
			want := IssueCreated{
				IssueKey: "QQA-3397",
				ID:       123,
				URL:      "https://example.backlog.jp/view/QQA-3397",
				Created:  created,
			}
			if got != want {
				t.Errorf("NewIssueCreated() = %+v, want %+v", got, want)
			}
		})
	}
}
