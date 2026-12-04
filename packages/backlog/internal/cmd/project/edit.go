package project

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var editCmd = &cobra.Command{
	Use:   "edit [<project-key>]",
	Short: "Edit project settings",
	Args:  cobra.MaximumNArgs(1),
	Long: `Edit the settings of a project.

Only the settings given as flags are changed; everything else is left as is.
If no project key is provided, the current project is used.

Boolean flags turn a setting on when given alone (--use-git) and take
--flag=false to turn it off (--use-wiki=false).

Notes:
  - Grandchild issues (--grandchild-issue-enabled) also need parent/child
    issues (--subtasking-enabled), and a Backlog plan that offers them.
  - Changing --key changes the project key used by .backlog.yaml and by
    other commands (issue keys become NEWKEY-123); update them accordingly.
  - The API requires project administrator rights.

Examples:
  backlog project edit PROJ --subtasking-enabled --grandchild-issue-enabled
  backlog project edit --use-wiki=false
  backlog project edit PROJ --name "New name" --text-formatting-rule markdown
  backlog project edit PROJ --archived -o json`,
	RunE: runEdit,
}

// projectEditFlag は project edit のフラグ 1 つと UpdateProjectInput のフィールドの対応。
// str / boolean のどちらか一方だけを設定する。
type projectEditFlag struct {
	name    string
	usage   string
	str     func(in *api.UpdateProjectInput) **string
	boolean func(in *api.UpdateProjectInput) **bool
}

// projectEditFlags はフラグ定義と入力フィールドの対応表（登録順 = ヘルプ表示順）。
var projectEditFlags = []projectEditFlag{
	{name: "name", usage: "Project name", str: func(in *api.UpdateProjectInput) **string { return &in.Name }},
	{name: "key", usage: "Project key", str: func(in *api.UpdateProjectInput) **string { return &in.Key }},
	{name: "chart-enabled", usage: "Use charts", boolean: func(in *api.UpdateProjectInput) **bool { return &in.ChartEnabled }},
	{name: "use-resolved-for-chart", usage: `Treat "Resolved" and later as completed in charts`, boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseResolvedForChart }},
	{name: "subtasking-enabled", usage: "Use parent/child issues", boolean: func(in *api.UpdateProjectInput) **bool { return &in.SubtaskingEnabled }},
	{name: "grandchild-issue-enabled", usage: "Use a third (grandchild) issue level; requires subtasking", boolean: func(in *api.UpdateProjectInput) **bool { return &in.GrandchildIssueEnabled }},
	{name: "project-leader-can-edit-project-leader", usage: "Let project admins assign other project admins", boolean: func(in *api.UpdateProjectInput) **bool { return &in.ProjectLeaderCanEditProjectLeader }},
	{name: "use-wiki", usage: "Use Wiki", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseWiki }},
	{name: "use-document", usage: "Use Documents", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseDocument }},
	{name: "use-file-sharing", usage: "Use shared files", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseFileSharing }},
	{name: "use-wiki-tree-view", usage: "Show the Wiki tree view", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseWikiTreeView }},
	{name: "use-subversion", usage: "Use Subversion", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseSubversion }},
	{name: "use-git", usage: "Use Git", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseGit }},
	{name: "use-original-image-size-at-wiki", usage: "Show Wiki images at original size", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseOriginalImageSizeAtWiki }},
	{name: "text-formatting-rule", usage: "Text formatting rule: backlog or markdown", str: func(in *api.UpdateProjectInput) **string { return &in.TextFormattingRule }},
	{name: "archived", usage: "Archive the project", boolean: func(in *api.UpdateProjectInput) **bool { return &in.Archived }},
	{name: "use-dev-attributes", usage: "Use development attributes", boolean: func(in *api.UpdateProjectInput) **bool { return &in.UseDevAttributes }},
}

func init() {
	addProjectEditFlags(editCmd.Flags())
}

// addProjectEditFlags は project edit のフラグを FlagSet に登録する。
func addProjectEditFlags(fs *pflag.FlagSet) {
	for _, f := range projectEditFlags {
		if f.str != nil {
			fs.String(f.name, "", f.usage)
		} else {
			fs.Bool(f.name, false, f.usage)
		}
	}
}

// buildProjectUpdateInput は明示的に指定されたフラグだけを UpdateProjectInput に詰めて検証する（I/O なし）。
func buildProjectUpdateInput(fs *pflag.FlagSet) (*api.UpdateProjectInput, error) {
	input := &api.UpdateProjectInput{}
	changed := false
	for _, f := range projectEditFlags {
		if !fs.Changed(f.name) {
			continue
		}
		changed = true
		if f.str != nil {
			v, err := fs.GetString(f.name)
			if err != nil {
				return nil, fmt.Errorf("failed to read --%s: %w", f.name, err)
			}
			*f.str(input) = &v
		} else {
			v, err := fs.GetBool(f.name)
			if err != nil {
				return nil, fmt.Errorf("failed to read --%s: %w", f.name, err)
			}
			*f.boolean(input) = &v
		}
	}

	if !changed {
		return nil, errors.New("no changes specified. Use flags such as --name, --subtasking-enabled or --grandchild-issue-enabled (see --help)")
	}
	if r := input.TextFormattingRule; r != nil && *r != "backlog" && *r != "markdown" {
		return nil, fmt.Errorf("invalid --text-formatting-rule %q (allowed: backlog, markdown)", *r)
	}
	if input.Name != nil && *input.Name == "" {
		return nil, errors.New("--name must not be empty")
	}
	if input.Key != nil && *input.Key == "" {
		return nil, errors.New("--key must not be empty")
	}
	return input, nil
}

func runEdit(c *cobra.Command, args []string) error {
	input, err := buildProjectUpdateInput(c.Flags())
	if err != nil {
		return err
	}

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	var projectKey string
	if len(args) > 0 {
		projectKey = args[0]
	} else {
		projectKey = cmdutil.GetCurrentProject(cfg)
	}
	if projectKey == "" {
		return cmdutil.RequireProject(cfg)
	}

	project, err := client.UpdateProject(c.Context(), projectKey, input)
	if err != nil {
		return fmt.Errorf("failed to update project: %w", err)
	}

	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(project, profile.JSONFields, profile.JQ, profile.Template)
	default:
		// --key でキーが変わった場合に備え、引数ではなく応答のプロジェクトキーを表示する
		fmt.Printf("%s Project updated: %s %s\n", ui.Green("✓"), project.ProjectKey, project.Name)
		fmt.Printf("URL: %s\n", ui.Cyan(fmt.Sprintf("https://%s/projects/%s", profile.Space, project.ProjectKey)))
		return nil
	}
}
