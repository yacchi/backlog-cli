package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/textmerge"
)

// PatchOp represents a single search-and-replace operation.
type PatchOp struct {
	Find    string
	Replace string
}

// SafeUpdateResult holds the result of a safe wiki update.
type SafeUpdateResult struct {
	Wiki       *Wiki
	Merged     bool // true if three-way merge was performed
	PatchCount int  // number of patches applied (for search-and-replace mode)
}

// ConflictError is returned when a three-way merge cannot resolve conflicts.
type ConflictError struct {
	Base       string
	Ours       string
	Theirs     string
	MergedText string // text with conflict markers
	Conflicts  []textmerge.Conflict
	UpdatedBy  string // who made the conflicting update
}

func (e *ConflictError) Error() string {
	n := len(e.Conflicts)
	if e.UpdatedBy != "" {
		return fmt.Sprintf("conflict: %d region(s) conflict with changes by %s", n, e.UpdatedBy)
	}
	return fmt.Sprintf("conflict: %d region(s) could not be automatically merged", n)
}

// rmwState は Read-Modify-Write の読み取り結果。
type rmwState[T any] struct {
	Value     T      // 読み取ったリソース（パッチ結果が元と同一なら、これをそのまま返す）
	Content   string // パッチ対象の本文
	Updated   string // 更新日時（競合検出用）
	UpdatedBy string // 最終更新者名（ConflictError.UpdatedBy 用、不明なら ""）
}

// safeUpdate は Read-Modify-Write の共通実装。
// read はキャッシュを通さずに最新状態を取得すること（2回呼ばれる）。
func safeUpdate[T any](
	ctx context.Context,
	resource string, // エラーメッセージ用: "wiki" / "issue" / "document"
	read func(ctx context.Context) (rmwState[T], error),
	patchFn func(current string) (string, error),
	write func(ctx context.Context, content string) (T, error),
) (result T, merged bool, err error) {
	var zero T

	// 1. 読み取り
	base, err := read(ctx)
	if err != nil {
		return zero, false, fmt.Errorf("failed to read %s: %w", resource, err)
	}

	// 2. パッチ適用
	ours, err := patchFn(base.Content)
	if err != nil {
		return zero, false, err
	}

	// 3. 変更なしなら書き込まない
	if ours == base.Content {
		return base.Value, false, nil
	}

	// 4. 書き込み前の競合チェック用に再読み取り
	theirs, err := read(ctx)
	if err != nil {
		return zero, false, fmt.Errorf("failed to re-read %s for conflict check: %w", resource, err)
	}

	// 5. リモート変更なし — そのまま書き込む
	if base.Updated == theirs.Updated && contentHash(base.Content) == contentHash(theirs.Content) {
		v, err := write(ctx, ours)
		if err != nil {
			return zero, false, fmt.Errorf("failed to update %s: %w", resource, err)
		}
		return v, false, nil
	}

	// 6. リモート変更あり — 3-way マージを試みる
	m := textmerge.ThreeWayMerge(base.Content, ours, theirs.Content)
	if !m.Clean {
		return zero, false, &ConflictError{
			Base:       base.Content,
			Ours:       ours,
			Theirs:     theirs.Content,
			MergedText: m.Content,
			Conflicts:  m.Conflicts,
			UpdatedBy:  theirs.UpdatedBy,
		}
	}

	// 7. クリーンにマージできたら書き込む
	v, err := write(ctx, m.Content)
	if err != nil {
		return zero, false, fmt.Errorf("failed to update %s after merge: %w", resource, err)
	}
	return v, true, nil
}

// SafeUpdateWiki performs a Read-Modify-Write update with conflict detection.
//
// patchFn receives the current wiki content and returns the modified content.
// If the remote content changed between read and write, a three-way merge is
// attempted. If the merge has conflicts, a *ConflictError is returned.
func (c *Client) SafeUpdateWiki(
	ctx context.Context,
	wikiID int,
	patchFn func(current string) (string, error),
) (*SafeUpdateResult, error) {
	read := func(ctx context.Context) (rmwState[*Wiki], error) {
		w, err := c.GetWiki(ctx, wikiID)
		if err != nil {
			return rmwState[*Wiki]{}, err
		}
		st := rmwState[*Wiki]{Value: w, Content: w.Content, Updated: w.Updated}
		if w.UpdatedUser != nil {
			st.UpdatedBy = w.UpdatedUser.Name
		}
		return st, nil
	}
	write := func(ctx context.Context, content string) (*Wiki, error) {
		return c.UpdateWiki(ctx, wikiID, &UpdateWikiInput{Content: &content})
	}

	v, merged, err := safeUpdate(ctx, "wiki", read, patchFn, write)
	if err != nil {
		return nil, err
	}
	return &SafeUpdateResult{Wiki: v, Merged: merged}, nil
}

// PatchFnReplace creates a patchFn that applies search-and-replace operations.
func PatchFnReplace(ops []PatchOp) func(string) (string, error) {
	return func(current string) (string, error) {
		result := current
		for _, op := range ops {
			if !strings.Contains(result, op.Find) {
				return "", fmt.Errorf("patch target not found: %q", op.Find)
			}
			result = strings.Replace(result, op.Find, op.Replace, 1)
		}
		return result, nil
	}
}

// PatchFnAppend creates a patchFn that appends text.
func PatchFnAppend(text string) func(string) (string, error) {
	return func(current string) (string, error) {
		if current == "" {
			return text, nil
		}
		return current + "\n" + text, nil
	}
}

// PatchFnPrepend creates a patchFn that prepends text.
func PatchFnPrepend(text string) func(string) (string, error) {
	return func(current string) (string, error) {
		if current == "" {
			return text, nil
		}
		return text + "\n" + current, nil
	}
}

// PatchFnFullReplace creates a patchFn that replaces the entire content.
// Used with SafeUpdateWiki to get conflict detection on full replacement.
func PatchFnFullReplace(newContent string) func(string) (string, error) {
	return func(_ string) (string, error) {
		return newContent, nil
	}
}

func contentHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}
