package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/gen/backlog"
)

// Project はプロジェクト情報
type Project struct {
	ID                                int    `json:"id"`
	ProjectKey                        string `json:"projectKey"`
	Name                              string `json:"name"`
	ChartEnabled                      bool   `json:"chartEnabled"`
	UseResolvedForChart               bool   `json:"useResolvedForChart"`
	SubtaskingEnabled                 bool   `json:"subtaskingEnabled"`
	ProjectLeaderCanEditProjectLeader bool   `json:"projectLeaderCanEditProjectLeader"`
	UseWiki                           bool   `json:"useWiki"`
	UseFileSharing                    bool   `json:"useFileSharing"`
	UseWikiTreeView                   bool   `json:"useWikiTreeView"`
	UseOriginalImageSizeAtWiki        bool   `json:"useOriginalImageSizeAtWiki"`
	TextFormattingRule                string `json:"textFormattingRule"`
	Archived                          bool   `json:"archived"`
	DisplayOrder                      int    `json:"displayOrder"`
	UseDevAttributes                  bool   `json:"useDevAttributes"`
	GrandchildIssueEnabled            bool   `json:"grandchildIssueEnabled"`
	UseDocument                       bool   `json:"useDocument"`
	UseSubversion                     bool   `json:"useSubversion"`
	UseGit                            bool   `json:"useGit"`
}

// ProjectListOptions はプロジェクト一覧取得オプション
type ProjectListOptions struct {
	// Archived が nil の場合はアーカイブ済み・未アーカイブ両方を取得する。
	// false なら未アーカイブのみ、true ならアーカイブ済みのみ。
	Archived *bool
	// All は管理者向け。true の場合、参加していないプロジェクトも含めて全件取得する。
	All bool
}

