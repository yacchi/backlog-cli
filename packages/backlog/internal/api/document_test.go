package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/cache"
)

const (
	docUpdateContentResponse = `{"id":"abc","projectId":1,"title":"T","json":{"type":"doc","content":[]},"plain":"# hi","statusId":1,"emoji":"📄","createdUserId":2,"created":"2025-01-01T00:00:00Z","updatedUserId":3,"updated":"2025-01-02T00:00:00Z"}`
	docUpdateTitleResponse   = `{"id":"abc","projectId":1,"title":"T","json":null,"plain":null,"statusId":1,"emoji":null,"createdUserId":2,"created":"2025-01-01T00:00:00Z","updatedUserId":3,"updated":"2025-01-02T00:00:00Z"}`
	docUpdateCacheKey        = "document:example.backlog.jp:abc"
)

func newDocUpdateTestClient(t *testing.T, server *httptest.Server, opts ...ClientOption) *Client {
	t.Helper()
	client := NewClient("example.backlog.jp", "", append([]ClientOption{WithAPIKey("test")}, opts...)...)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = newRedirectingTransport(t, target)
	return client
}

func docUpdatePtr(s string) *string {
	return &s
}

func docUpdateWriteJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// docUpdateNewCache は GetDocument と同じキーでエントリを事前登録したキャッシュを返す。
func docUpdateNewCache(t *testing.T) *cache.FileCache {
	t.Helper()
	fc, err := cache.NewFileCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := fc.Set(docUpdateCacheKey, DocumentDetail{}, time.Hour); err != nil {
		t.Fatal(err)
	}
	return fc
}

func docUpdateCached(t *testing.T, fc *cache.FileCache) bool {
	t.Helper()
	var v DocumentDetail
	ok, _ := fc.Get(docUpdateCacheKey, &v)
	return ok
}

func TestUpdateDocument(t *testing.T) {
	t.Run("only title is sent and null fields decode", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/api/v2/documents/abc") {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if got := r.PostForm.Get("title"); got != "New" {
				t.Errorf("title = %q, want %q", got, "New")
			}
			if _, ok := r.PostForm["emoji"]; ok {
				t.Errorf("emoji must not be sent: %v", r.PostForm)
			}
			docUpdateWriteJSON(w, http.StatusOK, docUpdateTitleResponse)
		}))
		defer server.Close()

		client := newDocUpdateTestClient(t, server)
		doc, err := client.UpdateDocument(context.Background(), "abc", &UpdateDocumentInput{Title: docUpdatePtr("New")})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if doc.JSON != nil {
			t.Errorf("JSON = %s, want nil", doc.JSON)
		}
		if doc.Plain != "" || doc.Emoji != "" {
			t.Errorf("Plain = %q, Emoji = %q, want empty", doc.Plain, doc.Emoji)
		}
		if doc.ID != "abc" || doc.UpdatedUserID != 3 {
			t.Errorf("unexpected doc: %+v", doc)
		}
	})

	t.Run("explicit empty title and emoji are sent", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			for _, key := range []string{"title", "emoji"} {
				v, ok := r.PostForm[key]
				if !ok || len(v) != 1 || v[0] != "" {
					t.Errorf("%s = %v (present=%v), want single empty value", key, v, ok)
				}
			}
			docUpdateWriteJSON(w, http.StatusOK, docUpdateTitleResponse)
		}))
		defer server.Close()

		client := newDocUpdateTestClient(t, server)
		_, err := client.UpdateDocument(context.Background(), "abc", &UpdateDocumentInput{
			Title: docUpdatePtr(""),
			Emoji: docUpdatePtr(""),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("no fields returns error without request", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			docUpdateWriteJSON(w, http.StatusOK, docUpdateTitleResponse)
		}))
		defer server.Close()

		client := newDocUpdateTestClient(t, server)
		for _, input := range []*UpdateDocumentInput{nil, {}} {
			_, err := client.UpdateDocument(context.Background(), "abc", input)
			if err == nil || err.Error() != "title or emoji is required" {
				t.Errorf("input %+v: err = %v, want %q", input, err, "title or emoji is required")
			}
		}
		if n := requests.Load(); n != 0 {
			t.Errorf("server received %d requests, want 0", n)
		}
	})

	t.Run("cache is invalidated only on success", func(t *testing.T) {
		var status atomic.Int32
		status.Store(http.StatusBadRequest)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if code := int(status.Load()); code != http.StatusOK {
				docUpdateWriteJSON(w, code, `{"errors":[{"message":"bad","code":7,"moreInfo":""}]}`)
				return
			}
			docUpdateWriteJSON(w, http.StatusOK, docUpdateTitleResponse)
		}))
		defer server.Close()

		fc := docUpdateNewCache(t)
		client := newDocUpdateTestClient(t, server, WithCache(fc, time.Hour))
		input := &UpdateDocumentInput{Title: docUpdatePtr("New")}

		if _, err := client.UpdateDocument(context.Background(), "abc", input); err == nil {
			t.Fatal("expected error for 400 response")
		}
		if !docUpdateCached(t, fc) {
			t.Fatal("cache entry must survive a failed update")
		}

		status.Store(http.StatusOK)
		if _, err := client.UpdateDocument(context.Background(), "abc", input); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if docUpdateCached(t, fc) {
			t.Error("cache entry must be invalidated after a successful update")
		}
	})
}

