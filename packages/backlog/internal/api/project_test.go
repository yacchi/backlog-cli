package api

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestCreateCategoryAcceptsStatusOK(t *testing.T) {
	var body string

	client := NewClient("example.backlog.jp", "", WithAPIKey("test"))
	client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost {
			t.Fatalf("method = %s, want %s", req.Method, http.MethodPost)
		}
		if req.URL.Path != "/api/v2/projects/PROJ/categories" {
			t.Fatalf("path = %s, want %s", req.URL.Path, "/api/v2/projects/PROJ/categories")
		}

		data, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}
		body = string(data)

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":123,"name":"Bug","displayOrder":1}`)),
		}, nil
	})

	category, err := client.CreateCategory(context.Background(), "PROJ", "Bug")
	if err != nil {
		t.Fatalf("CreateCategory returned error: %v", err)
	}

	form, err := url.ParseQuery(body)
	if err != nil {
		t.Fatalf("failed to parse request body: %v", err)
	}
	if got := form.Get("name"); got != "Bug" {
		t.Fatalf("name = %q, want %q", got, "Bug")
	}

	if !category.ID.IsSet() || category.ID.Value != 123 {
		t.Fatalf("category.ID = %+v, want 123", category.ID)
	}
	if !category.Name.IsSet() || category.Name.Value != "Bug" {
		t.Fatalf("category.Name = %+v, want %q", category.Name, "Bug")
	}
}

const projectUpdateRespJSON = `{"id":1,"projectKey":"PROJ","name":"New","archived":false,"textFormattingRule":"markdown","displayOrder":3}`

// projectUpdateTestClient は PATCH 本文を parse して form に格納するテスト用クライアントを作る。
func projectUpdateTestClient(t *testing.T, status int, respBody string, called *bool, form *url.Values) *Client {
	t.Helper()
	client := NewClient("example.backlog.jp", "", WithAPIKey("test"))
	client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		*called = true
		if req.Method != http.MethodPatch {
			t.Fatalf("method = %s, want PATCH", req.Method)
		}
		if req.URL.Path != "/api/v2/projects/PROJ" {
			t.Fatalf("path = %s", req.URL.Path)
		}
		data, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}
		parsed, err := url.ParseQuery(string(data))
		if err != nil {
			t.Fatalf("failed to parse request body: %v", err)
		}
		*form = parsed
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(respBody)),
		}, nil
	})
	return client
}

func TestUpdateProjectSendsOnlySetFields(t *testing.T) {
	var called bool
	var form url.Values
	client := projectUpdateTestClient(t, http.StatusOK, projectUpdateRespJSON, &called, &form)

	name, no, yes := "New", false, true
	_, err := client.UpdateProject(context.Background(), "PROJ", &UpdateProjectInput{Name: &name, UseWiki: &no, Archived: &yes})
	if err != nil {
		t.Fatalf("UpdateProject returned error: %v", err)
	}
	if len(form) != 3 {
		t.Fatalf("form = %v, want 3 keys", form)
	}
	if form.Get("name") != "New" || form.Get("useWiki") != "false" || form.Get("archived") != "true" {
		t.Fatalf("unexpected form: %v", form)
	}
	if _, ok := form["key"]; ok {
		t.Fatalf("nil field key was sent: %v", form)
	}
}