// GetProjects はプロジェクト一覧を取得する
func (c *Client) GetProjects(ctx context.Context, opts *ProjectListOptions) ([]Project, error) {
	query := url.Values{}
	if opts != nil {
		if opts.Archived != nil {
			query.Set("archived", strconv.FormatBool(*opts.Archived))
		}
		if opts.All {
			query.Set("all", "true")
		}
	}

	resp, err := c.Get(ctx, "/projects", query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var projects []Project
	if err := DecodeResponse(resp, &projects); err != nil {
		return nil, err
	}

	return projects, nil
}

// GetProject はプロジェクト情報を取得する
func (c *Client) GetProject(ctx context.Context, projectIDOrKey string) (*Project, error) {
	resp, err := c.Get(ctx, fmt.Sprintf("/projects/%s", projectIDOrKey), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var project Project
	if err := DecodeResponse(resp, &project); err != nil {
		return nil, err
	}

	return &project, nil
}

// IssueType は課題種別
type IssueType struct {
	ID                  int    `json:"id"`
	ProjectID           int    `json:"projectId"`
	Name                string `json:"name"`
	Color               string `json:"color"`
	DisplayOrder        int    `json:"displayOrder"`
	TemplateSummary     string `json:"templateSummary"`
	TemplateDescription string `json:"templateDescription"`
}

// CreateIssueTypeInput は種別作成の入力
type CreateIssueTypeInput struct {
	Name                string `json:"name"`
	Color               string `json:"color"`
	TemplateSummary     string `json:"templateSummary,omitempty"`
	TemplateDescription string `json:"templateDescription,omitempty"`
}

// UpdateIssueTypeInput は種別更新の入力
type UpdateIssueTypeInput struct {
	Name                *string
	Color               *string
	TemplateSummary     *string
	TemplateDescription *string
}

// GetIssueTypes は課題種別一覧を取得する
func (c *Client) GetIssueTypes(ctx context.Context, projectIDOrKey string) ([]IssueType, error) {
	resp, err := c.Get(ctx, fmt.Sprintf("/projects/%s/issueTypes", projectIDOrKey), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var issueTypes []IssueType
	if err := DecodeResponse(resp, &issueTypes); err != nil {
		return nil, err
	}

	return issueTypes, nil
}

// CreateIssueType は課題種別を作成する
func (c *Client) CreateIssueType(ctx context.Context, projectIDOrKey string, input *CreateIssueTypeInput) (*IssueType, error) {
	data := url.Values{}
	data.Set("name", input.Name)
	data.Set("color", input.Color)
	if input.TemplateSummary != "" {
		data.Set("templateSummary", input.TemplateSummary)
	}
	if input.TemplateDescription != "" {
		data.Set("templateDescription", input.TemplateDescription)
	}

	resp, err := c.PostForm(ctx, fmt.Sprintf("/projects/%s/issueTypes", projectIDOrKey), data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var issueType IssueType
	if err := DecodeResponse(resp, &issueType); err != nil {
		return nil, err
	}

	return &issueType, nil
}

// UpdateIssueType は課題種別を更新する
func (c *Client) UpdateIssueType(ctx context.Context, projectIDOrKey string, issueTypeID int, input *UpdateIssueTypeInput) (*IssueType, error) {
	data := url.Values{}
	if input.Name != nil {
		data.Set("name", *input.Name)
	}
	if input.Color != nil {
		data.Set("color", *input.Color)
	}
	if input.TemplateSummary != nil {
		data.Set("templateSummary", *input.TemplateSummary)
	}
	if input.TemplateDescription != nil {
		data.Set("templateDescription", *input.TemplateDescription)
	}

	resp, err := c.PatchForm(ctx, fmt.Sprintf("/projects/%s/issueTypes/%d", projectIDOrKey, issueTypeID), data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var issueType IssueType
	if err := DecodeResponse(resp, &issueType); err != nil {
		return nil, err
	}

	return &issueType, nil
}

// DeleteIssueType は課題種別を削除する
func (c *Client) DeleteIssueType(ctx context.Context, projectIDOrKey string, issueTypeID int, substituteIssueTypeID int) (*IssueType, error) {
	data := url.Values{}
	data.Set("substituteIssueTypeId", fmt.Sprintf("%d", substituteIssueTypeID))

	// DELETE with body - need to use custom request
	resp, err := c.DeleteWithForm(ctx, fmt.Sprintf("/projects/%s/issueTypes/%d", projectIDOrKey, issueTypeID), data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var issueType IssueType
	if err := DecodeResponse(resp, &issueType); err != nil {
		return nil, err
	}

	return &issueType, nil
}

// Category はカテゴリー
type Category struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	DisplayOrder int    `json:"displayOrder"`
}

// GetCategories はカテゴリー一覧を取得する
func (c *Client) GetCategories(ctx context.Context, projectIDOrKey string) ([]Category, error) {
	resp, err := c.Get(ctx, fmt.Sprintf("/projects/%s/categories", projectIDOrKey), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var categories []Category
	if err := DecodeResponse(resp, &categories); err != nil {
		return nil, err
	}

	return categories, nil
}

// CreateCategory はカテゴリーを作成する
func (c *Client) CreateCategory(ctx context.Context, projectIDOrKey string, name string) (*backlog.Category, error) {
	req := backlog.CreateCategoryReq{
		Name: name,
	}
	return c.backlogClient.CreateCategory(ctx, backlog.NewOptCreateCategoryReq(req), backlog.CreateCategoryParams{
		ProjectIdOrKey: projectIDOrKey,
	})
}

// UpdateProjectInput はプロジェクト更新入力。nil のフィールドは送信しない。
type UpdateProjectInput struct {
	Name                              *string
	Key                               *string
	ChartEnabled                      *bool
	UseResolvedForChart               *bool
	SubtaskingEnabled                 *bool
	GrandchildIssueEnabled            *bool // subtaskingEnabled が true のときのみ有効（API 仕様）
	ProjectLeaderCanEditProjectLeader *bool
	UseWiki                           *bool
	UseDocument                       *bool
	UseFileSharing                    *bool
	UseWikiTreeView                   *bool
	UseSubversion                     *bool
	UseGit                            *bool
	UseOriginalImageSizeAtWiki        *bool
	TextFormattingRule                *string // "backlog" | "markdown"（検証は CLI 側）
	Archived                          *bool
	UseDevAttributes                  *bool
}

// projectUpdateIsEmpty は更新対象のフィールドが 1 つも指定されていないかを返す。
func projectUpdateIsEmpty(in *UpdateProjectInput) bool {
	return in == nil || *in == UpdateProjectInput{}
}

// projectUpdateOptString は nil なら未設定の OptString を返す。
func projectUpdateOptString(p *string) backlog.OptString {
	if p == nil {
		return backlog.OptString{}
	}
	return backlog.NewOptString(*p)
}

// projectUpdateOptBool は nil なら未設定の OptBool を返す。false へのポインタは false として設定する。
func projectUpdateOptBool(p *bool) backlog.OptBool {
	if p == nil {
		return backlog.OptBool{}
	}
	return backlog.NewOptBool(*p)
}

// UpdateProject はプロジェクト情報を更新する（PATCH /projects/{projectIdOrKey}、ogen 生成クライアント経由）。
func (c *Client) UpdateProject(ctx context.Context, projectIDOrKey string, input *UpdateProjectInput) (*Project, error) {
	if projectUpdateIsEmpty(input) {
		return nil, errors.New("no project fields to update")
	}

	req := backlog.UpdateProjectReq{
		Name:                              projectUpdateOptString(input.Name),
		Key:                               projectUpdateOptString(input.Key),
		ChartEnabled:                      projectUpdateOptBool(input.ChartEnabled),
		UseResolvedForChart:               projectUpdateOptBool(input.UseResolvedForChart),
		SubtaskingEnabled:                 projectUpdateOptBool(input.SubtaskingEnabled),
		GrandchildIssueEnabled:            projectUpdateOptBool(input.GrandchildIssueEnabled),
		ProjectLeaderCanEditProjectLeader: projectUpdateOptBool(input.ProjectLeaderCanEditProjectLeader),
		UseWiki:                           projectUpdateOptBool(input.UseWiki),
		UseDocument:                       projectUpdateOptBool(input.UseDocument),
		UseFileSharing:                    projectUpdateOptBool(input.UseFileSharing),
		UseWikiTreeView:                   projectUpdateOptBool(input.UseWikiTreeView),
		UseSubversion:                     projectUpdateOptBool(input.UseSubversion),
		UseGit:                            projectUpdateOptBool(input.UseGit),
		UseOriginalImageSizeAtWiki:        projectUpdateOptBool(input.UseOriginalImageSizeAtWiki),
		TextFormattingRule:                projectUpdateOptString(input.TextFormattingRule),
		Archived:                          projectUpdateOptBool(input.Archived),
		UseDevAttributes:                  projectUpdateOptBool(input.UseDevAttributes),
	}

	res, err := c.backlogClient.UpdateProject(ctx, backlog.NewOptUpdateProjectReq(req), backlog.UpdateProjectParams{
		ProjectIdOrKey: projectIDOrKey,
	})
	if err != nil {
		return nil, err
	}
	return convertGenProject(res), nil
}

// convertGenProject は生成クライアントの Project を api.Project に変換する。
func convertGenProject(p *backlog.Project) *Project {
	return &Project{
		ID:                                p.ID.Or(0),
		ProjectKey:                        p.ProjectKey.Or(""),
		Name:                              p.Name.Or(""),
		ChartEnabled:                      p.ChartEnabled.Or(false),
		UseResolvedForChart:               p.UseResolvedForChart.Or(false),
		SubtaskingEnabled:                 p.SubtaskingEnabled.Or(false),
		ProjectLeaderCanEditProjectLeader: p.ProjectLeaderCanEditProjectLeader.Or(false),
		UseWiki:                           p.UseWiki.Or(false),
		UseFileSharing:                    p.UseFileSharing.Or(false),
		UseWikiTreeView:                   p.UseWikiTreeView.Or(false),
		UseOriginalImageSizeAtWiki:        p.UseOriginalImageSizeAtWiki.Or(false),
		TextFormattingRule:                p.TextFormattingRule.Or(""),
		Archived:                          p.Archived.Or(false),
		DisplayOrder:                      p.DisplayOrder.Or(0),
		UseDevAttributes:                  p.UseDevAttributes.Or(false),
		GrandchildIssueEnabled:            p.GrandchildIssueEnabled.Or(false),
		UseDocument:                       p.UseDocument.Or(false),
		UseSubversion:                     p.UseSubversion.Or(false),
		UseGit:                            p.UseGit.Or(false),
	}
}

// DeleteCategory はカテゴリーを削除する
func (c *Client) DeleteCategory(ctx context.Context, projectIDOrKey string, categoryID int) (*backlog.Category, error) {
	return c.backlogClient.DeleteCategory(ctx, backlog.DeleteCategoryParams{
		ProjectIdOrKey: projectIDOrKey,
		CategoryId:     categoryID,
	})
}

// Version はバージョン/マイルストーン
type Version struct {
	ID             int    `json:"id"`
	ProjectID      int    `json:"projectId"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	StartDate      string `json:"startDate"`
	ReleaseDueDate string `json:"releaseDueDate"`
	Archived       bool   `json:"archived"`
	DisplayOrder   int    `json:"displayOrder"`
}

// GetVersions はバージョン一覧を取得する
func (c *Client) GetVersions(ctx context.Context, projectIDOrKey string) ([]Version, error) {
	resp, err := c.Get(ctx, fmt.Sprintf("/projects/%s/versions", projectIDOrKey), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var versions []Version
	if err := DecodeResponse(resp, &versions); err != nil {
		return nil, err
	}

	return versions, nil
}

// CreateVersionInput はバージョン作成の入力
type CreateVersionInput struct {
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	StartDate      string `json:"startDate,omitempty"`      // YYYY-MM-DD
	ReleaseDueDate string `json:"releaseDueDate,omitempty"` // YYYY-MM-DD
}

// CreateVersion はバージョンを作成する
func (c *Client) CreateVersion(ctx context.Context, projectIDOrKey string, input *CreateVersionInput) (*Version, error) {
	data := url.Values{}
	data.Set("name", input.Name)
	if input.Description != "" {
		data.Set("description", input.Description)
	}
	if input.StartDate != "" {
		data.Set("startDate", input.StartDate)
	}
	if input.ReleaseDueDate != "" {
		data.Set("releaseDueDate", input.ReleaseDueDate)
	}

	resp, err := c.PostForm(ctx, fmt.Sprintf("/projects/%s/versions", projectIDOrKey), data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var version Version
	if err := DecodeResponse(resp, &version); err != nil {
		return nil, err
	}

	return &version, nil
}

// UpdateVersionInput はバージョン更新の入力
type UpdateVersionInput struct {
	Name           string // 必須
	Description    *string
	StartDate      *string // YYYY-MM-DD
	ReleaseDueDate *string // YYYY-MM-DD
	Archived       *bool
}

// UpdateVersion はバージョンを更新する
func (c *Client) UpdateVersion(ctx context.Context, projectIDOrKey string, versionID int, input *UpdateVersionInput) (*Version, error) {
	data := url.Values{}
	data.Set("name", input.Name) // 必須
	if input.Description != nil {
		data.Set("description", *input.Description)
	}
	if input.StartDate != nil {
		data.Set("startDate", *input.StartDate)
	}
	if input.ReleaseDueDate != nil {
		data.Set("releaseDueDate", *input.ReleaseDueDate)
	}
	if input.Archived != nil {
		if *input.Archived {
			data.Set("archived", "true")
		} else {
			data.Set("archived", "false")
		}
	}

	resp, err := c.PatchForm(ctx, fmt.Sprintf("/projects/%s/versions/%d", projectIDOrKey, versionID), data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var version Version
	if err := DecodeResponse(resp, &version); err != nil {
		return nil, err
	}

	return &version, nil
}

// DeleteVersion はバージョンを削除する
func (c *Client) DeleteVersion(ctx context.Context, projectIDOrKey string, versionID int) (*Version, error) {
	resp, err := c.Delete(ctx, fmt.Sprintf("/projects/%s/versions/%d", projectIDOrKey, versionID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var version Version
	if err := DecodeResponse(resp, &version); err != nil {
		return nil, err
	}

	return &version, nil
}

// Status はステータス
type Status struct {
	ID           int    `json:"id"`
	ProjectID    int    `json:"projectId"`
	Name         string `json:"name"`
	Color        string `json:"color"`
	DisplayOrder int    `json:"displayOrder"`
}

// GetStatuses はステータス一覧を取得する
func (c *Client) GetStatuses(ctx context.Context, projectIDOrKey string) ([]Status, error) {
	resp, err := c.Get(ctx, fmt.Sprintf("/projects/%s/statuses", projectIDOrKey), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var statuses []Status
	if err := DecodeResponse(resp, &statuses); err != nil {
		return nil, err
	}

	return statuses, nil
}

// GetProjectUsers はプロジェクトユーザー一覧を取得する
func (c *Client) GetProjectUsers(ctx context.Context, projectIDOrKey string) ([]User, error) {
	resp, err := c.Get(ctx, fmt.Sprintf("/projects/%s/users", projectIDOrKey), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var users []User
	if err := DecodeResponse(resp, &users); err != nil {
		return nil, err
	}

	return users, nil
}
