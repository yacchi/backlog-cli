package api

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const (
	safeUpdateTestBase     = "a\nb\nc\nd\ne\n"
	safeUpdateTestUpdated  = "2024-01-01T00:00:00Z"
	safeUpdateTestUpdated2 = "2024-01-02T00:00:00Z"
)

var safeUpdateTestErr = errors.New("boom")

// safeUpdateTestReadStub は i 回目の呼び出しで states[i]（errs[i] が非 nil ならそのエラー）を返す read を提供する。
type safeUpdateTestReadStub struct {
	states []rmwState[string]
	errs   []error
	calls  int
}

func safeUpdateTestReader(states ...rmwState[string]) *safeUpdateTestReadStub {
	return &safeUpdateTestReadStub{states: states, errs: make([]error, len(states))}
}

func (r *safeUpdateTestReadStub) read(_ context.Context) (rmwState[string], error) {
	i := r.calls
	r.calls++
	if i >= len(r.states) {
		return rmwState[string]{}, errors.New("unexpected read")
	}
	if r.errs[i] != nil {
		return rmwState[string]{}, r.errs[i]
	}
	return r.states[i], nil
}

// safeUpdateTestWriteStub は受け取った内容と呼び出し回数を記録する write を提供する。
type safeUpdateTestWriteStub struct {
	got   string
	calls int
	err   error
}

func (w *safeUpdateTestWriteStub) write(_ context.Context, content string) (string, error) {
	w.calls++
	w.got = content
	if w.err != nil {
		return "", w.err
	}
	return "written:" + content, nil
}

func safeUpdateTestState(content, updated, by string) rmwState[string] {
	return rmwState[string]{Value: "value:" + content, Content: content, Updated: updated, UpdatedBy: by}
}

func safeUpdateTestPatch(out string) func(string) (string, error) {
	return func(string) (string, error) { return out, nil }
}

func TestSafeUpdate_NoOp(t *testing.T) {
	r := safeUpdateTestReader(safeUpdateTestState(safeUpdateTestBase, safeUpdateTestUpdated, ""))
	w := &safeUpdateTestWriteStub{}
	got, merged, err := safeUpdate(context.Background(), "wiki", r.read,
		func(s string) (string, error) { return s, nil }, w.write)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "value:"+safeUpdateTestBase || merged {
		t.Errorf("got (%q, %v), want first read value and merged=false", got, merged)
	}
	if r.calls != 1 || w.calls != 0 {
		t.Errorf("reads=%d writes=%d, want 1 and 0", r.calls, w.calls)
	}
}

func TestSafeUpdate_WritePaths(t *testing.T) {
	ours := "A\nb\nc\nd\ne\n"
	tests := []struct {
		name       string
		second     rmwState[string]
		wantWrite  string
		wantMerged bool
	}{
		{
			name:       "unchanged remote writes directly",
			second:     safeUpdateTestState(safeUpdateTestBase, safeUpdateTestUpdated, ""),
			wantWrite:  ours,
			wantMerged: false,
		},
		{
			name:       "only Updated changed takes merge path",
			second:     safeUpdateTestState(safeUpdateTestBase, safeUpdateTestUpdated2, ""),
			wantWrite:  ours,
			wantMerged: true,
		},
		{
			name:       "only content changed merges cleanly",
			second:     safeUpdateTestState("a\nb\nc\nd\nE\n", safeUpdateTestUpdated, ""),
			wantWrite:  "A\nb\nc\nd\nE\n",
			wantMerged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := safeUpdateTestReader(safeUpdateTestState(safeUpdateTestBase, safeUpdateTestUpdated, ""), tt.second)
			w := &safeUpdateTestWriteStub{}
			got, merged, err := safeUpdate(context.Background(), "wiki", r.read, safeUpdateTestPatch(ours), w.write)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if w.got != tt.wantWrite {
				t.Errorf("write got %q, want %q", w.got, tt.wantWrite)
			}
			if got != "written:"+tt.wantWrite {
				t.Errorf("result %q, want %q", got, "written:"+tt.wantWrite)
			}
			if merged != tt.wantMerged {
				t.Errorf("merged=%v, want %v", merged, tt.wantMerged)
			}
			if r.calls != 2 || w.calls != 1 {
				t.Errorf("reads=%d writes=%d, want 2 and 1", r.calls, w.calls)
			}
		})
	}
}

