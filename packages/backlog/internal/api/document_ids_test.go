package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGetUserActivitiesAcceptsStringAndIntegerContentID(t *testing.T) {
	body := `[{"id":1,"type":2,"project":{"id":9,"projectKey":"PROJ"},"content":{"id":100,"key_id":5,"summary":"issue"},"created":"2026-05-27T01:02:03Z"},{"id":2,"type":32,"project":{"id":9,"projectKey":"PROJ"},"content":{"id":"01a1e849bec476a781ba6d226aed0e98","summary":"doc"},"created":"2026-05-27T01:02:03Z"}]`

	client := NewClient("example.backlog.jp", "", WithAPIKey("test"))
	client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	activities, err := client.GetUserActivities(context.Background(), &ActivityListOptions{UserID: 123})
	if err != nil {
		t.Fatalf("GetUserActivities returned error: %v", err)
	}
	if len(activities) != 2 {
		t.Fatalf("got %d activities, want 2", len(activities))
	}

	raw, err := json.Marshal(activities)
	if err != nil {
		t.Fatalf("json.Marshal returned error: %v", err)
	}
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal returned error: %v", err)
	}

	if id := got[0]["content"].(map[string]any)["id"]; id != float64(100) {
		t.Errorf("issue content.id = %#v, want 100", id)
	}
	if id := got[1]["content"].(map[string]any)["id"]; id != "01a1e849bec476a781ba6d226aed0e98" {
		t.Errorf("document content.id = %#v, want the hex string", id)
	}
}

func TestGetDocumentCommentsAcceptsFlexibleIDs(t *testing.T) {
	body := `[{"id":"abc","documentId":"D1"},{"id":123,"documentId":"D1"},{"id":null,"documentId":"D1"},{"documentId":"D1"}]`

	client := NewClient("example.backlog.jp", "", WithAPIKey("test"))
	client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	comments, err := client.GetDocumentComments(context.Background(), "D1")
	if err != nil {
		t.Fatalf("GetDocumentComments returned error: %v", err)
	}

	want := []string{"abc", "123", "", ""}
	if len(comments) != len(want) {
		t.Fatalf("got %d comments, want %d", len(comments), len(want))
	}
	for i, w := range want {
		if comments[i].ID != w {
			t.Errorf("comments[%d].ID = %q, want %q", i, comments[i].ID, w)
		}
	}
}
