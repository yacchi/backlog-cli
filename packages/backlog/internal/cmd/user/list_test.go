package user

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ogen-go/ogen/validate"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

type fakeSource struct {
	users      []backlog.User
	usersErr   error
	projects   []api.Project
	projectErr error
	members    map[string][]api.User
	memberErrs map[string]error

	mu            sync.Mutex
	projectsCalls int
	memberArgs    []string

	inflight    atomic.Int32
	maxInflight atomic.Int32
}

func (f *fakeSource) GetUsers(ctx context.Context) ([]backlog.User, error) {
	return f.users, f.usersErr
}

func (f *fakeSource) GetProjects(ctx context.Context, opts *api.ProjectListOptions) ([]api.Project, error) {
	f.mu.Lock()
	f.projectsCalls++
	f.mu.Unlock()
	return f.projects, f.projectErr
}

func (f *fakeSource) GetProjectUsers(ctx context.Context, projectIDOrKey string) ([]api.User, error) {
	f.mu.Lock()
	f.memberArgs = append(f.memberArgs, projectIDOrKey)
	f.mu.Unlock()

	n := f.inflight.Add(1)
	for {
		peak := f.maxInflight.Load()
		if n <= peak || f.maxInflight.CompareAndSwap(peak, n) {
			break
		}
	}
	time.Sleep(time.Millisecond)
	f.inflight.Add(-1)

	return f.members[projectIDOrKey], f.memberErrs[projectIDOrKey]
}

// forbiddenUsersErr は実際の GetUsers が返す 403 (エラーコード 5) を再現する
func forbiddenUsersErr() error {
	body := `{"errors":[{"message":"No permission.","code":5,"moreInfo":""}]}`
	return &validate.UnexpectedStatusCodeError{
		StatusCode: 403,
		Payload: &http.Response{
			StatusCode: 403,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	}
}

// memberFixture は project 1 と 2 のメンバーを持つ権限不足の fake を返す
func memberFixture() *fakeSource {
	return &fakeSource{
		usersErr: forbiddenUsersErr(),
		projects: []api.Project{{ID: 1}, {ID: 2}},
		members: map[string][]api.User{
			"1": {{ID: 20, UserID: "b"}, {ID: 10, UserID: "a"}},
			"2": {{ID: 10, UserID: "a"}, {ID: 30, UserID: "c"}},
		},
	}
}

func userIDs(users []backlog.User) []int {
	ids := make([]int, 0, len(users))
	for _, u := range users {
		ids = append(ids, u.ID.Value)
	}
	return ids
}

func TestLoadUsersFallsBackOnPermissionDenied(t *testing.T) {
	src := memberFixture()

	users, fallback, err := loadUsers(context.Background(), src, "")
	if err != nil {
		t.Fatalf("loadUsers() error = %v", err)
	}
	if !fallback {
		t.Error("fallback = false, want true")
	}
	if got, want := userIDs(users), []int{10, 20, 30}; !slices.Equal(got, want) {
		t.Errorf("user IDs = %v, want %v", got, want)
	}
}

func TestLoadUsersFallsBackOnErrorCode5WithoutForbiddenStatus(t *testing.T) {
	src := memberFixture()
	src.usersErr = &api.APIError{StatusCode: 400, Errors: []api.ErrorDetail{{Code: 5}}}

	users, fallback, err := loadUsers(context.Background(), src, "")
	if err != nil {
		t.Fatalf("loadUsers() error = %v", err)
	}
	if !fallback {
		t.Error("fallback = false, want true")
	}
	if got, want := userIDs(users), []int{10, 20, 30}; !slices.Equal(got, want) {
		t.Errorf("user IDs = %v, want %v", got, want)
	}
}

func TestLoadUsersDoesNotFallBackOnOtherErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name string
		err  error
	}{
		{name: "server error", err: &api.APIError{StatusCode: 500}},
		{name: "plain error", err: boom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := memberFixture()
			src.usersErr = tt.err

			_, fallback, err := loadUsers(context.Background(), src, "")
			if err == nil {
				t.Fatal("loadUsers() error = nil, want error")
			}
			if !strings.HasPrefix(err.Error(), "failed to get users: ") {
				t.Errorf("error = %q, want prefix %q", err, "failed to get users: ")
			}
			if !errors.Is(err, tt.err) {
				t.Errorf("errors.Is(err, original) = false; err = %v", err)
			}
			if fallback {
				t.Error("fallback = true, want false")
			}
			if src.projectsCalls != 0 {
				t.Errorf("GetProjects called %d times, want 0", src.projectsCalls)
			}
		})
	}
}

