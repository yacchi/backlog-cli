package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

func TestDedupeValidate(t *testing.T) {
	for _, v := range []string{"", "none", "title", "Title", " title", "title ", "other"} {
		t.Run(v, func(t *testing.T) {
			err := ValidateDedupeBy(v)
			if v == "" || v == "none" || v == "title" {
				if err != nil {
					t.Fatalf("valid value rejected: %v", err)
				}
				return
			}
			want := fmt.Sprintf("invalid --dedupe-by value %q (must be title or none)", v)
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %s", err, want)
			}
		})
	}
}

func TestDedupeMarker(t *testing.T) {
	const bits = "0111100001011111111100010110100101111110000111000000011100110111"
	want := "\u2063"
	for _, bit := range bits {
		if bit == '0' {
			want += "\u200b"
		} else {
			want += "\u2060"
		}
	}
	want += "\u2063"
	marker := IdempotencyMarker("abc")
	if marker != want || utf8.RuneCountInString(marker) != 66 || len(marker) != 198 {
		t.Fatalf("marker = %q (%d runes, %d bytes), want %q", marker, utf8.RuneCountInString(marker), len(marker), want)
	}
	if marker == IdempotencyMarker("xyz") {
		t.Fatal("different keys produced the same marker")
	}

	for _, description := range []string{"", "Fix login", "x\n\n" + IdempotencyMarker("xyz"), "before" + marker + "after"} {
		t.Run(fmt.Sprintf("description %q", description), func(t *testing.T) {
			want := marker
			if strings.Contains(description, marker) {
				want = description
			} else if description != "" {
				want = description + "\n\n" + marker
			}
			got := AppendIdempotencyMarker(description, "abc")
			if got != want {
				t.Fatalf("append = %q, want %q", got, want)
			}
			if again := AppendIdempotencyMarker(got, "abc"); again != got {
				t.Fatalf("repeated append changed description to %q", again)
			}
			if !HasIdempotencyMarker(got, "abc") {
				t.Fatal("appended marker not found")
			}
		})
	}
	if HasIdempotencyMarker("abc", "abc") || HasIdempotencyMarker(marker, "xyz") {
		t.Fatal("matched plain key or a different key's marker")
	}
}

type dedupeFakeLookup struct {
	issues    []backlog.Issue
	listErr   error
	userErr   error
	options   []api.IssueListOptions
	userCalls int
}

func (f *dedupeFakeLookup) dedupeLookup() DuplicateLookup {
	return DuplicateLookup{
		ListIssues: func(_ context.Context, opts *api.IssueListOptions) ([]backlog.Issue, error) {
			copied := *opts
			copied.ProjectIDs = append([]int(nil), opts.ProjectIDs...)
			copied.CreatedUserIDs = append([]int(nil), opts.CreatedUserIDs...)
			f.options = append(f.options, copied)
			return f.issues, f.listErr
		},
		CurrentUserID: func(_ context.Context) (int, error) {
			f.userCalls++
			return 7, f.userErr
		},
	}
}

func dedupeBaseQuery() DuplicateQuery {
	return DuplicateQuery{
		ProjectID: 1, Summary: "Fix login", IssueTypeID: 2, AssigneeID: 7,
		MCPMode: true, Now: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
	}
}

func dedupeBaseIssue(id int) backlog.Issue {
	return backlog.Issue{
		ID:        backlog.NewOptInt(id),
		Summary:   backlog.NewOptString("Fix login"),
		Status:    backlog.NewOptStatus(backlog.Status{ID: backlog.NewOptInt(1)}),
		IssueType: backlog.NewOptIssueType(backlog.IssueType{ID: backlog.NewOptInt(2)}),
		Assignee:  backlog.NewOptNilUser(backlog.User{ID: backlog.NewOptInt(7)}),
		Created:   backlog.NewOptString("2026-12-18T09:55:00Z"),
	}
}

