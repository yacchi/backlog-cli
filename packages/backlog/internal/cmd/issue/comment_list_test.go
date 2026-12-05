package issue

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

// resetCommentListState は各テストが他テストのフラグ状態に影響されないよう初期化する
func resetCommentListState(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		commentListLimit = 20
		commentListOrder = "desc"
		for _, name := range []string{"limit", "order"} {
			commentListCmd.Flags().Lookup(name).Changed = false
		}
	})
}

// 再現: `issue comment list KEY -L 30` が `unknown shorthand flag: 'L'` で失敗していた
func TestCommentListRoutingAcceptsShorthandLimit(t *testing.T) {
	resetCommentListState(t)

	cmd, rest, err := IssueCmd.Find([]string{"comment", "list", "PROJ-1", "-L", "30"})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if cmd != commentListCmd {
		t.Fatalf("Find() resolved %q, want comment list", cmd.CommandPath())
	}
	if err := cmd.ParseFlags(rest); err != nil {
		t.Fatalf("ParseFlags(%v) error = %v", rest, err)
	}
	if commentListLimit != 30 {
		t.Errorf("commentListLimit = %d, want 30", commentListLimit)
	}
	if got := cmd.Flags().Args(); len(got) != 1 || got[0] != "PROJ-1" {
		t.Errorf("positional args = %v, want [PROJ-1]", got)
	}
}

func TestCommentListRoutingLimitZeroEqualsForm(t *testing.T) {
	resetCommentListState(t)

	cmd, rest, err := IssueCmd.Find([]string{"comment", "list", "PROJ-1", "--limit=0"})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if err := cmd.ParseFlags(rest); err != nil {
		t.Fatalf("ParseFlags(%v) error = %v", rest, err)
	}
	if commentListLimit != 0 {
		t.Errorf("commentListLimit = %d, want 0", commentListLimit)
	}
}

// 既存の `issue comment KEY -b text`（コメント追加）がサブコマンド追加後も従来どおり解決されること
func TestCommentAddPathStillResolvesToCommentCmd(t *testing.T) {
	resetCommentListState(t)

	cmd, _, err := IssueCmd.Find([]string{"comment", "PROJ-1", "-b", "x"})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if cmd != commentCmd {
		t.Fatalf("Find() resolved %q, want comment", cmd.CommandPath())
	}
}

func TestCommentFetchCount(t *testing.T) {
	tests := []struct {
		limit int
		want  int
	}{
		{0, 0},
		{1, 1},
		{30, 30},
		{100, 100},
		{101, 0},
		{250, 0},
	}
	for _, tt := range tests {
		if got := commentFetchCount(tt.limit); got != tt.want {
			t.Errorf("commentFetchCount(%d) = %d, want %d", tt.limit, got, tt.want)
		}
	}
}

func TestLimitCommentsKeepsNewestInDescOrder(t *testing.T) {
	newestFirst := []api.Comment{{ID: 5}, {ID: 4}, {ID: 3}, {ID: 2}, {ID: 1}}

	got := limitComments(newestFirst, 2)
	if len(got) != 2 || got[0].ID != 5 || got[1].ID != 4 {
		t.Errorf("limitComments(limit=2) IDs = %v, want [5 4]", commentIDs(got))
	}

	if got := limitComments(newestFirst, 0); len(got) != 5 {
		t.Errorf("limitComments(limit=0) len = %d, want 5", len(got))
	}

	if got := limitComments(newestFirst, 10); len(got) != 5 {
		t.Errorf("limitComments(limit=10) len = %d, want 5", len(got))
	}
}

// 再現条件: コメントが0件のとき JSON が null ではなく [] になること
func TestLimitCommentsNilMarshalsAsEmptyArray(t *testing.T) {
	got := limitComments(nil, 20)
	if got == nil {
		t.Fatal("limitComments(nil) = nil, want non-nil empty slice")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if string(data) != "[]" {
		t.Errorf("json.Marshal() = %s, want []", data)
	}
}

func TestValidateCommentListFlags(t *testing.T) {
	if err := validateCommentListFlags(20, "asc"); err != nil {
		t.Errorf("validateCommentListFlags(20, asc) error = %v", err)
	}
	if err := validateCommentListFlags(0, "desc"); err != nil {
		t.Errorf("validateCommentListFlags(0, desc) error = %v", err)
	}

	err := validateCommentListFlags(20, "newest")
	if err == nil || err.Error() != `invalid --order "newest": must be asc or desc` {
		t.Errorf("validateCommentListFlags(20, newest) error = %v", err)
	}

	err = validateCommentListFlags(-1, "desc")
	if err == nil || err.Error() != "invalid --limit -1: must be 0 or greater" {
		t.Errorf("validateCommentListFlags(-1, desc) error = %v", err)
	}
}

func TestCommentSummary(t *testing.T) {
	if got := commentSummary("a\r\nb"); got != "a" {
		t.Errorf("commentSummary(CRLF) = %q, want %q", got, "a")
	}

	long := strings.Repeat("あ", 61)
	want := strings.Repeat("あ", 57) + "..."
	if got := commentSummary(long); got != want {
		t.Errorf("commentSummary(61 runes) = %q, want %q", got, want)
	}

	exact := strings.Repeat("あ", 60)
	if got := commentSummary(exact); got != exact {
		t.Errorf("commentSummary(60 runes) changed the line")
	}
}

func commentIDs(comments []api.Comment) []int {
	ids := make([]int, 0, len(comments))
	for _, cm := range comments {
		ids = append(ids, cm.ID)
	}
	return ids
}