func TestFetchProjectMembersSkipsForbiddenAndNotFoundProjects(t *testing.T) {
	src := memberFixture()
	src.projects = []api.Project{{ID: 1}, {ID: 2}, {ID: 3}}
	src.members["3"] = []api.User{{ID: 40, UserID: "d"}}
	src.memberErrs = map[string]error{
		"2": &api.APIError{StatusCode: 404},
		"3": &api.APIError{StatusCode: 403},
	}

	users, _, err := loadUsers(context.Background(), src, "")
	if err != nil {
		t.Fatalf("loadUsers() error = %v", err)
	}
	if got, want := userIDs(users), []int{10, 20}; !slices.Equal(got, want) {
		t.Errorf("user IDs = %v, want %v", got, want)
	}
}

func TestFetchProjectMembersFailsOnOtherProjectError(t *testing.T) {
	boom := errors.New("network down")
	src := memberFixture()
	src.memberErrs = map[string]error{"2": boom}

	_, _, err := loadUsers(context.Background(), src, "")
	if err == nil {
		t.Fatal("loadUsers() error = nil, want error")
	}
	if !strings.HasPrefix(err.Error(), "failed to get project members: ") {
		t.Errorf("error = %q, want prefix %q", err, "failed to get project members: ")
	}
	if !errors.Is(err, boom) {
		t.Errorf("errors.Is(err, original) = false; err = %v", err)
	}
}

func TestFetchProjectMembersLimitsConcurrencyAndUsesProjectIDs(t *testing.T) {
	src := &fakeSource{usersErr: forbiddenUsersErr()}
	var wantArgs []string
	for i := 1; i <= 12; i++ {
		src.projects = append(src.projects, api.Project{ID: i})
		wantArgs = append(wantArgs, strconv.Itoa(i))
	}

	if _, _, err := loadUsers(context.Background(), src, ""); err != nil {
		t.Fatalf("loadUsers() error = %v", err)
	}

	if peak := src.maxInflight.Load(); peak > maxProjectMemberRequests {
		t.Errorf("max in-flight project requests = %d, want <= %d", peak, maxProjectMemberRequests)
	}
	gotArgs := slices.Clone(src.memberArgs)
	slices.Sort(gotArgs)
	slices.Sort(wantArgs)
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("GetProjectUsers args = %v, want %v", gotArgs, wantArgs)
	}
}

func TestLoadUsersSearchFiltersFallbackResults(t *testing.T) {
	src := memberFixture()

	users, fallback, err := loadUsers(context.Background(), src, "C")
	if err != nil {
		t.Fatalf("loadUsers() error = %v", err)
	}
	if !fallback {
		t.Error("fallback = false, want true")
	}
	if got, want := userIDs(users), []int{30}; !slices.Equal(got, want) {
		t.Errorf("user IDs = %v, want %v", got, want)
	}
}

func TestToBacklogUserJSON(t *testing.T) {
	tests := []struct {
		name string
		in   api.User
		want string
	}{
		{
			name: "optional fields absent",
			in:   api.User{ID: 10, UserID: "a", Name: "A", RoleType: 2, Lang: "ja", MailAddress: "a@x"},
			want: `{"id":10,"userId":"a","name":"A","roleType":2,"lang":"ja","mailAddress":"a@x"}`,
		},
		{
			name: "optional fields present",
			in: api.User{
				ID: 10, UserID: "a", Name: "A", RoleType: 2, Lang: "ja", MailAddress: "a@x",
				NulabAccount:  &api.NulabAccount{NulabID: "n", Name: "A", UniqueID: "u"},
				LastLoginTime: "2024-01-01T00:00:00Z",
			},
			want: `{"id":10,"userId":"a","name":"A","roleType":2,"lang":"ja","mailAddress":"a@x",` +
				`"nulabAccount":{"nulabId":"n","name":"A","uniqueId":"u"},"lastLoginTime":"2024-01-01T00:00:00Z"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := toBacklogUser(tt.in)
			got, err := json.Marshal(&u)
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("json = %s, want %s", got, tt.want)
			}
		})
	}
}
