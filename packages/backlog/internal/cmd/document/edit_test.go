package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
)

const (
	editTestNoChangesMsg = "no changes specified. Use --title, --emoji, --content, --content-file, --patch, --append, or --prepend"
	editTestCombineMsg   = "--patch/--append/--prepend cannot be combined with --content/--content-file (use --safe for safe full replacement)"
	editTestEmptyMsg     = "empty content: refusing to clear the document body"
)

func TestEditValidateFlags(t *testing.T) {
	tests := []struct {
		name                               string
		titleOrEmoji, content, patch, safe bool
		want                               string
	}{
		{name: "nothing", want: editTestNoChangesMsg},
		{name: "title only", titleOrEmoji: true},
		{name: "safe only", safe: true},
		{name: "content only", content: true},
		{name: "patch only", patch: true},
		{name: "patch with content", content: true, patch: true, want: editTestCombineMsg},
		{name: "patch with content and safe", content: true, patch: true, safe: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := editValidateFlags(tt.titleOrEmoji, tt.content, tt.patch, tt.safe)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tt.want {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestEditValidateDirectContent(t *testing.T) {
	tests := []struct {
		content string
		wantErr bool
	}{
		{content: "", wantErr: true},
		{content: " \n\t", wantErr: true},
		{content: "x"},
	}
	for _, tt := range tests {
		err := editValidateDirectContent(tt.content)
		if tt.wantErr {
			if err == nil || err.Error() != editTestEmptyMsg {
				t.Errorf("content %q: got %v, want %q", tt.content, err, editTestEmptyMsg)
			}
		} else if err != nil {
			t.Errorf("content %q: unexpected error: %v", tt.content, err)
		}
	}
}

func newEditTestFlagSet(t *testing.T, args ...string) *pflag.FlagSet {
	t.Helper()
	fs := pflag.NewFlagSet("edit", pflag.ContinueOnError)
	fs.StringP("title", "t", "", "")
	fs.String("emoji", "", "")
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parse: %v", err)
	}
	return fs
}

func TestEditTitleInput(t *testing.T) {
	t.Run("empty title is sent", func(t *testing.T) {
		in := editTitleInput(newEditTestFlagSet(t, "--title="))
		if in == nil || in.Title == nil || *in.Title != "" {
			t.Fatalf("want Title pointer to empty string, got %+v", in)
		}
		if in.Emoji != nil {
			t.Fatalf("Emoji should be nil, got %q", *in.Emoji)
		}
	})
	t.Run("emoji only", func(t *testing.T) {
		in := editTitleInput(newEditTestFlagSet(t, "--emoji", "📘"))
		if in == nil || in.Emoji == nil || *in.Emoji != "📘" {
			t.Fatalf("want Emoji 📘, got %+v", in)
		}
		if in.Title != nil {
			t.Fatalf("Title should be nil, got %q", *in.Title)
		}
	})
	t.Run("empty emoji is sent", func(t *testing.T) {
		in := editTitleInput(newEditTestFlagSet(t, "--emoji", ""))
		if in == nil || in.Emoji == nil || *in.Emoji != "" {
			t.Fatalf("want Emoji pointer to empty string, got %+v", in)
		}
	})
	t.Run("none", func(t *testing.T) {
		if in := editTitleInput(newEditTestFlagSet(t)); in != nil {
			t.Fatalf("want nil, got %+v", in)
		}
	})
}

type editFakeClient struct {
	calls []string

	contentDoc *api.UpdatedDocument
	contentErr error
	safeResult *api.SafeUpdateDocumentResult
	safeErr    error
	titleDoc   *api.UpdatedDocument
	titleErr   error

	gotContent string
	gotTitle   *api.UpdateDocumentInput
}

func (f *editFakeClient) UpdateDocument(_ context.Context, _ string, input *api.UpdateDocumentInput) (*api.UpdatedDocument, error) {
	f.calls = append(f.calls, "title")
	f.gotTitle = input
	return f.titleDoc, f.titleErr
}

func (f *editFakeClient) UpdateDocumentContent(_ context.Context, _ string, content string) (*api.UpdatedDocument, error) {
	f.calls = append(f.calls, "content")
	f.gotContent = content
	return f.contentDoc, f.contentErr
}

func (f *editFakeClient) SafeUpdateDocumentContent(_ context.Context, _ string, _ func(string) (string, error)) (*api.SafeUpdateDocumentResult, error) {
	f.calls = append(f.calls, "safe")
	return f.safeResult, f.safeErr
}

func editTestStr(s string) *string { return &s }

func editTestIdentityPatch(s string) (string, error) { return s, nil }

func TestEditApply_ContentThenTitle(t *testing.T) {
	client := &editFakeClient{
		contentDoc: &api.UpdatedDocument{ID: "d1", Title: "old"},
		titleDoc:   &api.UpdatedDocument{ID: "d1", Title: "T"},
	}
	plan := editPlan{direct: true, content: "# A", titleInput: &api.UpdateDocumentInput{Title: editTestStr("T")}}
	var errOut bytes.Buffer

	doc, merged, err := editApply(context.Background(), client, "d1", plan, &errOut)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.Join(client.calls, ","); got != "content,title" {
		t.Fatalf("calls = %s, want content,title", got)
	}
	if client.gotContent != "# A" {
		t.Fatalf("content = %q", client.gotContent)
	}
	if doc != client.titleDoc || merged {
		t.Fatalf("want title result and merged=false, got %+v merged=%v", doc, merged)
	}
}

func TestEditApply_TitleFailsAfterContent(t *testing.T) {
	errX := errors.New("boom")
	client := &editFakeClient{
		contentDoc: &api.UpdatedDocument{ID: "d1"},
		titleErr:   errX,
	}
	plan := editPlan{direct: true, content: "# A", titleInput: &api.UpdateDocumentInput{Title: editTestStr("T")}}
	var errOut bytes.Buffer

	_, _, err := editApply(context.Background(), client, "d1", plan, &errOut)
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.HasPrefix(err.Error(), "content updated but failed to update title/emoji: ") {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(err, errX) {
		t.Fatalf("cause lost: %v", err)
	}
	if !strings.Contains(errOut.String(), "document content was updated, but updating the title/emoji failed") {
		t.Fatalf("errOut = %q", errOut.String())
	}
}

func TestEditApply_TitleOnlyFails(t *testing.T) {
	errX := errors.New("boom")
	client := &editFakeClient{titleErr: errX}
	plan := editPlan{titleInput: &api.UpdateDocumentInput{Emoji: editTestStr("")}}
	var errOut bytes.Buffer

	_, _, err := editApply(context.Background(), client, "d1", plan, &errOut)
	if err == nil || !strings.HasPrefix(err.Error(), "failed to update document: ") || !errors.Is(err, errX) {
		t.Fatalf("err = %v", err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("errOut should be empty, got %q", errOut.String())
	}
	if got := strings.Join(client.calls, ","); got != "title" {
		t.Fatalf("calls = %s, want title", got)
	}
}

func TestEditApply_ContentFailsSkipsTitle(t *testing.T) {
	errX := errors.New("lossy markdown")
	client := &editFakeClient{contentErr: errX}
	plan := editPlan{direct: true, content: "# A", titleInput: &api.UpdateDocumentInput{Title: editTestStr("T")}}

	_, _, err := editApply(context.Background(), client, "d1", plan, &bytes.Buffer{})
	if err == nil || !strings.HasPrefix(err.Error(), "failed to update document content: ") || !errors.Is(err, errX) {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(client.calls, ","); got != "content" {
		t.Fatalf("calls = %s, want content", got)
	}
}

func TestEditApply_ConflictNotWrappedAndSkipsTitle(t *testing.T) {
	client := &editFakeClient{safeErr: &api.ConflictError{}}
	plan := editPlan{patchFn: editTestIdentityPatch, titleInput: &api.UpdateDocumentInput{Title: editTestStr("T")}}
	var errOut bytes.Buffer

	_, _, err := editApply(context.Background(), client, "d1", plan, &errOut)
	var conflictErr *api.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("want ConflictError, got %v", err)
	}
	if strings.HasPrefix(err.Error(), "failed to") {
		t.Fatalf("conflict error should not be wrapped: %v", err)
	}
	if !strings.Contains(errOut.String(), "✗") || !strings.Contains(errOut.String(), "Hint: resolve the conflict manually") {
		t.Fatalf("errOut = %q", errOut.String())
	}
	if got := strings.Join(client.calls, ","); got != "safe" {
		t.Fatalf("calls = %s, want safe", got)
	}
}

func TestEditApply_SafeMerged(t *testing.T) {
	d := &api.UpdatedDocument{ID: "d1", Title: "Doc"}
	client := &editFakeClient{safeResult: &api.SafeUpdateDocumentResult{Document: d, Merged: true}}

	doc, merged, err := editApply(context.Background(), client, "d1", editPlan{patchFn: editTestIdentityPatch}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if doc != d || !merged {
		t.Fatalf("got %+v merged=%v", doc, merged)
	}
}

func TestEditPrintResult(t *testing.T) {
	d := &api.UpdatedDocument{ID: "abc123", Title: "Doc"}

	t.Run("text merged", func(t *testing.T) {
		var out bytes.Buffer
		if err := editPrintResult(&out, &config.ResolvedProfile{Space: "sp.backlog.jp"}, d, true); err != nil {
			t.Fatal(err)
		}
		s := out.String()
		if !strings.Contains(s, "Document updated (auto-merged): Doc (ID: abc123)") {
			t.Fatalf("out = %q", s)
		}
		if !strings.Contains(s, "https://sp.backlog.jp/document/abc123") {
			t.Fatalf("out = %q", s)
		}
	})
	t.Run("json", func(t *testing.T) {
		var out bytes.Buffer
		if err := editPrintResult(&out, &config.ResolvedProfile{Output: "json", Space: "sp.backlog.jp"}, d, false); err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("invalid json %q: %v", out.String(), err)
		}
		if got["id"] != "abc123" {
			t.Fatalf("id = %v", got["id"])
		}
	})
	t.Run("json jq", func(t *testing.T) {
		var out bytes.Buffer
		if err := editPrintResult(&out, &config.ResolvedProfile{Output: "json", JQ: ".id", Space: "sp.backlog.jp"}, d, false); err != nil {
			t.Fatal(err)
		}
		if out.String() != "abc123\n" {
			t.Fatalf("out = %q, want %q", out.String(), "abc123\n")
		}
	})
}

func TestEditApply_NoChangeNoteBeforeTitleUpdate(t *testing.T) {
	client := &editFakeClient{
		contentDoc: &api.UpdatedDocument{ID: "d1", Code: "NO_CHANGE"},
		titleDoc:   &api.UpdatedDocument{ID: "d1", Title: "T"},
	}
	plan := editPlan{direct: true, content: "# A", titleInput: &api.UpdateDocumentInput{Title: editTestStr("T")}}
	var errOut bytes.Buffer

	doc, _, err := editApply(context.Background(), client, "d1", plan, &errOut)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if doc != client.titleDoc {
		t.Fatalf("want title result, got %+v", doc)
	}
	want := "! document content was not updated (NO_CHANGE); updating title/emoji\n"
	if !strings.Contains(errOut.String(), want) {
		t.Fatalf("errOut = %q, want to contain %q", errOut.String(), want)
	}
}

func TestEditPrintResult_NoChange(t *testing.T) {
	d := &api.UpdatedDocument{ID: "abc123", Title: "Doc", Code: "NO_CHANGE"}
	var out bytes.Buffer
	if err := editPrintResult(&out, &config.ResolvedProfile{Space: "sp.backlog.jp"}, d, false); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if strings.Contains(s, "✓ Document updated") {
		t.Fatalf("out = %q", s)
	}
	if !strings.Contains(s, "Document not updated (NO_CHANGE): Doc (ID: abc123)") {
		t.Fatalf("out = %q", s)
	}
	if !strings.Contains(s, "https://sp.backlog.jp/document/abc123") {
		t.Fatalf("out = %q", s)
	}
}