func TestDedupeGatesAndOptions(t *testing.T) {
	keyOptions := api.IssueListOptions{
		ProjectIDs: []int{1}, CreatedUserIDs: []int{7}, Sort: "created", Order: "desc", Count: 100,
	}
	titleOptions := api.IssueListOptions{
		ProjectIDs: []int{1}, Keyword: " Fix login ", Sort: "created", Order: "desc", Count: 100,
	}
	recentOptions := api.IssueListOptions{
		ProjectIDs: []int{1}, CreatedUserIDs: []int{7}, Sort: "created", Order: "desc", Count: 20,
	}
	for _, tc := range []struct {
		name       string
		key        string
		by         string
		mcp        bool
		wantReason string
		wantUsers  int
		wantOpts   []api.IssueListOptions
	}{
		{name: "MCP retry", mcp: true, wantReason: ReasonRecentRetry, wantUsers: 1, wantOpts: []api.IssueListOptions{recentOptions}},
		{name: "CLI no policy"},
		{name: "MCP disabled", by: DedupeByNone, mcp: true},
		{name: "CLI disabled", by: DedupeByNone},
		{name: "title only", by: DedupeByTitle, mcp: true, wantReason: ReasonSameTitle, wantOpts: []api.IssueListOptions{titleOptions}},
		{name: "CLI title", by: DedupeByTitle, wantReason: ReasonSameTitle, wantOpts: []api.IssueListOptions{titleOptions}},
		{name: "key suppresses retry", key: "abc", mcp: true, wantUsers: 1, wantOpts: []api.IssueListOptions{keyOptions}},
		{name: "key with none", key: "abc", by: DedupeByNone, mcp: true, wantUsers: 1, wantOpts: []api.IssueListOptions{keyOptions}},
		{name: "key then title", key: "abc", by: DedupeByTitle, mcp: true, wantReason: ReasonSameTitle, wantUsers: 1, wantOpts: []api.IssueListOptions{keyOptions, titleOptions}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := dedupeBaseQuery()
			q.Summary, q.IdempotencyKey, q.DedupeBy, q.MCPMode = " Fix login ", tc.key, tc.by, tc.mcp
			f := dedupeFakeLookup{issues: []backlog.Issue{dedupeBaseIssue(10)}}
			got, err := FindDuplicateIssue(context.Background(), f.dedupeLookup(), q)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantReason == "" {
				if got != nil {
					t.Fatalf("unexpected match: %+v", got)
				}
			} else if got == nil || got.Reason != tc.wantReason || got.Issue.ID.Or(0) != 10 {
				t.Fatalf("match = %+v, want issue 10 with reason %q", got, tc.wantReason)
			}
			if f.userCalls != tc.wantUsers || !reflect.DeepEqual(f.options, tc.wantOpts) {
				t.Fatalf("user calls = %d, options = %+v; want %d, %+v", f.userCalls, f.options, tc.wantUsers, tc.wantOpts)
			}
		})
	}
}

func TestDedupeFirstMatchAndPriority(t *testing.T) {
	a, b, c := dedupeBaseIssue(10), dedupeBaseIssue(20), dedupeBaseIssue(30)
	b.Description = backlog.NewOptString(AppendIdempotencyMarker("different description", "abc"))
	b.Summary = backlog.NewOptString("Unrelated title")
	b.Status = backlog.NewOptStatus(backlog.Status{ID: backlog.NewOptInt(4)})
	c.Description = b.Description
	for _, tc := range []struct {
		name       string
		key        string
		issues     []backlog.Issue
		wantID     int
		wantReason string
		wantLists  int
	}{
		{name: "key beats earlier title and closed status", key: "abc", issues: []backlog.Issue{a, b, c}, wantID: 20, wantReason: ReasonIdempotencyKey, wantLists: 1},
		{name: "title fallback", key: "abc", issues: []backlog.Issue{a}, wantID: 10, wantReason: ReasonSameTitle, wantLists: 2},
		{name: "first title", issues: []backlog.Issue{a, c}, wantID: 10, wantReason: ReasonSameTitle, wantLists: 1},
		{name: "no candidate", key: "abc", wantLists: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := dedupeBaseQuery()
			q.IdempotencyKey, q.DedupeBy = tc.key, DedupeByTitle
			f := dedupeFakeLookup{issues: tc.issues}
			got, err := FindDuplicateIssue(context.Background(), f.dedupeLookup(), q)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantID == 0 {
				if got != nil {
					t.Fatalf("unexpected match: %+v", got)
				}
			} else if got == nil || got.Issue.ID.Or(0) != tc.wantID || got.Reason != tc.wantReason {
				t.Fatalf("match = %+v, want issue %d with reason %q", got, tc.wantID, tc.wantReason)
			}
			if len(f.options) != tc.wantLists {
				t.Fatalf("list calls = %d, want %d", len(f.options), tc.wantLists)
			}
		})
	}
}

