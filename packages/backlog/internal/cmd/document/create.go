package document

import (
	"fmt"
	"os"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var createCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a document",
	Long: `Create a new document in the project.

Examples:
  backlog document create --title "Design Doc" --content "# Design"
  backlog document create --title "Notes" --content-file notes.md
  cat doc.md | backlog document create --title "Doc" --content-file -
  backlog document create --title "Sub" --parent <parent-id>
  backlog document create --title "Doc" --content "# Doc" --dry-run`,
	RunE: runCreate,
}

var (
	createTitle       string
	createContent     string
	createContentFile string
	createEmoji       string
	createParentID    string
	createAddLast     bool
)

func init() {
	createCmd.Flags().StringVarP(&createTitle, "title", "t", "", "Document title")
	createCmd.Flags().StringVarP(&createContent, "content", "c", "", "Document content (Markdown)")
	createCmd.Flags().StringVarP(&createContentFile, "content-file", "F", "", "Read content from file (use \"-\" for stdin)")
	createCmd.Flags().StringVar(&createEmoji, "emoji", "", "Emoji for the document title")
	createCmd.Flags().StringVar(&createParentID, "parent", "", "Parent document ID")
	createCmd.Flags().BoolVar(&createAddLast, "add-last", false, "Add at the end (default: prepend)")
	cmdutil.AddDryRunFlag(createCmd)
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
	interactive := ui.IsInteractiveInput()

	project, err := client.GetProject(ctx, projectKey)
	if err != nil {
		return fmt.Errorf("failed to get project: %w", err)
	}

	if createTitle == "" {
		if !interactive {
			return cmdutil.NonInteractiveFlagError(
				"--title is required when not running interactively",
				"backlog document create",
				"Use --title <text> to create a document without prompts.",
			)
		}
		prompt := &survey.Input{Message: "Document title:"}
		if err := survey.AskOne(prompt, &createTitle, survey.WithValidator(survey.Required)); err != nil {
			return err
		}
	}

	var interactiveContentInput func() (string, error)
	if interactive {
		interactiveContentInput = func() (string, error) {
			var content string
			prompt := &survey.Multiline{Message: "Content (Markdown supported):"}
			if err := survey.AskOne(prompt, &content); err != nil {
				return "", err
			}
			return content, nil
		}
	}
	createContent, err = cmdutil.ResolveBody(createContent, createContentFile, false, nil, interactiveContentInput)
	if err != nil {
		return fmt.Errorf("failed to get content: %w", err)
	}

	input := &api.CreateDocumentInput{
		ProjectID: project.ID,
		Title:     createTitle,
		Content:   createContent,
		Emoji:     createEmoji,
		ParentID:  createParentID,
		AddLast:   createAddLast,
	}

	if cmdutil.IsDryRun(c) {
		return cmdutil.OutputDryRun(os.Stdout, cmdutil.DryRunRequest{
			Method: "POST",
			Path:   "/api/v2/documents",
			Params: input,
		})
	}

	doc, err := client.CreateDocument(ctx, input)
	if err != nil {
		return fmt.Errorf("failed to create document: %w", err)
	}

	profile := cfg.CurrentProfile()
	url := fmt.Sprintf("https://%s/document/%s", profile.Space, doc.ID)
	return cmdutil.OutputCreate(os.Stdout, profile, cmdutil.CreateOutput{
		Full: doc,
		Minimal: cmdutil.DocumentCreated{
			ID:      doc.ID,
			Title:   doc.Title,
			URL:     url,
			Created: true,
		},
		Text: func() error {
			fmt.Printf("%s Document created: %s (ID: %s)\n", ui.Green("✓"), doc.Title, doc.ID)
			fmt.Printf("URL: %s\n", ui.Cyan(url))
			return nil
		},
	})
}
