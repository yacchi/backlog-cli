package project

import (
	"reflect"
	"testing"

	"github.com/spf13/pflag"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

func newProjectEditTestFlags(t *testing.T, args ...string) *pflag.FlagSet {
	t.Helper()
	fs := pflag.NewFlagSet("edit", pflag.ContinueOnError)
	addProjectEditFlags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parse %v: %v", args, err)
	}
	return fs
}

func projectEditTestBool(v bool) *bool { return &v }

func projectEditTestString(v string) *string { return &v }

func TestBuildProjectUpdateInput(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want api.UpdateProjectInput
	}{
		// 1 フラグ 1 フィールドの対応（他のフィールドは nil のまま）
		{"name", []string{"--name", "New name"}, api.UpdateProjectInput{Name: projectEditTestString("New name")}},
		{"key", []string{"--key", "NEWKEY"}, api.UpdateProjectInput{Key: projectEditTestString("NEWKEY")}},
		{"chart-enabled", []string{"--chart-enabled"}, api.UpdateProjectInput{ChartEnabled: projectEditTestBool(true)}},
		{"use-resolved-for-chart", []string{"--use-resolved-for-chart"}, api.UpdateProjectInput{UseResolvedForChart: projectEditTestBool(true)}},
		{"subtasking-enabled", []string{"--subtasking-enabled"}, api.UpdateProjectInput{SubtaskingEnabled: projectEditTestBool(true)}},
		{"grandchild-issue-enabled", []string{"--grandchild-issue-enabled"}, api.UpdateProjectInput{GrandchildIssueEnabled: projectEditTestBool(true)}},
		{"project-leader-can-edit-project-leader", []string{"--project-leader-can-edit-project-leader"}, api.UpdateProjectInput{ProjectLeaderCanEditProjectLeader: projectEditTestBool(true)}},
		{"use-wiki", []string{"--use-wiki"}, api.UpdateProjectInput{UseWiki: projectEditTestBool(true)}},
		{"use-document", []string{"--use-document"}, api.UpdateProjectInput{UseDocument: projectEditTestBool(true)}},
		{"use-file-sharing", []string{"--use-file-sharing"}, api.UpdateProjectInput{UseFileSharing: projectEditTestBool(true)}},
		{"use-wiki-tree-view", []string{"--use-wiki-tree-view"}, api.UpdateProjectInput{UseWikiTreeView: projectEditTestBool(true)}},
		{"use-subversion", []string{"--use-subversion"}, api.UpdateProjectInput{UseSubversion: projectEditTestBool(true)}},
		{"use-git", []string{"--use-git"}, api.UpdateProjectInput{UseGit: projectEditTestBool(true)}},
		{"use-original-image-size-at-wiki", []string{"--use-original-image-size-at-wiki"}, api.UpdateProjectInput{UseOriginalImageSizeAtWiki: projectEditTestBool(true)}},
		{"text-formatting-rule", []string{"--text-formatting-rule", "backlog"}, api.UpdateProjectInput{TextFormattingRule: projectEditTestString("backlog")}},
		{"archived", []string{"--archived"}, api.UpdateProjectInput{Archived: projectEditTestBool(true)}},
		{"use-dev-attributes", []string{"--use-dev-attributes"}, api.UpdateProjectInput{UseDevAttributes: projectEditTestBool(true)}},
		// 組み合わせ・false 指定
		{
			"subtasking and grandchild",
			[]string{"--subtasking-enabled", "--grandchild-issue-enabled"},
			api.UpdateProjectInput{SubtaskingEnabled: projectEditTestBool(true), GrandchildIssueEnabled: projectEditTestBool(true)},
		},
		{"explicit false is sent", []string{"--use-wiki=false"}, api.UpdateProjectInput{UseWiki: projectEditTestBool(false)}},
		{
			"name and markdown",
			[]string{"--name", "New name", "--text-formatting-rule", "markdown"},
			api.UpdateProjectInput{Name: projectEditTestString("New name"), TextFormattingRule: projectEditTestString("markdown")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildProjectUpdateInput(newProjectEditTestFlags(t, tt.args...))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(*got, tt.want) {
				t.Errorf("input = %+v, want %+v", *got, tt.want)
			}
		})
	}
}

func TestBuildProjectUpdateInputErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no flags", nil, "no changes specified. Use flags such as --name, --subtasking-enabled or --grandchild-issue-enabled (see --help)"},
		{"wrong case rule", []string{"--text-formatting-rule", "Markdown"}, `invalid --text-formatting-rule "Markdown" (allowed: backlog, markdown)`},
		{"empty rule", []string{"--text-formatting-rule", ""}, `invalid --text-formatting-rule "" (allowed: backlog, markdown)`},
		{"empty name", []string{"--name", ""}, "--name must not be empty"},
		{"empty key", []string{"--key="}, "--key must not be empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildProjectUpdateInput(newProjectEditTestFlags(t, tt.args...))
			if err == nil {
				t.Fatalf("expected error %q, got input %+v", tt.wantErr, got)
			}
			if err.Error() != tt.wantErr {
				t.Errorf("error = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}