func TestDedupeRecentCandidateFields(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*DuplicateQuery, *backlog.Issue)
		want   bool
	}{
		{name: "base", want: true},
		{name: "exactly ten minutes", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Created = backlog.NewOptString("2026-12-18T09:50:00Z") }, want: true},
		{name: "future server clock", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Created = backlog.NewOptString("2026-12-18T10:05:00Z") }, want: true},
		{name: "too old", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Created = backlog.NewOptString("2026-12-18T09:49:59Z") }},
		{name: "invalid timestamp", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Created = backlog.NewOptString("2026-12-18 09:55:00") }},
		{name: "unset timestamp", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Created = backlog.OptString{} }},
		{name: "trimmed title", change: func(q *DuplicateQuery, is *backlog.Issue) {
			q.Summary = "\tFix login\n"
			is.Summary = backlog.NewOptString(" Fix login ")
		}, want: true},
		{name: "case sensitive title", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Summary = backlog.NewOptString("fix login") }},
		{name: "unset title", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Summary = backlog.OptString{} }},
		{name: "closed", change: func(_ *DuplicateQuery, is *backlog.Issue) {
			is.Status = backlog.NewOptStatus(backlog.Status{ID: backlog.NewOptInt(4)})
		}},
		{name: "unset status", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.Status = backlog.OptStatus{} }, want: true},
		{name: "different type", change: func(_ *DuplicateQuery, is *backlog.Issue) {
			is.IssueType = backlog.NewOptIssueType(backlog.IssueType{ID: backlog.NewOptInt(3)})
		}},
		{name: "unset type", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.IssueType = backlog.OptIssueType{} }},
		{name: "different assignee", change: func(_ *DuplicateQuery, is *backlog.Issue) {
			is.Assignee = backlog.NewOptNilUser(backlog.User{ID: backlog.NewOptInt(8)})
		}},
		{name: "unset assignee", change: func(q *DuplicateQuery, is *backlog.Issue) { q.AssigneeID = 0; is.Assignee = backlog.OptNilUser{} }, want: true},
		{name: "null assignee", change: func(q *DuplicateQuery, is *backlog.Issue) {
			q.AssigneeID = 0
			is.Assignee = backlog.OptNilUser{Set: true, Null: true}
		}, want: true},
		{name: "different parent", change: func(_ *DuplicateQuery, is *backlog.Issue) { is.ParentIssueId = backlog.NewOptNilInt(5) }},
		{name: "matching parent", change: func(q *DuplicateQuery, is *backlog.Issue) {
			q.ParentIssueID = 5
			is.ParentIssueId = backlog.NewOptNilInt(5)
		}, want: true},
		{name: "null parent", change: func(_ *DuplicateQuery, is *backlog.Issue) {
			is.ParentIssueId = backlog.OptNilInt{Set: true, Null: true}
		}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, is := dedupeBaseQuery(), dedupeBaseIssue(10)
			if tc.change != nil {
				tc.change(&q, &is)
			}
			f := dedupeFakeLookup{issues: []backlog.Issue{is, dedupeBaseIssue(20), dedupeBaseIssue(30)}}
			got, err := FindDuplicateIssue(context.Background(), f.dedupeLookup(), q)
			if err != nil {
				t.Fatal(err)
			}
			// A later valid candidate ensures a rejected first issue does not stop the scan.
			wantID := 20
			if tc.want {
				wantID = 10
			}
			if got == nil || got.Issue.ID.Or(0) != wantID || got.Reason != ReasonRecentRetry {
				t.Fatalf("match = %+v, want issue %d as recent retry", got, wantID)
			}
			f = dedupeFakeLookup{issues: []backlog.Issue{is}}
			got, err = FindDuplicateIssue(context.Background(), f.dedupeLookup(), q)
			if err != nil || (got != nil) != tc.want {
				t.Fatalf("single candidate: match = %+v, error = %v, want match %v", got, err, tc.want)
			}
		})
	}
}

