package document

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

type attachmentUploadFake struct {
	names  []string
	failOn map[string]bool
}

func (f *attachmentUploadFake) UploadDocumentAttachment(_ context.Context, _, filename string, r io.Reader) (*api.Attachment, error) {
	_, _ = io.ReadAll(r)
	f.names = append(f.names, filename)
	if f.failOn[filename] {
		return nil, errors.New("api error")
	}
	return &api.Attachment{ID: len(f.names), Name: filename}, nil
}

func attachmentUploadWrite(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAttachmentUploadFiles_ContinuesAfterFailure(t *testing.T) {
	dir := t.TempDir()
	a := attachmentUploadWrite(t, filepath.Join(dir, "a.txt"))
	b := attachmentUploadWrite(t, filepath.Join(dir, "sub", "b.txt"))
	missing := filepath.Join(dir, "missing.txt")
	fake := &attachmentUploadFake{failOn: map[string]bool{"a.txt": true}}

	var stdout, stderr bytes.Buffer
	results, failed := attachmentUploadFiles(context.Background(), fake, "01H", []string{a, missing, b}, &stdout, &stderr, false)

	if !failed {
		t.Error("failed should be true")
	}
	if len(results) != 1 || results[0].Name != "b.txt" {
		t.Errorf("results = %+v", results)
	}
	if strings.Join(fake.names, ",") != "a.txt,b.txt" {
		t.Errorf("names = %v (want base names, missing file skipped)", fake.names)
	}
	if !strings.Contains(stderr.String(), "✗ "+a+": api error") || !strings.Contains(stderr.String(), "✗ "+missing+": ") {
		t.Errorf("stderr = %q", stderr.String())
	}
	if stdout.String() != "✓ Attached b.txt (ID: 2)\n" {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestAttachmentUploadFiles_JSONModeAllFail(t *testing.T) {
	dir := t.TempDir()
	a := attachmentUploadWrite(t, filepath.Join(dir, "a.txt"))
	fake := &attachmentUploadFake{failOn: map[string]bool{"a.txt": true}}

	var stdout, stderr bytes.Buffer
	results, failed := attachmentUploadFiles(context.Background(), fake, "01H", []string{a}, &stdout, &stderr, true)

	if !failed {
		t.Error("failed should be true")
	}
	if results == nil || len(results) != 0 {
		t.Errorf("results should be empty non-nil slice, got %#v", results)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout should be empty in json mode, got %q", stdout.String())
	}
}

func TestAttachmentUploadFiles_JSONModeNoProgress(t *testing.T) {
	dir := t.TempDir()
	a := attachmentUploadWrite(t, filepath.Join(dir, "a.txt"))
	fake := &attachmentUploadFake{}

	var stdout, stderr bytes.Buffer
	results, failed := attachmentUploadFiles(context.Background(), fake, "01H", []string{a}, &stdout, &stderr, true)

	if failed || len(results) != 1 {
		t.Errorf("results=%+v failed=%v", results, failed)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q", stdout.String())
	}
}