func TestUpdateDocumentContent(t *testing.T) {
	t.Run("sends content and decodes json object", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/api/v2/documents/abc/content") {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if got := r.PostForm.Get("content"); got != "# hi\n" {
				t.Errorf("content = %q, want %q", got, "# hi\n")
			}
			docUpdateWriteJSON(w, http.StatusOK, docUpdateContentResponse)
		}))
		defer server.Close()

		fc := docUpdateNewCache(t)
		client := newDocUpdateTestClient(t, server, WithCache(fc, time.Hour))
		doc, err := client.UpdateDocumentContent(context.Background(), "abc", "# hi\n")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if doc.ID != "abc" || doc.ProjectID != 1 || doc.Title != "T" || doc.Plain != "# hi" ||
			doc.Emoji != "📄" || doc.StatusID != 1 || doc.CreatedUserID != 2 || doc.UpdatedUserID != 3 ||
			doc.Updated != "2025-01-02T00:00:00Z" {
			t.Errorf("unexpected doc: %+v", doc)
		}
		var body map[string]any
		if err := json.Unmarshal(doc.JSON, &body); err != nil {
			t.Fatalf("JSON unmarshal: %v (raw %q)", err, doc.JSON)
		}
		if body["type"] != "doc" {
			t.Errorf("JSON type = %v, want doc", body["type"])
		}
		if docUpdateCached(t, fc) {
			t.Error("cache entry must be invalidated after a successful update")
		}
	})

	t.Run("API error keeps moreInfo and cache", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			docUpdateWriteJSON(w, http.StatusBadRequest,
				`{"errors":[{"message":"Invalid content","code":7,"moreInfo":"unsupported table"}]}`)
		}))
		defer server.Close()

		fc := docUpdateNewCache(t)
		client := newDocUpdateTestClient(t, server, WithCache(fc, time.Hour))
		_, err := client.UpdateDocumentContent(context.Background(), "abc", "| a |")
		if err == nil {
			t.Fatal("expected error")
		}
		apiErr, ok := AsAPIError(err)
		if !ok {
			t.Fatalf("AsAPIError failed for %T: %v", err, err)
		}
		if apiErr.StatusCode != http.StatusBadRequest {
			t.Errorf("StatusCode = %d, want 400", apiErr.StatusCode)
		}
		if !strings.HasSuffix(apiErr.Error(), ": unsupported table") {
			t.Errorf("Error() = %q, want suffix %q", apiErr.Error(), ": unsupported table")
		}
		if !docUpdateCached(t, fc) {
			t.Error("cache entry must survive a failed update")
		}
	})
}