func TestUpdateProjectSendsAllFields(t *testing.T) {
	var called bool
	var form url.Values
	client := projectUpdateTestClient(t, http.StatusOK, projectUpdateRespJSON, &called, &form)

	s := func(v string) *string { return &v }
	b := func(v bool) *bool { return &v }
	_, err := client.UpdateProject(context.Background(), "PROJ", &UpdateProjectInput{
		Name:                              s("n"),
		Key:                               s("K"),
		ChartEnabled:                      b(true),
		UseResolvedForChart:               b(true),
		SubtaskingEnabled:                 b(true),
		GrandchildIssueEnabled:            b(true),
		ProjectLeaderCanEditProjectLeader: b(true),
		UseWiki:                           b(true),
		UseDocument:                       b(true),
		UseFileSharing:                    b(true),
		UseWikiTreeView:                   b(true),
		UseSubversion:                     b(true),
		UseGit:                            b(true),
		UseOriginalImageSizeAtWiki:        b(true),
		TextFormattingRule:                s("markdown"),
		Archived:                          b(false),
		UseDevAttributes:                  b(true),
	})
	if err != nil {
		t.Fatalf("UpdateProject returned error: %v", err)
	}
	want := map[string]string{
		"name": "n", "key": "K", "chartEnabled": "true", "useResolvedForChart": "true",
		"subtaskingEnabled": "true", "grandchildIssueEnabled": "true",
		"projectLeaderCanEditProjectLeader": "true", "useWiki": "true", "useDocument": "true",
		"useFileSharing": "true", "useWikiTreeView": "true", "useSubversion": "true",
		"useGit": "true", "useOriginalImageSizeAtWiki": "true", "textFormattingRule": "markdown",
		"archived": "false", "useDevAttributes": "true",
	}
	if len(form) != 17 {
		t.Fatalf("len(form) = %d, want 17: %v", len(form), form)
	}
	for k, v := range want {
		if got, ok := form[k]; !ok || got[0] != v {
			t.Errorf("form[%s] = %v, want %s", k, got, v)
		}
	}
}

func TestUpdateProjectRejectsEmptyInput(t *testing.T) {
	for name, input := range map[string]*UpdateProjectInput{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			var called bool
			var form url.Values
			client := projectUpdateTestClient(t, http.StatusOK, projectUpdateRespJSON, &called, &form)
			p, err := client.UpdateProject(context.Background(), "PROJ", input)
			if err == nil || err.Error() != "no project fields to update" {
				t.Fatalf("err = %v", err)
			}
			if p != nil {
				t.Fatalf("project = %v, want nil", p)
			}
			if called {
				t.Fatal("transport was invoked")
			}
		})
	}
}

func TestUpdateProjectConvertsResponse(t *testing.T) {
	var called bool
	var form url.Values
	client := projectUpdateTestClient(t, http.StatusOK, projectUpdateRespJSON, &called, &form)

	name := "New"
	p, err := client.UpdateProject(context.Background(), "PROJ", &UpdateProjectInput{Name: &name})
	if err != nil {
		t.Fatalf("UpdateProject returned error: %v", err)
	}
	if p.ID != 1 || p.ProjectKey != "PROJ" || p.Name != "New" || p.TextFormattingRule != "markdown" || p.DisplayOrder != 3 || p.Archived {
		t.Fatalf("unexpected project: %+v", p)
	}
}

func TestUpdateProjectReturnsErrorOnNotFound(t *testing.T) {
	var called bool
	var form url.Values
	client := projectUpdateTestClient(t, http.StatusNotFound, `{"errors":[{"message":"No project.","code":6,"moreInfo":""}]}`, &called, &form)

	name := "New"
	p, err := client.UpdateProject(context.Background(), "PROJ", &UpdateProjectInput{Name: &name})
	if err == nil {
		t.Fatal("expected error")
	}
	if p != nil {
		t.Fatalf("project = %v, want nil", p)
	}
}

// 更新結果に孫課題などの設定が含まれないと、project edit で変更しても -o json の出力に反映されないため確認する。
func TestUpdateProjectReturnsExtendedSettings(t *testing.T) {
	var called bool
	var form url.Values
	resp := `{"id":1,"projectKey":"PROJ","name":"P","subtaskingEnabled":true,"grandchildIssueEnabled":true,"useDocument":true,"useSubversion":true,"useGit":true}`
	client := projectUpdateTestClient(t, http.StatusOK, resp, &called, &form)

	yes := true
	got, err := client.UpdateProject(context.Background(), "PROJ", &UpdateProjectInput{GrandchildIssueEnabled: &yes})
	if err != nil {
		t.Fatalf("UpdateProject returned error: %v", err)
	}
	if !got.GrandchildIssueEnabled || !got.UseDocument || !got.UseSubversion || !got.UseGit {
		t.Fatalf("extended settings not mapped: %+v", got)
	}
}
