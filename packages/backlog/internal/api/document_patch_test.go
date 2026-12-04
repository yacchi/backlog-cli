package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/cache"
)

func newDocSafeTestClient(t *testing.T, server *httptest.Server, opts ...ClientOption) *Client {
	t.Helper()
	client := NewClient("example.backlog.jp", "", append([]ClientOption{WithAPIKey("test")}, opts...)...)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = newRedirectingTransport(t, target)
	return client
}

const docSafeResponseA = `{"id":"DOC1","projectId":10,"title":"T","emoji":"x","statusId":1,"plain":"line1\nline2\nline3\nline4\nline5","createdUser":{"id":5,"name":"alice"},"created":"2026-01-01T00:00:00Z","updatedUser":{"id":6,"name":"bob"},"updated":"2026-01-02T00:00:00Z"}`

const docSafeResponseAChanged = `{"id":"DOC1","projectId":10,"title":"T","emoji":"x","statusId":1,"plain":"line1\nline2\nline3\nline4\nCHANGED5","createdUser":{"id":5,"name":"alice"},"created":"2026-01-01T00:00:00Z","updatedUser":{"id":6,"name":"bob"},"updated":"2026-01-02T12:00:00Z"}`

const docSafeResponseANilUser = `{"id":"DOC1","projectId":10,"title":"T","emoji":"x","statusId":1,"plain":"line1\nline2\nline3\nline4\nline5","createdUser":{"id":5,"name":"alice"},"created":"2026-01-01T00:00:00Z","updatedUser":null,"updated":"2026-01-02T00:00:00Z"}`

// docSafeServer は GET 応答を呼び出し順に返し、GET/PATCH の回数と PATCH の content を記録する。
type docSafeServer struct {
	mu           sync.Mutex
	gets         []string // n 回目の GET 応答（要素数を超えたら最後の要素を返す）
	getCount     int
	patchCount   int
	patchContent string
}

func (s *docSafeServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/documents/DOC1"):
			body := s.gets[min(s.getCount, len(s.gets)-1)]
			s.getCount++
			_, _ = io.WriteString(w, body)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/documents/DOC1/content"):
			s.patchCount++
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			s.patchContent = r.PostForm.Get("content")
			plain, _ := json.Marshal(s.patchContent)
			_, _ = io.WriteString(w, `{"id":"DOC1","projectId":10,"title":"T","plain":`+string(plain)+`,"statusId":1,"emoji":"x","createdUserId":5,"created":"2026-01-01T00:00:00Z","updatedUserId":6,"updated":"2026-01-03T00:00:00Z"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func docSafeChangeLine1(current string) (string, error) {
	return strings.Replace(current, "line1", "CHANGED1", 1), nil
}

func TestSafeUpdateDocumentContent(t *testing.T) {
	t.Run("unchanged remote bypasses cache and writes patched content", func(t *testing.T) {
		s := &docSafeServer{gets: []string{docSafeResponseA}}
		server := httptest.NewServer(s.handler(t))
		defer server.Close()

		fc, err := cache.NewFileCache(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		stale := &DocumentDetail{Document: Document{ID: "DOC1", Updated: "2026-01-02T00:00:00Z"}, Plain: "stale"}
		if err := fc.Set("document:example.backlog.jp:DOC1", stale, time.Hour); err != nil {
			t.Fatal(err)
		}

		client := newDocSafeTestClient(t, server, WithCache(fc, time.Hour))
		res, err := client.SafeUpdateDocumentContent(context.Background(), "DOC1", docSafeChangeLine1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.getCount != 2 || s.patchCount != 1 {
			t.Fatalf("GET=%d PATCH=%d, want GET=2 PATCH=1", s.getCount, s.patchCount)
		}
		if want := "CHANGED1\nline2\nline3\nline4\nline5"; s.patchContent != want {
			t.Errorf("PATCH content = %q, want %q", s.patchContent, want)
		}
		if res.Merged {
			t.Error("Merged = true, want false")
		}
		if res.Document.Updated != "2026-01-03T00:00:00Z" {
			t.Errorf("Document.Updated = %q, want 2026-01-03T00:00:00Z", res.Document.Updated)
		}
	})

	t.Run("remote change between reads is merged", func(t *testing.T) {
		s := &docSafeServer{gets: []string{docSafeResponseA, docSafeResponseAChanged}}
		server := httptest.NewServer(s.handler(t))
		defer server.Close()

		client := newDocSafeTestClient(t, server)
		res, err := client.SafeUpdateDocumentContent(context.Background(), "DOC1", docSafeChangeLine1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.patchCount != 1 {
			t.Fatalf("PATCH=%d, want 1", s.patchCount)
		}
		if want := "CHANGED1\nline2\nline3\nline4\nCHANGED5"; s.patchContent != want {
			t.Errorf("PATCH content = %q, want %q", s.patchContent, want)
		}
		if !res.Merged {
			t.Error("Merged = false, want true")
		}
	})

	t.Run("no-op patch with nil updatedUser does not write", func(t *testing.T) {
		s := &docSafeServer{gets: []string{docSafeResponseANilUser}}
		server := httptest.NewServer(s.handler(t))
		defer server.Close()

		client := newDocSafeTestClient(t, server)
		res, err := client.SafeUpdateDocumentContent(context.Background(), "DOC1", func(current string) (string, error) {
			return current, nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.getCount != 1 || s.patchCount != 0 {
			t.Fatalf("GET=%d PATCH=%d, want GET=1 PATCH=0", s.getCount, s.patchCount)
		}
		want := &UpdatedDocument{
			ID:            "DOC1",
			ProjectID:     10,
			Title:         "T",
			Emoji:         "x",
			StatusID:      1,
			Plain:         "line1\nline2\nline3\nline4\nline5",
			CreatedUserID: 5,
			Created:       "2026-01-01T00:00:00Z",
			UpdatedUserID: 0,
			Updated:       "2026-01-02T00:00:00Z",
		}
		if !reflect.DeepEqual(res.Document, want) {
			t.Errorf("Document = %+v, want %+v", res.Document, want)
		}
		if res.Merged {
			t.Error("Merged = true, want false")
		}
	})
}