func TestUploadDocumentAttachment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/api/v2/documents/abc/attachments") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusNotFound)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			return
		}
		if n := len(r.MultipartForm.File); n != 1 {
			t.Errorf("file fields = %d, want 1", n)
		}
		files := r.MultipartForm.File["file"]
		if len(files) != 1 {
			t.Errorf("file parts = %d, want 1", len(files))
			return
		}
		if files[0].Filename != "a.txt" {
			t.Errorf("filename = %q, want a.txt", files[0].Filename)
		}
		f, err := files[0].Open()
		if err != nil {
			t.Errorf("open file part: %v", err)
			return
		}
		defer func() { _ = f.Close() }()
		data, _ := io.ReadAll(f)
		if string(data) != "hello" {
			t.Errorf("file body = %q, want hello", data)
		}
		docUpdateWriteJSON(w, http.StatusOK,
			`{"id":10,"name":"a.txt","size":5,"createdUser":{"id":1,"name":"u"},"created":"2025-01-01T00:00:00Z"}`)
	}))
	defer server.Close()

	fc := docUpdateNewCache(t)
	client := newDocUpdateTestClient(t, server, WithCache(fc, time.Hour))
	att, err := client.UploadDocumentAttachment(context.Background(), "abc", "a.txt", strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if att.ID != 10 || att.Name != "a.txt" || att.Size != 5 {
		t.Errorf("unexpected attachment: %+v", att)
	}
	if docUpdateCached(t, fc) {
		t.Error("cache entry must be invalidated after a successful upload")
	}
}

// 実 API の GET /documents/{id} は json を ProseMirror doc のオブジェクトで返す。文字列として定義していた
// ころは本文のあるドキュメントの取得がデコードエラーになっていたため、オブジェクトと null の両方を確認する。
func TestGetDocumentDecodesJSONObject(t *testing.T) {
	tests := []struct {
		name     string
		jsonPart string
		wantNil  bool
	}{
		{name: "object", jsonPart: `{"type":"doc","content":[{"type":"paragraph"}]}`},
		{name: "null", jsonPart: `null`, wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				docUpdateWriteJSON(w, http.StatusOK, `{"id":"abc","projectId":1,"title":"T","plain":"# hi","json":`+tt.jsonPart+`,"statusId":1,"created":"2025-01-01T00:00:00Z"}`)
			}))
			defer server.Close()

			doc, err := newDocUpdateTestClient(t, server).GetDocument(context.Background(), "abc")
			if err != nil {
				t.Fatalf("GetDocument returned error: %v", err)
			}
			if doc.Plain != "# hi" {
				t.Errorf("Plain = %q, want %q", doc.Plain, "# hi")
			}
			if tt.wantNil {
				if doc.JSON != nil {
					t.Errorf("JSON = %s, want nil", doc.JSON)
				}
				return
			}
			var body map[string]any
			if err := json.Unmarshal(doc.JSON, &body); err != nil || body["type"] != "doc" {
				t.Errorf("JSON = %s, want ProseMirror doc object (err %v)", doc.JSON, err)
			}
		})
	}
}

func TestUpdateDocumentContentFallbackAndNoChange(t *testing.T) {
	const body = `{"id":"abc","projectId":1,"title":"T","json":null,"plain":"plain text","statusId":1,"emoji":null,"createdUserId":null,"created":"2025-01-01T00:00:00Z","updatedUserId":null,"updated":null,"code":"NO_CHANGE","markdownIsFallback":true}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		docUpdateWriteJSON(w, http.StatusOK, body)
	}))
	defer server.Close()

	client := newDocUpdateTestClient(t, server)
	doc, err := client.UpdateDocumentContent(context.Background(), "abc", "# hi\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if doc.Code != "NO_CHANGE" || !doc.MarkdownIsFallback {
		t.Errorf("Code = %q, MarkdownIsFallback = %v", doc.Code, doc.MarkdownIsFallback)
	}
	if doc.CreatedUserID != 0 || doc.UpdatedUserID != 0 {
		t.Errorf("user IDs = %d, %d, want 0", doc.CreatedUserID, doc.UpdatedUserID)
	}
}

func TestUpdateDocumentNullUserIDsDecode(t *testing.T) {
	const body = `{"id":"abc","projectId":1,"title":"T","json":null,"plain":null,"statusId":1,"emoji":null,"createdUserId":null,"created":"2025-01-01T00:00:00Z","updatedUserId":null,"updated":null}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		docUpdateWriteJSON(w, http.StatusOK, body)
	}))
	defer server.Close()

	client := newDocUpdateTestClient(t, server)
	doc, err := client.UpdateDocument(context.Background(), "abc", &UpdateDocumentInput{Title: docUpdatePtr("T")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if doc.CreatedUserID != 0 || doc.UpdatedUserID != 0 || doc.Code != "" || doc.MarkdownIsFallback {
		t.Errorf("unexpected doc: %+v", doc)
	}
}
