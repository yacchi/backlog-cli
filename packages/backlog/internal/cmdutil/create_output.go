package cmdutil

import (
	"io"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	backlog "github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

// ExplicitJSONRequested reports whether the caller asked for JSON output.
func ExplicitJSONRequested(profile *config.ResolvedProfile) bool {
	if profile == nil {
		return false
	}
	return profile.Output == "json" || (IsMCPMode() && profile.JQ != "")
}

// UsesTextOutput reports whether a create command prints human-readable text.
func UsesTextOutput(profile *config.ResolvedProfile) bool {
	return !IsMCPMode() && !ExplicitJSONRequested(profile)
}

// CreateOutput holds the three renderings of a create command's result.
type CreateOutput struct {
	Full    any
	Minimal any
	Text    func() error
}

// OutputCreate writes a create command's result according to the output mode.
func OutputCreate(w io.Writer, profile *config.ResolvedProfile, out CreateOutput) error {
	if ExplicitJSONRequested(profile) {
		return OutputJSONFromProfileTo(w, out.Full, profile)
	}
	if IsMCPMode() {
		return OutputJSON(w, out.Minimal, JSONOutputOptions{})
	}
	if out.Text == nil {
		return nil
	}
	return out.Text()
}

// IssueCreated is the minimal result of creating an issue.
type IssueCreated struct {
	IssueKey string `json:"issueKey"`
	ID       int    `json:"id"`
	URL      string `json:"url"`
	Created  bool   `json:"created"`
}

// NewIssueCreated builds an IssueCreated result from an API issue.
func NewIssueCreated(space string, issue *backlog.Issue, created bool) IssueCreated {
	return IssueCreated{
		IssueKey: issue.IssueKey.Value,
		ID:       issue.ID.Value,
		URL:      "https://" + space + "/view/" + issue.IssueKey.Value,
		Created:  created,
	}
}

// PullRequestCreated is the minimal result of creating a pull request.
type PullRequestCreated struct {
	Number  int    `json:"number"`
	ID      int    `json:"id"`
	URL     string `json:"url"`
	Created bool   `json:"created"`
}

// WikiCreated is the minimal result of creating a wiki page.
type WikiCreated struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Created bool   `json:"created"`
}

// DocumentCreated is the minimal result of creating a document.
type DocumentCreated struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Created bool   `json:"created"`
}

// NamedCreated is the minimal result of creating a named resource.
type NamedCreated struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Created bool   `json:"created"`
}