func TestSafeUpdate_Conflict(t *testing.T) {
	ours := "X\nb\nc\nd\ne\n"
	theirs := "Y\nb\nc\nd\ne\n"
	r := safeUpdateTestReader(
		safeUpdateTestState(safeUpdateTestBase, safeUpdateTestUpdated, "alice"),
		safeUpdateTestState(theirs, safeUpdateTestUpdated2, "bob"),
	)
	w := &safeUpdateTestWriteStub{}
	got, merged, err := safeUpdate(context.Background(), "wiki", r.read, safeUpdateTestPatch(ours), w.write)
	var ce *ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("want *ConflictError, got %v", err)
	}
	if ce.UpdatedBy != "bob" {
		t.Errorf("UpdatedBy=%q, want bob", ce.UpdatedBy)
	}
	if ce.Base != safeUpdateTestBase || ce.Ours != ours || ce.Theirs != theirs {
		t.Errorf("Base/Ours/Theirs = %q/%q/%q", ce.Base, ce.Ours, ce.Theirs)
	}
	if len(ce.Conflicts) != 1 {
		t.Errorf("len(Conflicts)=%d, want 1", len(ce.Conflicts))
	}
	if !strings.Contains(ce.MergedText, "<<<<<<< ours") {
		t.Errorf("MergedText lacks conflict marker: %q", ce.MergedText)
	}
	if got != "" || merged {
		t.Errorf("got (%q, %v), want zero values", got, merged)
	}
	if w.calls != 0 {
		t.Errorf("writes=%d, want 0", w.calls)
	}
}

func TestSafeUpdate_Errors(t *testing.T) {
	base := safeUpdateTestState(safeUpdateTestBase, safeUpdateTestUpdated, "")
	ours := "A\nb\nc\nd\ne\n"

	for _, resource := range []string{"wiki", "issue"} {
		t.Run("first read fails/"+resource, func(t *testing.T) {
			r := safeUpdateTestReader(base)
			r.errs[0] = safeUpdateTestErr
			w := &safeUpdateTestWriteStub{}
			patchCalled := false
			_, _, err := safeUpdate(context.Background(), resource, r.read,
				func(string) (string, error) { patchCalled = true; return ours, nil }, w.write)
			want := "failed to read " + resource + ": boom"
			if err == nil || err.Error() != want || !errors.Is(err, safeUpdateTestErr) {
				t.Errorf("err=%v, want %q wrapping sentinel", err, want)
			}
			if patchCalled || w.calls != 0 {
				t.Errorf("patchCalled=%v writes=%d, want false and 0", patchCalled, w.calls)
			}
		})
	}

	t.Run("patch fails", func(t *testing.T) {
		patchErr := errors.New(`patch target not found: "x"`)
		r := safeUpdateTestReader(base)
		w := &safeUpdateTestWriteStub{}
		_, _, err := safeUpdate(context.Background(), "wiki", r.read,
			func(string) (string, error) { return "", patchErr }, w.write)
		if err != patchErr { //nolint:errorlint // 未ラップで返ることを検証する
			t.Errorf("err=%v, want patchErr unwrapped", err)
		}
		if r.calls != 1 || w.calls != 0 {
			t.Errorf("reads=%d writes=%d, want 1 and 0", r.calls, w.calls)
		}
	})

	t.Run("second read fails", func(t *testing.T) {
		r := safeUpdateTestReader(base, base)
		r.errs[1] = safeUpdateTestErr
		w := &safeUpdateTestWriteStub{}
		_, _, err := safeUpdate(context.Background(), "wiki", r.read, safeUpdateTestPatch(ours), w.write)
		want := "failed to re-read wiki for conflict check: boom"
		if err == nil || err.Error() != want || !errors.Is(err, safeUpdateTestErr) {
			t.Errorf("err=%v, want %q wrapping sentinel", err, want)
		}
		if w.calls != 0 {
			t.Errorf("writes=%d, want 0", w.calls)
		}
	})

	t.Run("write fails on direct path", func(t *testing.T) {
		r := safeUpdateTestReader(base, base)
		w := &safeUpdateTestWriteStub{err: safeUpdateTestErr}
		_, _, err := safeUpdate(context.Background(), "wiki", r.read, safeUpdateTestPatch(ours), w.write)
		want := "failed to update wiki: boom"
		if err == nil || err.Error() != want || !errors.Is(err, safeUpdateTestErr) {
			t.Errorf("err=%v, want %q wrapping sentinel", err, want)
		}
	})

	t.Run("write fails after clean merge", func(t *testing.T) {
		r := safeUpdateTestReader(base, safeUpdateTestState("a\nb\nc\nd\nE\n", safeUpdateTestUpdated, ""))
		w := &safeUpdateTestWriteStub{err: safeUpdateTestErr}
		_, _, err := safeUpdate(context.Background(), "wiki", r.read, safeUpdateTestPatch(ours), w.write)
		want := "failed to update wiki after merge: boom"
		if err == nil || err.Error() != want || !errors.Is(err, safeUpdateTestErr) {
			t.Errorf("err=%v, want %q wrapping sentinel", err, want)
		}
	})
}
