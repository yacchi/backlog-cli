package api

import (
	"context"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

// SafeUpdateIssueDescription performs a Read-Modify-Write update on an issue's
// description with conflict detection and three-way merge.
//
// patchFn receives the current description and returns the modified description.
// If the remote description changed between read and write, a three-way merge is
// attempted. If the merge has conflicts, a *ConflictError is returned.
func (c *Client) SafeUpdateIssueDescription(
	ctx context.Context,
	issueIDOrKey string,
	patchFn func(current string) (string, error),
) (*backlog.Issue, bool, error) {
	read := func(ctx context.Context) (rmwState[*backlog.Issue], error) {
		issue, err := c.getIssueNoCache(ctx, issueIDOrKey)
		if err != nil {
			return rmwState[*backlog.Issue]{}, err
		}
		st := rmwState[*backlog.Issue]{
			Value:   issue,
			Content: issue.Description.Value,
			Updated: issue.Updated.Value,
		}
		if issue.UpdatedUser.IsSet() {
			st.UpdatedBy = issue.UpdatedUser.Value.Name.Value
		}
		return st, nil
	}
	write := func(ctx context.Context, content string) (*backlog.Issue, error) {
		return c.UpdateIssue(ctx, issueIDOrKey, &UpdateIssueInput{Description: &content})
	}

	return safeUpdate(ctx, "issue", read, patchFn, write)
}

func (c *Client) getIssueNoCache(ctx context.Context, issueIDOrKey string) (*backlog.Issue, error) {
	return c.backlogClient.GetIssue(ctx, backlog.GetIssueParams{
		IssueIdOrKey: issueIDOrKey,
	})
}
