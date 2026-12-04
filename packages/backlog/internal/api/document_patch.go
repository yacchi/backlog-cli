package api

import (
	"context"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

// SafeUpdateDocumentResult はドキュメント本文の安全な更新結果。
type SafeUpdateDocumentResult struct {
	Document *UpdatedDocument // 書き込み後の応答。パッチ結果が元と同一で書き込まなかった場合は読み取った内容
	Merged   bool             // 三方マージを行って書き込んだ場合 true
}

// SafeUpdateDocumentContent はドキュメント本文を Read-Modify-Write で衝突検出付きに更新する。
// patchFn は現在の本文（GET の plain = Markdown）を受け取り、新しい本文を返す。
// 読み取りと書き込みの間にリモートが変わっていれば三方マージを試み、解決できなければ *ConflictError を返す。
func (c *Client) SafeUpdateDocumentContent(
	ctx context.Context,
	documentID string,
	patchFn func(current string) (string, error),
) (*SafeUpdateDocumentResult, error) {
	// 同時編集を見逃さないよう、キャッシュを返す c.GetDocument ではなく生成クライアントを直接呼ぶ
	read := func(ctx context.Context) (rmwState[*UpdatedDocument], error) {
		res, err := c.backlogClient.GetDocument(ctx, backlog.GetDocumentParams{
			DocumentId: documentID,
		})
		if err != nil {
			return rmwState[*UpdatedDocument]{}, err
		}
		return documentRMWState(convertDocumentDetail(res)), nil
	}
	write := func(ctx context.Context, content string) (*UpdatedDocument, error) {
		return c.UpdateDocumentContent(ctx, documentID, content)
	}

	doc, merged, err := safeUpdate(ctx, "document", read, patchFn, write)
	if err != nil {
		return nil, err
	}
	return &SafeUpdateDocumentResult{Document: doc, Merged: merged}, nil
}

// documentRMWState はドキュメント詳細を Read-Modify-Write の読み取り結果に変換する。
// Value は書き込み応答と同じ形の *UpdatedDocument（JSON は nil）。最終更新者が不明な場合は
// UpdatedBy を空、UpdatedUserID を 0 とする。
func documentRMWState(d *DocumentDetail) rmwState[*UpdatedDocument] {
	doc := &UpdatedDocument{
		ID:            d.ID,
		ProjectID:     d.ProjectID,
		Title:         d.Title,
		Emoji:         d.Emoji,
		StatusID:      d.StatusID,
		Plain:         d.Plain,
		CreatedUserID: d.CreatedUser.ID,
		Created:       d.Created,
		Updated:       d.Updated,
	}
	st := rmwState[*UpdatedDocument]{
		Value:   doc,
		Content: d.Plain,
		Updated: d.Updated,
	}
	if d.UpdatedUser != nil {
		doc.UpdatedUserID = d.UpdatedUser.ID
		st.UpdatedBy = d.UpdatedUser.Name
	}
	return st
}