func TestDedupeTitleExactAndOpen(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*backlog.Issue)
		want   bool
	}{
		{name: "trimmed exact", change: func(is *backlog.Issue) { is.Summary = backlog.NewOptString(" Fix login\t") }, want: true},
		{name: "case differs", change: func(is *backlog.Issue) { is.Summary = backlog.NewOptString("fix login") }},
		{name: "substring only", change: func(is *backlog.Issue) { is.Summary = backlog.NewOptString("Fix login again") }},
		{name: "unset summary", change: func(is *backlog.Issue) { is.Summary = backlog.OptString{} }},
		{name: "closed", change: func(is *backlog.Issue) { is.Status = backlog.NewOptStatus(backlog.Status{ID: backlog.NewOptInt(4)}) }},
		{name: "unset status", change: func(is *backlog.Issue) { is.Status = backlog.OptStatus{} }, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, is := dedupeBaseQuery(), dedupeBaseIssue(10)
			q.DedupeBy, q.Summary = DedupeByTitle, " Fix login "
			// Explicit title dedupe must not depend on retry-only fields.
			is.IssueType, is.Assignee, is.Created = backlog.OptIssueType{}, backlog.OptNilUser{}, backlog.OptString{}
			is.ParentIssueId = backlog.NewOptNilInt(5)
			tc.change(&is)
			f := dedupeFakeLookup{issues: []backlog.Issue{is}}
			got, err := FindDuplicateIssue(context.Background(), f.dedupeLookup(), q)
			if err != nil || (got != nil) != tc.want {
				t.Fatalf("match = %+v, error = %v, want match %v", got, err, tc.want)
			}
		})
	}
}

func TestDedupeLookupErrors(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name      string
		key       string
		by        string
		userError bool
		wantUsers int
		wantLists int
	}{
		{name: "key user", key: "abc", by: DedupeByTitle, userError: true, wantUsers: 1},
		{name: "retry user", userError: true, wantUsers: 1},
		{name: "key list stops before title", key: "abc", by: DedupeByTitle, wantUsers: 1, wantLists: 1},
		{name: "title list", by: DedupeByTitle, wantLists: 1},
		{name: "retry list", wantUsers: 1, wantLists: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := dedupeBaseQuery()
			q.IdempotencyKey, q.DedupeBy = tc.key, tc.by
			is := dedupeBaseIssue(10)
			is.Description = backlog.NewOptString(IdempotencyMarker("abc"))
			f := dedupeFakeLookup{issues: []backlog.Issue{is}}
			if tc.userError {
				f.userErr = boom
			} else {
				f.listErr = boom
			}
			got, err := FindDuplicateIssue(context.Background(), f.dedupeLookup(), q)
			if got != nil || err == nil || err.Error() != "duplicate check failed: boom" || !errors.Is(err, boom) {
				t.Fatalf("match = %+v, error = %v; want nil match and singly wrapped boom", got, err)
			}
			if f.userCalls != tc.wantUsers || len(f.options) != tc.wantLists {
				t.Fatalf("user/list calls = %d/%d, want %d/%d", f.userCalls, len(f.options), tc.wantUsers, tc.wantLists)
			}
		})
	}
}
