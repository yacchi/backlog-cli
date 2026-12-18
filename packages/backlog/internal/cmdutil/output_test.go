package cmdutil

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

const testWebURL = "https://example.backlog.com/view/PROJ-1"

func disableColorForTest(t *testing.T) {
	t.Helper()
	prev := ui.IsColorEnabled()
	ui.SetColorEnabled(false)
	t.Cleanup(func() { ui.SetColorEnabled(prev) })
}

func TestOutputJSONFromProfileTo(t *testing.T) {
	disableColorForTest(t)

	data := map[string]any{"id": 1, "name": "a", "x": 2}

	tests := []struct {
		name    string
		data    any
		profile *config.ResolvedProfile
		want    string
		wantErr string
	}{
		{
			name: "nil profile prints pretty JSON",
			data: data,
			want: "{\n  \"id\": 1,\n  \"name\": \"a\",\n  \"x\": 2\n}\n",
		},
		{
			name:    "json fields filter keys",
			data:    data,
			profile: &config.ResolvedProfile{JSONFields: "id,name"},
			want:    "{\n  \"id\": 1,\n  \"name\": \"a\"\n}\n",
		},
		{
			name:    "jq filter",
			data:    data,
			profile: &config.ResolvedProfile{JQ: ".name"},
			want:    "a\n",
		},
		{
			name:    "template",
			data:    data,
			profile: &config.ResolvedProfile{Template: "{{.name}}"},
			want:    "a\n",
		},
		{
			name:    "template takes precedence over jq",
			data:    data,
			profile: &config.ResolvedProfile{JQ: ".id", Template: "{{.name}}"},
			want:    "a\n",
		},
		{
			name:    "nil slice prints empty array",
			data:    []string(nil),
			profile: &config.ResolvedProfile{Output: "json"},
			want:    "[]\n",
		},
		{
			name:    "invalid template",
			data:    data,
			profile: &config.ResolvedProfile{Template: "{{"},
			wantErr: "invalid template",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := OutputJSONFromProfileTo(&buf, tt.data, tt.profile)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOpenWebURLMCPMode(t *testing.T) {
	tests := []struct {
		name    string
		profile *config.ResolvedProfile
		want    string
	}{
		{name: "nil profile", profile: nil, want: testWebURL + "\n"},
		{name: "table output", profile: &config.ResolvedProfile{Output: "table"}, want: testWebURL + "\n"},
		{name: "json output", profile: &config.ResolvedProfile{Output: "json"}, want: "{\n  \"url\": \"" + testWebURL + "\"\n}\n"},
		{name: "json with fields", profile: &config.ResolvedProfile{Output: "json", JSONFields: "url"}, want: "{\n  \"url\": \"" + testWebURL + "\"\n}\n"},
		{name: "jq", profile: &config.ResolvedProfile{JQ: ".url"}, want: testWebURL + "\n"},
		{name: "template", profile: &config.ResolvedProfile{Template: "{{.url}}"}, want: testWebURL + "\n"},
	}

	t.Setenv("BACKLOG_MCP_MODE", "1")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			prev := openBrowser
			openBrowser = func(string) error {
				called = true
				return nil
			}
			t.Cleanup(func() { openBrowser = prev })
			disableColorForTest(t)

			var buf bytes.Buffer
			if err := OpenWebURL(&buf, tt.profile, testWebURL); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if called {
				t.Error("browser must not be launched in MCP mode")
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOpenWebURLNonMCPMode(t *testing.T) {
	errBoom := errors.New("boom")

	tests := []struct {
		name    string
		mode    string
		profile *config.ResolvedProfile
		openErr error
	}{
		{name: "empty mode nil profile", mode: "", profile: nil},
		{name: "empty mode json profile", mode: "", profile: &config.ResolvedProfile{Output: "json"}},
		{name: "mode 0 nil profile", mode: "0", profile: nil},
		{name: "opener error is returned", mode: "", profile: nil, openErr: errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BACKLOG_MCP_MODE", tt.mode)

			calls := 0
			var gotURL string
			prev := openBrowser
			openBrowser = func(u string) error {
				calls++
				gotURL = u
				return tt.openErr
			}
			t.Cleanup(func() { openBrowser = prev })

			var buf bytes.Buffer
			err := OpenWebURL(&buf, tt.profile, testWebURL)

			if calls != 1 {
				t.Fatalf("opener called %d times, want 1", calls)
			}
			if gotURL != testWebURL {
				t.Errorf("opener url = %q, want %q", gotURL, testWebURL)
			}
			if buf.Len() != 0 {
				t.Errorf("output = %q, want empty", buf.String())
			}
			if tt.openErr != nil {
				if !errors.Is(err, tt.openErr) {
					t.Errorf("error = %v, want %v", err, tt.openErr)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}
