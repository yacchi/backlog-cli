package api

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

// Issue は課題情報
type Issue struct {
	ID             int          `json:"id"`
	ProjectID      int          `json:"projectId"`
	IssueKey       string       `json:"issueKey"`
	KeyID          int          `json:"keyId"`
	IssueType      IssueType    `json:"issueType"`
	Summary        string       `json:"summary"`
	Description    string       `json:"description"`
	Resolution     *Resolution  `json:"resolution"`
	Priority       Priority     `json:"priority"`
	Status         Status       `json:"status"`
	Assignee       *User        `json:"assignee"`
	Category       []Category   `json:"category"`
	Versions       []Version    `json:"versions"`
	Milestone      []Version    `json:"milestone"`
	StartDate      string       `json:"startDate"`
	DueDate        string       `json:"dueDate"`
	EstimatedHours float64      `json:"estimatedHours"`
	ActualHours    float64      `json:"actualHours"`
	ParentIssueID  *int         `json:"parentIssueId"`
	CreatedUser    User         `json:"createdUser"`
	Created        string       `json:"created"`
	UpdatedUser    *User        `json:"updatedUser"`
	Updated        string       `json:"updated"`
	Attachments    []Attachment `json:"attachments"`
	SharedFiles    []SharedFile `json:"sharedFiles"`
	Stars          []Star       `json:"stars"`
}

// Resolution は完了理由
type Resolution struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Priority は優先度
type Priority struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Attachment は添付ファイル
type Attachment struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	CreatedUser User   `json:"createdUser"`
	Created     string `json:"created"`
}

// SharedFile は共有ファイル
type SharedFile struct {
	ID          int    `json:"id"`
	Type        string `json:"type"`
	Dir         string `json:"dir"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	CreatedUser User   `json:"createdUser"`
	Created     string `json:"created"`
	UpdatedUser *User  `json:"updatedUser"`
	Updated     string `json:"updated"`
}

// Star はスター
type Star struct {
	ID        int    `json:"id"`
	Comment   string `json:"comment"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Presenter User   `json:"presenter"`
	Created   string `json:"created"`
}

// IssueListOptions は課題一覧取得オプション
type IssueListOptions struct {
	ProjectIDs     []int
	IssueTypeIDs   []int
	CategoryIDs    []int
	VersionIDs     []int
	MilestoneIDs   []int
	StatusIDs      []int
	PriorityIDs    []int
	AssigneeIDs    []int
	CreatedUserIDs []int
	ResolutionIDs  []int
	ParentChild    int // 0: all, 1: exclude child, 2: child only, 3: not parent or child, 4: parent only
	Attachment     *bool
	SharedFile     *bool
	Sort           string
	Order          string // asc, desc
	Offset         int
	Count          int
	CreatedSince   string
	CreatedUntil   string
	UpdatedSince   string
	UpdatedUntil   string
	StartDateSince string
	StartDateUntil string
	DueDateSince   string
	DueDateUntil   string
	IDs            []int
	ParentIssueIDs []int
	Keyword        string
}

