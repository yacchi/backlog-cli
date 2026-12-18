package issue

import (
	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/mention"
)

// noMentionConvert disables @name -> Backlog mention conversion for the command being run.
var noMentionConvert bool

// addNoMentionConvertFlag registers --no-mention-convert on a command that posts free text.
func addNoMentionConvertFlag(c *cobra.Command) {
	c.Flags().BoolVar(&noMentionConvert, "no-mention-convert", false, "Post text as written without converting @name to Backlog mentions")
}

// convertMentions converts @name tokens in user-supplied text into Backlog mentions
// for the project projectKey. Conversion is skipped when --no-mention-convert is set
// or when no project key could be resolved. Messages go to the command's stderr.
func convertMentions(c *cobra.Command, client *api.Client, projectKey, text string) string {
	if noMentionConvert || projectKey == "" {
		return text
	}
	return mention.Apply(c.Context(), client, projectKey, text, c.ErrOrStderr())
}
