package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/ogen-go/ogen/validate"
)

func newAPIErrorTestClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	client := NewClient("example.backlog.jp", "", WithAPIKey("test"))
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = newRedirectingTransport(t, target)
	return client
}

func TestAPIErrorErrorMoreInfo(t *testing.T) {
	tests := []struct {
		name string
		err  *APIError
		want string
	}{
		{
			name: "without moreInfo",
			err:  &APIError{StatusCode: 400, Errors: []ErrorDetail{{Message: "m", Code: 7}}},
			want: "Backlog API error: m (code: 7)",
		},
		{
			name: "with moreInfo",
			err:  &APIError{StatusCode: 400, Errors: []ErrorDetail{{Message: "m", Code: 7, MoreInfo: "why"}}},
			want: "Backlog API error: m (code: 7): why",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAsAPIErrorFromOgenClient(t *testing.T) {
	t.Run("backlog error JSON is parsed and not consumed", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"errors":[{"message":"m","code":7,"moreInfo":"why"}]}`)
		}))
		defer server.Close()

		client := newAPIErrorTestClient(t, server)
		_, err := client.GetDocument(context.Background(), "1")
		if err == nil {
			t.Fatal("expected error")
		}
		wrapped := fmt.Errorf("get document: %w", err)

		got, ok := AsAPIError(wrapped)
		if !ok {
			t.Fatalf("AsAPIError(%v) = false", err)
		}
		want := &APIError{StatusCode: 400, Errors: []ErrorDetail{{Message: "m", Code: 7, MoreInfo: "why"}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("AsAPIError() = %#v, want %#v", got, want)
		}

		again, ok := AsAPIError(wrapped)
		if !ok || !reflect.DeepEqual(again, got) {
			t.Fatalf("second AsAPIError() = %#v, %v, want %#v", again, ok, got)
		}
		if msg := got.Error(); msg != "Backlog API error: m (code: 7): why" {
			t.Errorf("Error() = %q", msg)
		}
	})

	t.Run("non-JSON body yields nil Errors", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `<html>bad gateway</html>`)
		}))
		defer server.Close()

		client := newAPIErrorTestClient(t, server)
		_, err := client.GetDocument(context.Background(), "1")
		got, ok := AsAPIError(err)
		if !ok {
			t.Fatalf("AsAPIError(%v) = false", err)
		}
		want := &APIError{StatusCode: 502}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("AsAPIError() = %#v, want %#v", got, want)
		}
		if msg := got.Error(); msg != "Backlog API error: status 502" {
			t.Errorf("Error() = %q", msg)
		}
	})
}

func TestAsAPIErrorDirect(t *testing.T) {
	orig := &APIError{StatusCode: 403}
	if got, ok := AsAPIError(fmt.Errorf("x: %w", orig)); !ok || got != orig {
		t.Errorf("AsAPIError(wrapped *APIError) = %p, %v, want %p, true", got, ok, orig)
	}
	if got, ok := AsAPIError(nil); ok || got != nil {
		t.Errorf("AsAPIError(nil) = %v, %v", got, ok)
	}
	if got, ok := AsAPIError(errors.New("boom")); ok || got != nil {
		t.Errorf("AsAPIError(boom) = %v, %v", got, ok)
	}
	got, ok := AsAPIError(&validate.UnexpectedStatusCodeError{StatusCode: 500})
	if !ok || !reflect.DeepEqual(got, &APIError{StatusCode: 500}) {
		t.Errorf("AsAPIError(nil payload) = %#v, %v", got, ok)
	}
}

type apiErrorSentinelBody struct {
	io.Reader
	closed bool
}

func (b *apiErrorSentinelBody) Close() error {
	b.closed = true
	return nil
}

func TestErrorBufferingClientDo(t *testing.T) {
	newClient := func(status int, body *apiErrorSentinelBody) *errorBufferingClient {
		return &errorBufferingClient{base: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: body, Header: http.Header{}, Request: req}, nil
		})}}
	}

	t.Run("2xx passes through untouched", func(t *testing.T) {
		sentinel := &apiErrorSentinelBody{Reader: strings.NewReader("stream")}
		req, _ := http.NewRequest(http.MethodGet, "https://example.backlog.jp/x", nil)
		resp, err := newClient(http.StatusOK, sentinel).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Body != io.ReadCloser(sentinel) {
			t.Fatalf("2xx body was replaced: %T", resp.Body)
		}
		if sentinel.closed {
			t.Fatal("2xx body was closed")
		}
	})

	t.Run("non-2xx body is buffered", func(t *testing.T) {
		sentinel := &apiErrorSentinelBody{Reader: strings.NewReader("not found")}
		req, _ := http.NewRequest(http.MethodGet, "https://example.backlog.jp/x", nil)
		resp, err := newClient(http.StatusNotFound, sentinel).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.Body.(*errorBody); !ok {
			t.Fatalf("body type = %T, want *errorBody", resp.Body)
		}
		if !sentinel.closed {
			t.Fatal("original body was not closed")
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "not found" {
			t.Fatalf("body = %q", data)
		}
	})
}