// GetIssues は課題一覧を取得する
func (c *Client) GetIssues(ctx context.Context, opts *IssueListOptions) ([]backlog.Issue, error) {
	// リスト自体のキャッシュは行わない

	params := backlog.GetIssuesParams{}
	if opts != nil {
		params.ProjectId = opts.ProjectIDs
		params.IssueTypeId = opts.IssueTypeIDs
		params.CategoryId = opts.CategoryIDs
		params.VersionId = opts.VersionIDs
		params.MilestoneId = opts.MilestoneIDs
		params.StatusId = opts.StatusIDs
		params.PriorityId = opts.PriorityIDs
		params.AssigneeId = opts.AssigneeIDs
		params.CreatedUserId = opts.CreatedUserIDs
		params.ResolutionId = opts.ResolutionIDs
		params.ID = opts.IDs
		params.ParentIssueId = opts.ParentIssueIDs

		if opts.ParentChild > 0 {
			params.ParentChild = backlog.NewOptInt(opts.ParentChild)
		}
		if opts.Attachment != nil {
			params.Attachment = backlog.NewOptBool(*opts.Attachment)
		}
		if opts.SharedFile != nil {
			params.SharedFile = backlog.NewOptBool(*opts.SharedFile)
		}
		if opts.Sort != "" {
			params.Sort = backlog.NewOptString(opts.Sort)
		}
		if opts.Order != "" {
			params.Order = backlog.NewOptString(opts.Order)
		}
		if opts.Offset > 0 {
			params.Offset = backlog.NewOptInt(opts.Offset)
		}
		if opts.Count > 0 {
			params.Count = backlog.NewOptInt(opts.Count)
		}
		if opts.Keyword != "" {
			params.Keyword = backlog.NewOptString(opts.Keyword)
		}
		if opts.CreatedSince != "" {
			params.CreatedSince = backlog.NewOptString(opts.CreatedSince)
		}
		if opts.CreatedUntil != "" {
			params.CreatedUntil = backlog.NewOptString(opts.CreatedUntil)
		}
		if opts.UpdatedSince != "" {
			params.UpdatedSince = backlog.NewOptString(opts.UpdatedSince)
		}
		if opts.UpdatedUntil != "" {
			params.UpdatedUntil = backlog.NewOptString(opts.UpdatedUntil)
		}
		if opts.StartDateSince != "" {
			params.StartDateSince = backlog.NewOptString(opts.StartDateSince)
		}
		if opts.StartDateUntil != "" {
			params.StartDateUntil = backlog.NewOptString(opts.StartDateUntil)
		}
		if opts.DueDateSince != "" {
			params.DueDateSince = backlog.NewOptString(opts.DueDateSince)
		}
		if opts.DueDateUntil != "" {
			params.DueDateUntil = backlog.NewOptString(opts.DueDateUntil)
		}
	}

	res, err := c.backlogClient.GetIssues(ctx, params)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// GetIssuesCount は課題数を取得する
func (c *Client) GetIssuesCount(ctx context.Context, opts *IssueListOptions) (int, error) {
	params := backlog.GetIssuesCountParams{}
	if opts != nil {
		params.ProjectId = opts.ProjectIDs
		params.IssueTypeId = opts.IssueTypeIDs
		params.CategoryId = opts.CategoryIDs
		params.VersionId = opts.VersionIDs
		params.MilestoneId = opts.MilestoneIDs
		params.StatusId = opts.StatusIDs
		params.PriorityId = opts.PriorityIDs
		params.AssigneeId = opts.AssigneeIDs
		params.CreatedUserId = opts.CreatedUserIDs
		params.ResolutionId = opts.ResolutionIDs
		params.ID = opts.IDs
		params.ParentIssueId = opts.ParentIssueIDs

		if opts.ParentChild > 0 {
			params.ParentChild = backlog.NewOptInt(opts.ParentChild)
		}
		if opts.Attachment != nil {
			params.Attachment = backlog.NewOptBool(*opts.Attachment)
		}
		if opts.SharedFile != nil {
			params.SharedFile = backlog.NewOptBool(*opts.SharedFile)
		}
		if opts.Keyword != "" {
			params.Keyword = backlog.NewOptString(opts.Keyword)
		}
		if opts.CreatedSince != "" {
			params.CreatedSince = backlog.NewOptString(opts.CreatedSince)
		}
		if opts.CreatedUntil != "" {
			params.CreatedUntil = backlog.NewOptString(opts.CreatedUntil)
		}
		if opts.UpdatedSince != "" {
			params.UpdatedSince = backlog.NewOptString(opts.UpdatedSince)
		}
		if opts.UpdatedUntil != "" {
			params.UpdatedUntil = backlog.NewOptString(opts.UpdatedUntil)
		}
		if opts.StartDateSince != "" {
			params.StartDateSince = backlog.NewOptString(opts.StartDateSince)
		}
		if opts.StartDateUntil != "" {
			params.StartDateUntil = backlog.NewOptString(opts.StartDateUntil)
		}
		if opts.DueDateSince != "" {
			params.DueDateSince = backlog.NewOptString(opts.DueDateSince)
		}
		if opts.DueDateUntil != "" {
			params.DueDateUntil = backlog.NewOptString(opts.DueDateUntil)
		}
	}

	res, err := c.backlogClient.GetIssuesCount(ctx, params)
	if err != nil {
		return 0, err
	}

	if res.Count.IsSet() {
		return res.Count.Value, nil
	}
	return 0, nil
}

// GetIssue は課題を取得する
func (c *Client) GetIssue(ctx context.Context, issueIDOrKey string) (*backlog.Issue, error) {
	if c.cache != nil {
		var issue backlog.Issue
		key := fmt.Sprintf("issue:%s:%s", c.space, issueIDOrKey)
		if ok, _ := c.cache.Get(key, &issue); ok {
			return &issue, nil
		}
	}

	issue, err := c.backlogClient.GetIssue(ctx, backlog.GetIssueParams{
		IssueIdOrKey: issueIDOrKey,
	})
	if err != nil {
		return nil, err
	}

	if c.cache != nil {
		key := fmt.Sprintf("issue:%s:%s", c.space, issueIDOrKey)
		_ = c.cache.Set(key, issue, c.cacheTTL)
	}

	return issue, nil
}

// CreateIssueInput は課題作成の入力
type CreateIssueInput struct {
	ProjectID      int     `json:"projectId"`
	Summary        string  `json:"summary"`
	IssueTypeID    int     `json:"issueTypeId"`
	PriorityID     int     `json:"priorityId"`
	Description    string  `json:"description,omitempty"`
	StartDate      string  `json:"startDate,omitempty"`
	DueDate        string  `json:"dueDate,omitempty"`
	EstimatedHours float64 `json:"estimatedHours,omitempty"`
	ActualHours    float64 `json:"actualHours,omitempty"`
	CategoryIDs    []int   `json:"categoryId,omitempty"`
	VersionIDs     []int   `json:"versionId,omitempty"`
	MilestoneIDs   []int   `json:"milestoneId,omitempty"`
	AssigneeID     int     `json:"assigneeId,omitempty"`
	ParentIssueID  int     `json:"parentIssueId,omitempty"`
	AttachmentIDs  []int   `json:"attachmentId,omitempty"`
}

// CreateIssue は課題を作成する
func (c *Client) CreateIssue(ctx context.Context, input *CreateIssueInput) (*backlog.Issue, error) {
	req := backlog.CreateIssueReq{
		ProjectId:   input.ProjectID,
		Summary:     input.Summary,
		IssueTypeId: input.IssueTypeID,
		PriorityId:  input.PriorityID,
		CategoryId:  input.CategoryIDs,
		VersionId:   input.VersionIDs,
		MilestoneId: input.MilestoneIDs,
	}

	if input.Description != "" {
		req.Description = backlog.NewOptString(input.Description)
	}
	if input.StartDate != "" {
		req.StartDate = backlog.NewOptString(input.StartDate)
	}
	if input.DueDate != "" {
		req.DueDate = backlog.NewOptString(input.DueDate)
	}
	if input.EstimatedHours > 0 {
		req.EstimatedHours = backlog.NewOptFloat64(input.EstimatedHours)
	}
	if input.ActualHours > 0 {
		req.ActualHours = backlog.NewOptFloat64(input.ActualHours)
	}
	if input.AssigneeID > 0 {
		req.AssigneeId = backlog.NewOptInt(input.AssigneeID)
	}
	if input.ParentIssueID > 0 {
		req.ParentIssueId = backlog.NewOptInt(input.ParentIssueID)
	}
	if len(input.AttachmentIDs) > 0 {
		req.AttachmentId = input.AttachmentIDs
	}

	return c.backlogClient.CreateIssue(ctx, backlog.NewOptCreateIssueReq(req))
}

// UpdateIssueInput は課題更新の入力
type UpdateIssueInput struct {
	Summary        *string  `json:"summary,omitempty"`
	Description    *string  `json:"description,omitempty"`
	StatusID       *int     `json:"statusId,omitempty"`
	ResolutionID   *int     `json:"resolutionId,omitempty"`
	StartDate      *string  `json:"startDate,omitempty"`
	DueDate        *string  `json:"dueDate,omitempty"`
	EstimatedHours *float64 `json:"estimatedHours,omitempty"`
	ActualHours    *float64 `json:"actualHours,omitempty"`
	AssigneeID     *int     `json:"assigneeId,omitempty"`
	CategoryIDs    []int    `json:"categoryId,omitempty"`
	VersionIDs     []int    `json:"versionId,omitempty"`
	MilestoneIDs   []int    `json:"milestoneId,omitempty"`
	PriorityID     *int     `json:"priorityId,omitempty"`
	IssueTypeID    *int     `json:"issueTypeId,omitempty"`
	Comment        *string  `json:"comment,omitempty"`
	AttachmentIDs  []int    `json:"attachmentId,omitempty"`
	// ParentIssueID sets the issue's parent (孫課題を含む3階層の親子付け).
	// nil means "leave the parent untouched". RemoveParent takes priority
	// over ParentIssueID when both are set by a caller (callers should
	// reject that combination themselves; see internal/cmd/issue/edit.go).
	ParentIssueID *int `json:"parentIssueId,omitempty"`
	// RemoveParent clears the issue's parent. The ogen-generated
	// UpdateIssueReq has no parentIssueId field (openapi.yaml's
	// updateIssue schema does not declare it), so setting ParentIssueID or
	// RemoveParent routes this call through the hand-written thin-client
	// (PatchForm) instead of the generated client.
	RemoveParent bool `json:"removeParent,omitempty"`
}

// UpdateIssue は課題を更新する
func (c *Client) UpdateIssue(ctx context.Context, issueIDOrKey string, input *UpdateIssueInput) (*backlog.Issue, error) {
	if input.ParentIssueID != nil || input.RemoveParent {
		return c.updateIssueWithParent(ctx, issueIDOrKey, input)
	}

	req := backlog.UpdateIssueReq{}

	if input.Summary != nil {
		req.Summary = backlog.NewOptString(*input.Summary)
	}
	if input.Description != nil {
		req.Description = backlog.NewOptString(*input.Description)
	}
	if input.StatusID != nil {
		req.StatusId = backlog.NewOptInt(*input.StatusID)
	}
	if input.ResolutionID != nil {
		req.ResolutionId = backlog.NewOptInt(*input.ResolutionID)
	}
	if input.PriorityID != nil {
		req.PriorityId = backlog.NewOptInt(*input.PriorityID)
	}
	if input.IssueTypeID != nil {
		req.IssueTypeId = backlog.NewOptInt(*input.IssueTypeID)
	}
	if input.StartDate != nil {
		req.StartDate = backlog.NewOptString(*input.StartDate)
	}
	if input.DueDate != nil {
		req.DueDate = backlog.NewOptString(*input.DueDate)
	}
	if input.EstimatedHours != nil {
		req.EstimatedHours = backlog.NewOptFloat64(*input.EstimatedHours)
	}
	if input.ActualHours != nil {
		req.ActualHours = backlog.NewOptFloat64(*input.ActualHours)
	}
	if input.AssigneeID != nil {
		req.AssigneeId = backlog.NewOptInt(*input.AssigneeID)
	}
	if input.Comment != nil {
		req.Comment = backlog.NewOptString(*input.Comment)
	}

	req.CategoryId = input.CategoryIDs
	req.VersionId = input.VersionIDs
	req.MilestoneId = input.MilestoneIDs
	if len(input.AttachmentIDs) > 0 {
		req.AttachmentId = input.AttachmentIDs
	}

	result, err := c.backlogClient.UpdateIssue(ctx, backlog.NewOptUpdateIssueReq(req), backlog.UpdateIssueParams{
		IssueIdOrKey: issueIDOrKey,
	})
	if err != nil {
		return nil, err
	}

	c.invalidateIssueCache(issueIDOrKey)

	return result, nil
}

// updateIssueWithParent は parentIssueId を含む課題更新を行う。
// ogen生成コード（internal/gen/backlog）の UpdateIssueReq には parentIssueId
// フィールドが存在しない（openapi.yaml の updateIssue スキーマが未定義のため）ので、
// このパスは internal/api の手書きシンクライアント（PatchForm）を使い、
// PATCH /issues/{issueIdOrKey} に対して他のフィールドと同じフォームエンコーディングで
// リクエストを送る。フィールド名は ogen が生成するエンコーダ
// （oas_request_encoders_gen.go の encodeUpdateIssueRequest）と揃えてあり、
// parentIssueId 以外のフィールドの挙動は既存の ogen 経由のパスと変わらない。
func (c *Client) updateIssueWithParent(ctx context.Context, issueIDOrKey string, input *UpdateIssueInput) (*backlog.Issue, error) {
	data := url.Values{}

	if input.Summary != nil {
		data.Set("summary", *input.Summary)
	}
	if input.Description != nil {
		data.Set("description", *input.Description)
	}
	if input.StatusID != nil {
		data.Set("statusId", strconv.Itoa(*input.StatusID))
	}
	if input.ResolutionID != nil {
		data.Set("resolutionId", strconv.Itoa(*input.ResolutionID))
	}
	if input.PriorityID != nil {
		data.Set("priorityId", strconv.Itoa(*input.PriorityID))
	}
	if input.IssueTypeID != nil {
		data.Set("issueTypeId", strconv.Itoa(*input.IssueTypeID))
	}
	if input.StartDate != nil {
		data.Set("startDate", *input.StartDate)
	}
	if input.DueDate != nil {
		data.Set("dueDate", *input.DueDate)
	}
	if input.EstimatedHours != nil {
		data.Set("estimatedHours", strconv.FormatFloat(*input.EstimatedHours, 'f', -1, 64))
	}
	if input.ActualHours != nil {
		data.Set("actualHours", strconv.FormatFloat(*input.ActualHours, 'f', -1, 64))
	}
	if input.AssigneeID != nil {
		data.Set("assigneeId", strconv.Itoa(*input.AssigneeID))
	}
	if input.Comment != nil {
		data.Set("comment", *input.Comment)
	}
	for _, id := range input.CategoryIDs {
		data.Add("categoryId[]", strconv.Itoa(id))
	}
	for _, id := range input.VersionIDs {
		data.Add("versionId[]", strconv.Itoa(id))
	}
	for _, id := range input.MilestoneIDs {
		data.Add("milestoneId[]", strconv.Itoa(id))
	}
	for _, id := range input.AttachmentIDs {
		data.Add("attachmentId[]", strconv.Itoa(id))
	}

	// 親課題の設定・解除。RemoveParent は「親課題なし」を明示するため、
	// --remove-milestone が空配列を送って解除するのと同じ考え方で、
	// parentIssueId に空文字列をセットして親課題を解除する。
	if input.RemoveParent {
		data.Set("parentIssueId", "")
	} else if input.ParentIssueID != nil {
		data.Set("parentIssueId", strconv.Itoa(*input.ParentIssueID))
	}

	resp, err := c.PatchForm(ctx, fmt.Sprintf("/issues/%s", issueIDOrKey), data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var result backlog.Issue
	if err := DecodeResponse(resp, &result); err != nil {
		return nil, err
	}

	c.invalidateIssueCache(issueIDOrKey)

	return &result, nil
}

// DeleteIssue は課題を削除する
func (c *Client) DeleteIssue(ctx context.Context, issueIDOrKey string) (*backlog.Issue, error) {
	result, err := c.backlogClient.DeleteIssue(ctx, backlog.DeleteIssueParams{
		IssueIdOrKey: issueIDOrKey,
	})
	if err != nil {
		return nil, err
	}

	c.invalidateIssueCache(issueIDOrKey)

	return result, nil
}

func (c *Client) invalidateIssueCache(issueIDOrKey string) {
	if c.cache == nil {
		return
	}
	key := fmt.Sprintf("issue:%s:%s", c.space, issueIDOrKey)
	_ = c.cache.Delete(key)
}

// ListIssueAttachments は課題の添付ファイル一覧を取得する
func (c *Client) ListIssueAttachments(ctx context.Context, issueIDOrKey string) ([]Attachment, error) {
	res, err := c.backlogClient.GetListOfIssueAttachments(ctx, backlog.GetListOfIssueAttachmentsParams{
		IssueIdOrKey: issueIDOrKey,
	})
	if err != nil {
		return nil, err
	}
	atts := make([]Attachment, 0, len(res))
	for _, a := range res {
		atts = append(atts, convertAttachment(a))
	}
	return atts, nil
}

// DownloadIssueAttachment は課題の添付ファイルをダウンロードする
func (c *Client) DownloadIssueAttachment(ctx context.Context, issueIDOrKey string, attachmentID int, w io.Writer) (string, int64, error) {
	return c.downloadRaw(ctx, fmt.Sprintf("/issues/%s/attachments/%d", issueIDOrKey, attachmentID), w)
}

// DeleteIssueAttachment は課題の添付ファイルを削除する
func (c *Client) DeleteIssueAttachment(ctx context.Context, issueIDOrKey string, attachmentID int) (*Attachment, error) {
	res, err := c.backlogClient.DeleteIssueAttachment(ctx, backlog.DeleteIssueAttachmentParams{
		IssueIdOrKey: issueIDOrKey,
		AttachmentId: attachmentID,
	})
	if err != nil {
		return nil, err
	}
	att := convertAttachment(*res)
	return &att, nil
}

// ListIssueSharedFiles は課題にリンクされた共有ファイル一覧を取得する
func (c *Client) ListIssueSharedFiles(ctx context.Context, issueIDOrKey string) ([]SharedFile, error) {
	res, err := c.backlogClient.GetListOfLinkedSharedFiles(ctx, backlog.GetListOfLinkedSharedFilesParams{
		IssueIdOrKey: issueIDOrKey,
	})
	if err != nil {
		return nil, err
	}
	files := make([]SharedFile, 0, len(res))
	for _, f := range res {
		files = append(files, convertSharedFile(f))
	}
	return files, nil
}

// LinkIssueSharedFiles は課題に共有ファイルをリンクする
func (c *Client) LinkIssueSharedFiles(ctx context.Context, issueIDOrKey string, fileIDs []int) ([]SharedFile, error) {
	res, err := c.backlogClient.LinkSharedFilesToIssue(ctx,
		backlog.OptLinkSharedFilesToIssueReq{
			Set: true,
			Value: backlog.LinkSharedFilesToIssueReq{
				FileId: fileIDs,
			},
		},
		backlog.LinkSharedFilesToIssueParams{IssueIdOrKey: issueIDOrKey},
	)
	if err != nil {
		return nil, err
	}
	files := make([]SharedFile, 0, len(res))
	for _, f := range res {
		files = append(files, convertSharedFile(f))
	}
	return files, nil
}

// UnlinkIssueSharedFile は課題から共有ファイルのリンクを解除する
func (c *Client) UnlinkIssueSharedFile(ctx context.Context, issueIDOrKey string, fileID int) (*SharedFile, error) {
	res, err := c.backlogClient.RemoveLinkToSharedFileFromIssue(ctx, backlog.RemoveLinkToSharedFileFromIssueParams{
		IssueIdOrKey: issueIDOrKey,
		ID:           fileID,
	})
	if err != nil {
		return nil, err
	}
	f := convertSharedFile(*res)
	return &f, nil
}
