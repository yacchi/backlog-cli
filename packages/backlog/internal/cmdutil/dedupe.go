package cmdutil

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

const (
	DedupeByNone  = "none"  // Disable every title check, including the MCP-mode default.
	DedupeByTitle = "title" // Skip when an open issue with the same title exists in the project.
)

// RecentDuplicateWindow bounds the MCP-mode default check.
const RecentDuplicateWindow = 10 * time.Minute

const (
	ReasonIdempotencyKey = "idempotency key"
	ReasonSameTitle      = "same title"
	ReasonRecentRetry    = "same title created by you within the last 10 minutes; pass --dedupe-by none to create anyway"
)

const dedupeClosedStatusID = 4

// ValidateDedupeBy accepts only the supported, case-sensitive flag values.
func ValidateDedupeBy(v string) error {
	switch v {
	case "", DedupeByNone, DedupeByTitle:
		return nil
	default:
		return fmt.Errorf("invalid --dedupe-by value %q (must be title or none)", v)
	}
}

// IdempotencyMarker encodes a key's hash prefix invisibly in both issue notations.
// The key itself is never stored. Bits are encoded most significant first.
func IdempotencyMarker(key string) string {
	digest := sha256.Sum256([]byte("backlog-cli/idempotency-key:" + key))
	var marker strings.Builder
	marker.Grow(66 * 3)
	marker.WriteString("\u2063")
	for _, b := range digest[:8] {
		for bit := 7; bit >= 0; bit-- {
			if b&(1<<bit) == 0 {
				marker.WriteString("\u200b")
			} else {
				marker.WriteString("\u2060")
			}
		}
	}
	marker.WriteString("\u2063")
	return marker.String()
}

// AppendIdempotencyMarker appends the marker unless it is already present.
func AppendIdempotencyMarker(description, key string) string {
	marker := IdempotencyMarker(key)
	if strings.Contains(description, marker) {
		return description
	}
	if description == "" {
		return marker
	}
	return description + "\n\n" + marker
}

// HasIdempotencyMarker reports whether description contains the key's marker.
func HasIdempotencyMarker(description, key string) bool {
	return strings.Contains(description, IdempotencyMarker(key))
}

// DuplicateLookup holds the reads FindDuplicateIssue may make.
type DuplicateLookup struct {
	ListIssues    func(ctx context.Context, opts *api.IssueListOptions) ([]backlog.Issue, error)
	CurrentUserID func(ctx context.Context) (int, error)
}

// DuplicateQuery describes the issue about to be created, with all IDs resolved.
type DuplicateQuery struct {
	ProjectID      int
	Summary        string
	IssueTypeID    int
	AssigneeID     int // 0 means unassigned.
	ParentIssueID  int // 0 means no parent.
	IdempotencyKey string
	DedupeBy       string // Already validated: "", DedupeByNone or DedupeByTitle.
	MCPMode        bool
	Now            time.Time
}

// DuplicateMatch identifies the existing issue and the reason creation is skipped.
type DuplicateMatch struct {
	Issue  backlog.Issue
	Reason string // One of the Reason* constants.
}

// FindDuplicateIssue checks the key, explicit title policy, then MCP retry guard.
// The first match wins; any lookup error prevents creation.
func FindDuplicateIssue(ctx context.Context, lookup DuplicateLookup, q DuplicateQuery) (*DuplicateMatch, error) {
	var userID int
	var userLoaded bool
	me := func() (int, error) {
		if !userLoaded {
			var err error
			userID, err = lookup.CurrentUserID(ctx)
			if err != nil {
				return 0, err
			}
			userLoaded = true
		}
		return userID, nil
	}

	if q.IdempotencyKey != "" {
		id, err := me()
		if err != nil {
			return nil, fmt.Errorf("duplicate check failed: %w", err)
		}
		issues, err := lookup.ListIssues(ctx, &api.IssueListOptions{
			ProjectIDs: []int{q.ProjectID}, CreatedUserIDs: []int{id},
			Sort: "created", Order: "desc", Count: 100,
		})
		if err != nil {
			return nil, fmt.Errorf("duplicate check failed: %w", err)
		}
		for _, is := range issues {
			if HasIdempotencyMarker(is.Description.Or(""), q.IdempotencyKey) {
				return &DuplicateMatch{Issue: is, Reason: ReasonIdempotencyKey}, nil
			}
		}
	}

	if q.DedupeBy == DedupeByTitle {
		issues, err := lookup.ListIssues(ctx, &api.IssueListOptions{
			ProjectIDs: []int{q.ProjectID}, Keyword: q.Summary,
			Sort: "created", Order: "desc", Count: 100,
		})
		if err != nil {
			return nil, fmt.Errorf("duplicate check failed: %w", err)
		}
		for _, is := range issues {
			if strings.TrimSpace(is.Summary.Or("")) == strings.TrimSpace(q.Summary) &&
				is.Status.Or(backlog.Status{}).ID.Or(0) != dedupeClosedStatusID {
				return &DuplicateMatch{Issue: is, Reason: ReasonSameTitle}, nil
			}
		}
	}

	if q.DedupeBy == "" && q.IdempotencyKey == "" && q.MCPMode {
		id, err := me()
		if err != nil {
			return nil, fmt.Errorf("duplicate check failed: %w", err)
		}
		issues, err := lookup.ListIssues(ctx, &api.IssueListOptions{
			ProjectIDs: []int{q.ProjectID}, CreatedUserIDs: []int{id},
			Sort: "created", Order: "desc", Count: 20,
		})
		if err != nil {
			return nil, fmt.Errorf("duplicate check failed: %w", err)
		}
		for _, is := range issues {
			if strings.TrimSpace(is.Summary.Or("")) != strings.TrimSpace(q.Summary) ||
				is.Status.Or(backlog.Status{}).ID.Or(0) == dedupeClosedStatusID ||
				is.IssueType.Or(backlog.IssueType{}).ID.Or(0) != q.IssueTypeID ||
				is.Assignee.Or(backlog.User{}).ID.Or(0) != q.AssigneeID ||
				is.ParentIssueId.Or(0) != q.ParentIssueID {
				continue
			}
			s, ok := is.Created.Get()
			if !ok {
				continue
			}
			created, err := time.Parse(time.RFC3339, s)
			if err == nil && q.Now.Sub(created) <= RecentDuplicateWindow {
				return &DuplicateMatch{Issue: is, Reason: ReasonRecentRetry}, nil
			}
		}
	}
	return nil, nil
}
