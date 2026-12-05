package api

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	internalapi "github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

// recordingClient captures what doRequest sends.
type recordingClient struct {
	method      string
	path        string
	query       url.Values
	body        string
	contentType string
}

func (c *recordingClient) RawRequest(_ context.Context, method, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error) {
	c.method = method
	c.path = path
	c.query = query
	c.contentType = contentType
	if body != nil {
		b, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		c.body = string(b)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
	}, nil
}

func TestAPICmdAcceptsOptionalMethodArg(t *testing.T) {
	if err := APICmd.Args(APICmd, []string{"GET", "/api/v2/issues/X/comments"}); err != nil {
		t.Fatalf("two args (method + endpoint) rejected: %v", err)
	}
	if err := APICmd.Args(APICmd, []string{"GET", "/api/v2/x", "extra"}); err == nil {
		t.Fatal("three args accepted, want error")
	}
}

func TestResolveMethodAndEndpoint(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		flagMethod  string
		flagChanged bool
		wantMethod  string
		wantPath    string
		wantErr     string
	}{
		{name: "default GET, endpoint without leading slash", args: []string{"api/v2/space"}, flagMethod: "GET", wantMethod: "GET", wantPath: "/api/v2/space"},
		{name: "explicit GET positional", args: []string{"GET", "/api/v2/issues/X/comments"}, flagMethod: "GET", wantMethod: "GET", wantPath: "/api/v2/issues/X/comments"},
		{name: "lowercase positional POST with default -X", args: []string{"post", "/api/v2/issues"}, flagMethod: "GET", wantMethod: "POST", wantPath: "/api/v2/issues"},
		{name: "lowercase positional DELETE with default -X", args: []string{"delete", "/api/v2/issues/X"}, flagMethod: "GET", wantMethod: "DELETE", wantPath: "/api/v2/issues/X"},
		{name: "lowercase -X accepted", args: []string{"/api/v2/x"}, flagMethod: "get", flagChanged: true, wantMethod: "GET", wantPath: "/api/v2/x"},
		{name: "identical positional and -X accepted", args: []string{"PATCH", "/x"}, flagMethod: "patch", flagChanged: true, wantMethod: "PATCH", wantPath: "/x"},
		{name: "conflicting positional and -X rejected", args: []string{"GET", "/x"}, flagMethod: "POST", flagChanged: true, wantErr: "conflicting HTTP methods: GET (argument) and POST (-X)"},
		{name: "default -X not treated as conflicting", args: []string{"POST", "/x"}, flagMethod: "GET", flagChanged: false, wantMethod: "POST", wantPath: "/x"},
		{name: "bare method token is not an endpoint", args: []string{"get"}, flagMethod: "GET", wantErr: "missing endpoint after method GET"},
		{name: "non-method first of two args", args: []string{"/a", "/b"}, flagMethod: "GET", wantErr: `invalid HTTP method "/a": expected one of GET, POST, PUT, PATCH, DELETE`},
		{name: "unsupported -X HEAD", args: []string{"/x"}, flagMethod: "head", flagChanged: true, wantErr: "unsupported HTTP method: HEAD"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotMethod, gotPath, err := resolveMethodAndEndpoint(tt.args, tt.flagMethod, tt.flagChanged)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotMethod != tt.wantMethod || gotPath != tt.wantPath {
				t.Fatalf("got (%s, %s), want (%s, %s)", gotMethod, gotPath, tt.wantMethod, tt.wantPath)
			}
		})
	}
}

// Logged failure: fields given after `GET <endpoint>` were sent as form data instead of query.
func TestGETFieldsRouteToQueryWithPositionalMethod(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		flagMethod  string
		flagChanged bool
	}{
		{name: "positional get", args: []string{"get", "/x"}, flagMethod: "GET"},
		{name: "-X get", args: []string{"/x"}, flagMethod: "get", flagChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpMethod, _, err := resolveMethodAndEndpoint(tc.args, tc.flagMethod, tc.flagChanged)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			query, form, err := buildParams(httpMethod, []string{"count=10"}, nil)
			if err != nil {
				t.Fatalf("buildParams: %v", err)
			}
			if query.Get("count") != "10" {
				t.Fatalf("query count = %q, want 10", query.Get("count"))
			}
			if len(form) != 0 {
				t.Fatalf("form = %v, want empty", form)
			}
		})
	}
}

func TestBuildParamsInvalidFieldFormat(t *testing.T) {
	_, _, err := buildParams("GET", []string{"bad"}, nil)
	if err == nil || err.Error() != "invalid field format: bad (expected key=value)" {
		t.Fatalf("error = %v, want invalid field format", err)
	}
}

// PUT must be sent like PATCH, not rejected or routed as GET.
func TestDoRequestPUTSentLikePATCH(t *testing.T) {
	t.Run("form fields", func(t *testing.T) {
		fake := &recordingClient{}
		form := url.Values{"a": {"1"}}
		if _, err := doRequest(context.Background(), fake, "PUT", "/x", nil, form, nil); err != nil {
			t.Fatalf("doRequest: %v", err)
		}
		if fake.method != "PUT" || fake.body != "a=1" || fake.contentType != "application/x-www-form-urlencoded" {
			t.Fatalf("sent method=%s body=%q contentType=%s", fake.method, fake.body, fake.contentType)
		}
	})

	t.Run("JSON body", func(t *testing.T) {
		fake := &recordingClient{}
		body := strings.NewReader(`{"a":1}`)
		if _, err := doRequest(context.Background(), fake, "PUT", "/x", nil, nil, body); err != nil {
			t.Fatalf("doRequest: %v", err)
		}
		if fake.method != "PUT" || fake.contentType != "application/json" {
			t.Fatalf("sent method=%s contentType=%s", fake.method, fake.contentType)
		}
	})
}

// Logged failure class: a mutating method given as a positional argument must still be
// blocked in read-only mode. The transport rejects before any network I/O.
func TestReadOnlyBlocksPositionalMutatingMethods(t *testing.T) {
	t.Setenv("BACKLOG_ACCESS_MODE", "read-only")

	for _, m := range []string{"delete", "post", "put", "patch"} {
		t.Run(m, func(t *testing.T) {
			httpMethod, endpoint, err := resolveMethodAndEndpoint([]string{m, "/api/v2/issues/X"}, "GET", false)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			client := internalapi.NewClient("example.invalid", "", internalapi.WithAPIKey("k"))
			_, err = doRequest(context.Background(), client, httpMethod, endpoint, url.Values{}, url.Values{}, nil)
			want := "HTTP " + strings.ToUpper(m) + " is not allowed in read-only mode"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want it to contain %q", err, want)
			}
		})
	}
}
