package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/jcstorino/jira-cli/pkg/adf"
)

// JiraService handles Jira API operations.
type JiraService struct {
	client      *Client
	fieldsCache []*Field
}

// NewJiraService creates a new Jira service.
func NewJiraService(client *Client) *JiraService {
	return &JiraService{client: client}
}

// Issue represents a Jira issue.
type Issue struct {
	ID     string      `json:"id"`
	Key    string      `json:"key"`
	Self   string      `json:"self"`
	Fields IssueFields `json:"fields"`
}

// IssueFields contains the fields of a Jira issue.
type IssueFields struct {
	Summary     string        `json:"summary"`
	Description *ADF          `json:"description,omitempty"`
	Status      *Status       `json:"status,omitempty"`
	Priority    *Priority     `json:"priority,omitempty"`
	IssueType   *IssueType    `json:"issuetype,omitempty"`
	Assignee    *User         `json:"assignee,omitempty"`
	Reporter    *User         `json:"reporter,omitempty"`
	Project     *Project      `json:"project,omitempty"`
	Labels      []string      `json:"labels,omitempty"`
	Created     string        `json:"created,omitempty"`
	Updated     string        `json:"updated,omitempty"`
	Resolution  *Resolution   `json:"resolution,omitempty"`
	Components  []*Component  `json:"components,omitempty"`
	Comment     *Comments     `json:"comment,omitempty"`
	Parent      *Issue        `json:"parent,omitempty"`
	Attachment  []*Attachment `json:"attachment,omitempty"`

	// Extra holds custom field values not captured by the typed fields above.
	// Keys are field IDs like "customfield_10413", values are raw JSON.
	Extra map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON implements custom unmarshaling to capture both standard
// and custom fields. Standard fields are decoded into typed struct fields,
// while custom fields (customfield_*) are preserved as raw JSON in Extra.
func (f *IssueFields) UnmarshalJSON(data []byte) error {
	type Alias IssueFields
	var alias Alias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*f = IssueFields(alias)

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	f.Extra = make(map[string]json.RawMessage)
	for key, val := range raw {
		if strings.HasPrefix(key, "customfield_") {
			f.Extra[key] = val
		}
	}

	return nil
}

// FormatCustomFieldValue extracts a human-readable string from a raw JSON
// custom field value. Handles common Jira field value shapes:
// select/radio, user, ADF, arrays, strings, numbers, null.
func FormatCustomFieldValue(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}

	// Try as object with "value" key (select/radio fields).
	var selectField struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &selectField); err == nil && selectField.Value != "" {
		return selectField.Value
	}

	// Try as object with "displayName" key (user fields).
	var userField struct {
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(raw, &userField); err == nil && userField.DisplayName != "" {
		return userField.DisplayName
	}

	// Try as ADF document.
	var adfField struct {
		Type    string `json:"type"`
		Version int    `json:"version"`
	}
	if err := json.Unmarshal(raw, &adfField); err == nil && adfField.Type == "doc" {
		var adfDoc ADF
		if err := json.Unmarshal(raw, &adfDoc); err == nil {
			return ADFToText(&adfDoc)
		}
	}

	// Try as array.
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err == nil {
		var values []string
		for _, item := range arr {
			formatted := FormatCustomFieldValue(item)
			if formatted != "" {
				values = append(values, formatted)
			}
		}
		return strings.Join(values, ", ")
	}

	// Try as string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}

	// Try as number.
	var n float64
	if err := json.Unmarshal(raw, &n); err == nil {
		if n == float64(int64(n)) {
			return fmt.Sprintf("%d", int64(n))
		}
		return fmt.Sprintf("%g", n)
	}

	return string(raw)
}

// Attachment represents an attachment on an issue.
type Attachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Author   *User  `json:"author,omitempty"`
	Created  string `json:"created"`
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
	Content  string `json:"content"` // URL to download the attachment
}

// ADF represents Atlassian Document Format content.
type ADF struct {
	Type    string       `json:"type"`
	Version int          `json:"version,omitempty"`
	Content []ADFContent `json:"content,omitempty"`
	Text    string       `json:"text,omitempty"`
	Attrs   *ADFAttrs    `json:"attrs,omitempty"`
	Marks   []ADFMark    `json:"marks,omitempty"`
}

// ADFContent represents content within an ADF document.
type ADFContent struct {
	Type    string       `json:"type"`
	Content []ADFContent `json:"content,omitempty"`
	Text    string       `json:"text,omitempty"`
	Attrs   *ADFAttrs    `json:"attrs,omitempty"`
	Marks   []ADFMark    `json:"marks,omitempty"`

	// RawAttrs holds the attrs object exactly as received. The typed Attrs
	// struct models only a subset of ADF attributes and omits zero values, so
	// re-serializing a node through it silently drops keys Jira requires
	// (notably media's empty-but-mandatory "collection"). A node that carries
	// RawAttrs emits it verbatim and ignores Attrs.
	RawAttrs json.RawMessage `json:"-"`
}

// ADFAttrs represents attributes in ADF.
type ADFAttrs struct {
	Level    int    `json:"level,omitempty"`
	URL      string `json:"url,omitempty"`
	Href     string `json:"href,omitempty"`
	Language string `json:"language,omitempty"`
	// Media attributes
	ID         string `json:"id,omitempty"`
	Type       string `json:"type,omitempty"`
	Collection string `json:"collection,omitempty"`
	Alt        string `json:"alt,omitempty"`
	// Width and Height are float64 because mediaSingle carries its width as a
	// percentage of the column, which Jira stores with a fraction (33.333...).
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
	// Panel attributes
	PanelType string `json:"panelType,omitempty"`
	// Expand attributes
	Title string `json:"title,omitempty"`
	// Mention attributes
	Text        string `json:"text,omitempty"`
	AccessLevel string `json:"accessLevel,omitempty"`
	// Table attributes
	Layout string `json:"layout,omitempty"`
	// Table cell attributes
	Colspan int `json:"colspan,omitempty"`
	Rowspan int `json:"rowspan,omitempty"`
	// ADF types column widths as numbers, not integers.
	Colwidth []float64 `json:"colwidth,omitempty"`
	// Task list attributes (taskList/taskItem)
	LocalID string `json:"localId,omitempty"`
	State   string `json:"state,omitempty"`
}

// ADFMark represents text marks in ADF.
type ADFMark struct {
	Type  string    `json:"type"`
	Attrs *ADFAttrs `json:"attrs,omitempty"`

	// See ADFContent.RawAttrs.
	RawAttrs json.RawMessage `json:"-"`
}

// UnmarshalJSON captures the raw attrs object alongside the typed fields so
// that attributes the typed ADFAttrs struct does not model survive a
// round-trip.
func (c *ADFContent) UnmarshalJSON(data []byte) error {
	type alias ADFContent
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*c = ADFContent(a)

	var probe struct {
		Attrs json.RawMessage `json:"attrs"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	// A JSON null is captured as the 4 bytes "null", which is non-empty and so
	// would be re-emitted as "attrs":null. Treat it as absent instead: the
	// typed Attrs then governs, and a node with no attributes emits no key.
	if !bytes.Equal(probe.Attrs, []byte("null")) {
		c.RawAttrs = probe.Attrs
	}
	return nil
}

// MarshalJSON emits RawAttrs verbatim when present, since it came from Jira
// and is authoritative over the typed Attrs field.
func (c ADFContent) MarshalJSON() ([]byte, error) {
	type alias ADFContent
	a := alias(c)
	if len(c.RawAttrs) > 0 {
		a.Attrs = nil
	}

	data, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if len(c.RawAttrs) == 0 {
		return data, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	fields["attrs"] = c.RawAttrs
	return json.Marshal(fields)
}

// UnmarshalJSON captures the raw attrs object alongside the typed fields so
// that attributes the typed ADFAttrs struct does not model survive a
// round-trip.
func (m *ADFMark) UnmarshalJSON(data []byte) error {
	type alias ADFMark
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*m = ADFMark(a)

	var probe struct {
		Attrs json.RawMessage `json:"attrs"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	// See ADFContent.UnmarshalJSON: a JSON null must not become "attrs":null.
	if !bytes.Equal(probe.Attrs, []byte("null")) {
		m.RawAttrs = probe.Attrs
	}
	return nil
}

// MarshalJSON emits RawAttrs verbatim when present, since it came from Jira
// and is authoritative over the typed Attrs field.
func (m ADFMark) MarshalJSON() ([]byte, error) {
	type alias ADFMark
	a := alias(m)
	if len(m.RawAttrs) > 0 {
		a.Attrs = nil
	}

	data, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if len(m.RawAttrs) == 0 {
		return data, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	fields["attrs"] = m.RawAttrs
	return json.Marshal(fields)
}

// Status represents an issue status.
type Status struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description,omitempty"`
	StatusCategory *StatusCategory `json:"statusCategory,omitempty"`
}

// StatusCategory represents a status category.
type StatusCategory struct {
	ID   int    `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Priority represents an issue priority.
type Priority struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	IconURL     string `json:"iconUrl,omitempty"`
	StatusColor string `json:"statusColor,omitempty"`
}

// IssueType represents an issue type.
type IssueType struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Subtask     bool   `json:"subtask"`
}

// User represents a Jira user.
type User struct {
	AccountID    string            `json:"accountId"`
	DisplayName  string            `json:"displayName"`
	EmailAddress string            `json:"emailAddress,omitempty"`
	AccountType  string            `json:"accountType,omitempty"`
	Active       bool              `json:"active"`
	AvatarUrls   map[string]string `json:"avatarUrls,omitempty"`
}

// Project represents a Jira project.
type Project struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Resolution represents an issue resolution.
type Resolution struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Component represents a project component.
type Component struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Comments represents the comment field on an issue.
type Comments struct {
	Comments   []*Comment `json:"comments"`
	MaxResults int        `json:"maxResults"`
	Total      int        `json:"total"`
	StartAt    int        `json:"startAt"`
}

// Comment represents a Jira comment.
type Comment struct {
	ID      string `json:"id"`
	Author  *User  `json:"author,omitempty"`
	Body    *ADF   `json:"body,omitempty"`
	Created string `json:"created,omitempty"`
	Updated string `json:"updated,omitempty"`
}

// Transition represents a workflow transition.
type Transition struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	To   *Status `json:"to,omitempty"`
}

// SearchResult represents the result of a JQL search.
// Note: The new /search/jql endpoint uses nextPageToken for pagination instead of startAt.
type SearchResult struct {
	Issues        []*Issue `json:"issues"`
	Total         int      `json:"total"`
	MaxResults    int      `json:"maxResults"`
	StartAt       int      `json:"startAt"`       // Deprecated: use NextPageToken
	NextPageToken string   `json:"nextPageToken"` // Token for fetching the next page
	IsLast        bool     `json:"isLast"`        // True if this is the last page
}

// TransitionsResponse represents available transitions for an issue.
type TransitionsResponse struct {
	Transitions []*Transition `json:"transitions"`
}

// GetIssue fetches a single issue by key.
func (s *JiraService) GetIssue(ctx context.Context, key string) (*Issue, error) {
	path := fmt.Sprintf("%s/issue/%s", s.client.JiraBaseURL(), key)

	params := url.Values{}
	params.Set("expand", "renderedFields")
	params.Set("fields", "*all")

	var issue Issue
	if err := s.client.Get(ctx, path+"?"+params.Encode(), &issue); err != nil {
		return nil, err
	}

	return &issue, nil
}

// GetAttachment gets attachment metadata by ID.
func (s *JiraService) GetAttachment(ctx context.Context, attachmentID string) (*Attachment, error) {
	path := fmt.Sprintf("%s/attachment/%s", s.client.JiraBaseURL(), attachmentID)

	var attachment Attachment
	if err := s.client.Get(ctx, path, &attachment); err != nil {
		return nil, err
	}

	return &attachment, nil
}

// DownloadAttachment downloads an attachment and returns its content.
func (s *JiraService) DownloadAttachment(ctx context.Context, attachmentID string) ([]byte, string, error) {
	path := fmt.Sprintf("%s/attachment/content/%s", s.client.JiraBaseURL(), attachmentID)

	return s.client.GetRaw(ctx, path)
}

// UploadAttachment uploads a file as an attachment to an issue.
// Returns the list of created attachments (Jira returns an array).
func (s *JiraService) UploadAttachment(ctx context.Context, issueKey, filePath string) ([]*Attachment, error) {
	path := fmt.Sprintf("%s/issue/%s/attachments", s.client.JiraBaseURL(), issueKey)

	var attachments []*Attachment
	if err := s.client.PostMultipart(ctx, path, "file", filePath, &attachments); err != nil {
		return nil, err
	}

	return attachments, nil
}

// SearchOptions contains options for searching issues.
type SearchOptions struct {
	JQL           string
	MaxResults    int
	Fields        []string
	NextPageToken string // Token for pagination (replaces startAt)
}

// Search searches for issues using JQL.
// Uses the new /search/jql endpoint which replaces the deprecated /search endpoint.
func (s *JiraService) Search(ctx context.Context, opts SearchOptions) (*SearchResult, error) {
	path := fmt.Sprintf("%s/search/jql", s.client.JiraBaseURL())

	params := url.Values{}
	params.Set("jql", opts.JQL)
	if opts.MaxResults > 0 {
		params.Set("maxResults", strconv.Itoa(opts.MaxResults))
	}
	if opts.NextPageToken != "" {
		params.Set("nextPageToken", opts.NextPageToken)
	}
	if len(opts.Fields) > 0 {
		params.Set("fields", strings.Join(opts.Fields, ","))
	} else {
		params.Set("fields", "summary,status,priority,issuetype,assignee,reporter,created,updated,labels,project")
	}

	var result SearchResult
	if err := s.client.Get(ctx, path+"?"+params.Encode(), &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// CreateIssueRequest represents a request to create an issue.
type CreateIssueRequest struct {
	Fields CreateIssueFields `json:"fields"`
}

// CreateIssueFields contains fields for creating an issue.
type CreateIssueFields struct {
	Project      *ProjectID             `json:"project"`
	Summary      string                 `json:"summary"`
	Description  *ADF                   `json:"description,omitempty"`
	IssueType    *IssueTypeID           `json:"issuetype"`
	Assignee     *AccountID             `json:"assignee,omitempty"`
	Priority     *PriorityID            `json:"priority,omitempty"`
	Labels       []string               `json:"labels,omitempty"`
	Parent       *ParentID              `json:"parent,omitempty"`
	Security     *SecurityID            `json:"security,omitempty"`
	CustomFields map[string]interface{} `json:"-"` // Merged during marshaling
}

// SecurityID sets an issue security level by its numeric id.
type SecurityID struct {
	ID string `json:"id"`
}

// MarshalJSON implements custom JSON marshaling to include custom fields.
func (r *CreateIssueRequest) MarshalJSON() ([]byte, error) {
	// Build the fields map with standard fields
	fields := map[string]interface{}{
		"project":   r.Fields.Project,
		"summary":   r.Fields.Summary,
		"issuetype": r.Fields.IssueType,
	}

	if r.Fields.Description != nil {
		fields["description"] = r.Fields.Description
	}
	if r.Fields.Assignee != nil {
		fields["assignee"] = r.Fields.Assignee
	}
	if r.Fields.Priority != nil {
		fields["priority"] = r.Fields.Priority
	}
	if len(r.Fields.Labels) > 0 {
		fields["labels"] = r.Fields.Labels
	}
	if r.Fields.Parent != nil {
		fields["parent"] = r.Fields.Parent
	}
	if r.Fields.Security != nil {
		fields["security"] = r.Fields.Security
	}

	// Merge custom fields
	for k, v := range r.Fields.CustomFields {
		fields[k] = v
	}

	return json.Marshal(map[string]interface{}{
		"fields": fields,
	})
}

// ProjectID is used when creating issues.
type ProjectID struct {
	Key string `json:"key"`
}

// IssueTypeID is used when creating issues.
type IssueTypeID struct {
	Name string `json:"name"`
}

// AccountID is used when setting assignee.
type AccountID struct {
	AccountID string `json:"accountId"`
}

// PriorityID is used when setting priority.
type PriorityID struct {
	Name string `json:"name"`
}

// ParentID is used when creating subtasks.
type ParentID struct {
	Key string `json:"key"`
}

// CreateIssueResponse represents the response from creating an issue.
type CreateIssueResponse struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Self string `json:"self"`
}

// CreateIssue creates a new issue.
func (s *JiraService) CreateIssue(ctx context.Context, req *CreateIssueRequest) (*CreateIssueResponse, error) {
	path := fmt.Sprintf("%s/issue", s.client.JiraBaseURL())

	var result CreateIssueResponse
	if err := s.client.Post(ctx, path, req, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// ProjectIssueType represents an issue type available in a project.
type ProjectIssueType struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	Subtask        bool   `json:"subtask"`
	HierarchyLevel int    `json:"hierarchyLevel,omitempty"`
}

// ProjectIssueTypesResponse represents the response from createmeta endpoint.
type ProjectIssueTypesResponse struct {
	IssueTypes []*ProjectIssueType `json:"issueTypes"`
}

// GetProjectIssueTypes gets the available issue types for a project.
func (s *JiraService) GetProjectIssueTypes(ctx context.Context, projectKey string) ([]*ProjectIssueType, error) {
	path := fmt.Sprintf("%s/issue/createmeta/%s/issuetypes", s.client.JiraBaseURL(), projectKey)

	var result ProjectIssueTypesResponse
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result.IssueTypes, nil
}

// GetSubtaskType finds the subtask issue type for a project.
// Returns the first issue type where subtask=true.
func (s *JiraService) GetSubtaskType(ctx context.Context, projectKey string) (*ProjectIssueType, error) {
	types, err := s.GetProjectIssueTypes(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	for _, t := range types {
		if t.Subtask {
			return t, nil
		}
	}

	return nil, nil
}

// FieldMeta represents metadata for a field from the createmeta endpoint.
type FieldMeta struct {
	Required      bool              `json:"required"`
	Schema        *FieldSchema      `json:"schema,omitempty"`
	Name          string            `json:"name"`
	Key           string            `json:"key"`
	FieldID       string            `json:"fieldId"`
	AllowedValues []json.RawMessage `json:"allowedValues,omitempty"`
}

// FieldMetaResponse is the paginated response from the createmeta field endpoint.
type FieldMetaResponse struct {
	MaxResults int          `json:"maxResults"`
	StartAt    int          `json:"startAt"`
	Total      int          `json:"total"`
	Values     []*FieldMeta `json:"values"`
}

// GetFieldOptions gets field metadata (including allowed values) for a project/issue type.
// Uses the createmeta endpoint: /issue/createmeta/{projectKey}/issuetypes/{issueTypeId}
func (s *JiraService) GetFieldOptions(ctx context.Context, projectKey, issueTypeID string) ([]*FieldMeta, error) {
	path := fmt.Sprintf("%s/issue/createmeta/%s/issuetypes/%s",
		s.client.JiraBaseURL(), url.PathEscape(projectKey), url.PathEscape(issueTypeID))

	params := url.Values{}
	params.Set("maxResults", "100")

	var allFields []*FieldMeta
	startAt := 0

	for {
		params.Set("startAt", strconv.Itoa(startAt))
		var result FieldMetaResponse
		if err := s.client.Get(ctx, path+"?"+params.Encode(), &result); err != nil {
			return nil, err
		}
		allFields = append(allFields, result.Values...)
		if startAt+result.MaxResults >= result.Total {
			break
		}
		startAt += result.MaxResults
	}

	return allFields, nil
}

// SecurityLevel represents an issue security level available in a project.
type SecurityLevel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type projectSecurityLevelsResponse struct {
	Levels []*SecurityLevel `json:"levels"`
}

// GetProjectSecurityLevels returns a project's available issue security
// levels. Since the security-level field is absent from createmeta (not on
// the create screen), this endpoint is the source to discover and resolve
// levels. A project with no issue-security scheme returns an empty list.
func (s *JiraService) GetProjectSecurityLevels(ctx context.Context, projectKey string) ([]*SecurityLevel, error) {
	path := fmt.Sprintf("%s/project/%s/securitylevel", s.client.JiraBaseURL(), url.PathEscape(projectKey))

	var result projectSecurityLevelsResponse
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result.Levels, nil
}

// validateRawPath confines a passthrough path to the selected REST base. The path
// component is required to be plain — no scheme/host (which would point at
// another host), and no "%", ";", or "\" (percent-encoding, Tomcat path
// parameters, and backslashes each smuggle a decoded ".." past a segment scan
// and out of the REST base, and double-encoding defeats any decode-then-scan).
// An allowlist ("plain segments only") closes that whole bypass class where a
// blocklist would chase each encoding. Encoded values belong in the query
// string, which is left untouched. This is a namespace guardrail, not an authz
// boundary: the caller is already authenticated as themselves and could reach
// any endpoint their own credentials permit — the guard only keeps the command
// behaving as documented.
func validateRawPath(apiPath string) error {
	u, err := url.Parse(apiPath)
	if err != nil {
		return fmt.Errorf("invalid path %q: %w", apiPath, err)
	}
	if u.IsAbs() || u.Host != "" {
		return fmt.Errorf("path must be relative to the Jira REST base, not an absolute URL: %q", apiPath)
	}

	// Path component only (before any "?" query or "#" fragment).
	rawPath := apiPath
	if i := strings.IndexAny(rawPath, "?#"); i >= 0 {
		rawPath = rawPath[:i]
	}
	if strings.ContainsAny(rawPath, `%;\`) {
		return fmt.Errorf("path must be plain (no %%-encoding, ';', or '\\'); put encoded values in the query string: %q", apiPath)
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == ".." {
			return fmt.Errorf("path must not contain %q segments: %q", "..", apiPath)
		}
	}
	return nil
}

// RawGetVersion performs a read-only GET against a path relative to the Jira
// platform REST base of the given API version (e.g. "issue/NX-1/editmeta") and
// returns the raw JSON body. It is the escape hatch for endpoints atl does not
// model as first-class commands. Both halves of the URL are constrained: the
// version against an allowlist, and the path via validateRawPath, so the request
// cannot reach another host or climb out of the selected REST base.
func (s *JiraService) RawGetVersion(ctx context.Context, apiVersion, apiPath string) (json.RawMessage, error) {
	if err := validateRawPath(apiPath); err != nil {
		return nil, err
	}
	base, err := s.client.JiraBaseURLVersion(apiVersion)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("%s/%s", base, strings.TrimPrefix(apiPath, "/"))

	var result json.RawMessage
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result, nil
}

// GetPriorities gets all available priorities in the Jira instance.
func (s *JiraService) GetPriorities(ctx context.Context) ([]*Priority, error) {
	path := fmt.Sprintf("%s/priority", s.client.JiraBaseURL())

	var result []*Priority
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result, nil
}

// UpdateIssueRequest represents a request to update an issue.
type UpdateIssueRequest struct {
	Fields map[string]interface{} `json:"fields,omitempty"`
	Update map[string][]UpdateOp  `json:"update,omitempty"`
}

// UpdateOp represents an update operation.
type UpdateOp struct {
	Add    interface{} `json:"add,omitempty"`
	Remove interface{} `json:"remove,omitempty"`
	Set    interface{} `json:"set,omitempty"`
}

// UpdateIssue updates an existing issue.
func (s *JiraService) UpdateIssue(ctx context.Context, key string, req *UpdateIssueRequest) error {
	path := fmt.Sprintf("%s/issue/%s", s.client.JiraBaseURL(), key)
	return s.client.Put(ctx, path, req, nil)
}

// GetTransitions gets available transitions for an issue.
func (s *JiraService) GetTransitions(ctx context.Context, key string) ([]*Transition, error) {
	path := fmt.Sprintf("%s/issue/%s/transitions", s.client.JiraBaseURL(), key)

	var result TransitionsResponse
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result.Transitions, nil
}

// TransitionRequest represents a request to transition an issue.
type TransitionRequest struct {
	Transition TransitionID           `json:"transition"`
	Fields     map[string]interface{} `json:"fields,omitempty"`
}

// TransitionID identifies a transition.
type TransitionID struct {
	ID string `json:"id"`
}

// TransitionIssue transitions an issue to a new status.
// Optional fields can be set during the transition.
func (s *JiraService) TransitionIssue(ctx context.Context, key string, transitionID string, fields map[string]interface{}) error {
	path := fmt.Sprintf("%s/issue/%s/transitions", s.client.JiraBaseURL(), key)
	req := &TransitionRequest{
		Transition: TransitionID{ID: transitionID},
		Fields:     fields,
	}
	return s.client.Post(ctx, path, req, nil)
}

// CommentVisibility represents visibility restrictions for a comment.
type CommentVisibility struct {
	Type       string `json:"type"`                 // "role" or "group"
	Value      string `json:"value"`                // role name or group name
	Identifier string `json:"identifier,omitempty"` // group ID (for group type)
}

// CommentProperty is an entity property stored on a comment.
type CommentProperty struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// AddCommentRequest represents a request to add a comment.
type AddCommentRequest struct {
	Body       *ADF               `json:"body"`
	Visibility *CommentVisibility `json:"visibility,omitempty"`
	Properties []CommentProperty  `json:"properties,omitempty"`
}

// CommentOptions contains options for adding/editing comments.
type CommentOptions struct {
	Body           string
	BodyADF        *ADF   // when non-nil, posted as-is; Body is ignored
	VisibilityType string // "role" or "group"
	VisibilityName string // role name or group name
	Internal       bool   // Jira Service Management internal note (hidden from customers)
}

// commentBodyADF resolves the ADF document to post. A caller that has already
// built ADF supplies BodyADF; otherwise Body is treated as Markdown and mentions
// are resolved against the Jira instance.
func (s *JiraService) commentBodyADF(ctx context.Context, opts *CommentOptions) (*ADF, error) {
	if opts.BodyADF != nil {
		return opts.BodyADF, nil
	}
	return TextToADFWithResolver(ctx, opts.Body, s)
}

// AddComment adds a comment to an issue.
func (s *JiraService) AddComment(ctx context.Context, key string, body string) (*Comment, error) {
	return s.AddCommentWithOptions(ctx, key, &CommentOptions{Body: body})
}

type issueProjectResponse struct {
	Fields struct {
		Project struct {
			ProjectTypeKey string `json:"projectTypeKey"`
		} `json:"project"`
	} `json:"fields"`
}

// isServiceDeskIssue reports whether the issue belongs to a Jira Service Management project.
func (s *JiraService) isServiceDeskIssue(ctx context.Context, key string) (bool, error) {
	path := fmt.Sprintf("%s/issue/%s?fields=project", s.client.JiraBaseURL(), key)

	var result issueProjectResponse
	if err := s.client.Get(ctx, path, &result); err != nil {
		return false, err
	}

	return result.Fields.Project.ProjectTypeKey == "service_desk", nil
}

// AddCommentWithOptions adds a comment with optional visibility restrictions.
// An internal comment is only accepted on Jira Service Management issues.
func (s *JiraService) AddCommentWithOptions(ctx context.Context, key string, opts *CommentOptions) (*Comment, error) {
	path := fmt.Sprintf("%s/issue/%s/comment", s.client.JiraBaseURL(), key)

	if opts.Internal {
		isServiceDesk, err := s.isServiceDeskIssue(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("failed to check project type: %w", err)
		}
		if !isServiceDesk {
			return nil, fmt.Errorf("internal comments are only supported on Jira Service Management issues; %s is not in a service project", key)
		}
	}

	body, err := s.commentBodyADF(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to process mentions: %w", err)
	}

	req := &AddCommentRequest{
		Body: body,
	}

	if opts.VisibilityType != "" && opts.VisibilityName != "" {
		req.Visibility = &CommentVisibility{
			Type:  opts.VisibilityType,
			Value: opts.VisibilityName,
		}
	}

	// Jira Service Management treats comments created through the platform API
	// as public replies unless this property marks them internal.
	if opts.Internal {
		req.Properties = []CommentProperty{{
			Key:   "sd.public.comment",
			Value: map[string]bool{"internal": true},
		}}
	}

	var result Comment
	if err := s.client.Post(ctx, path, req, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// GetComment gets a single comment by ID.
func (s *JiraService) GetComment(ctx context.Context, key string, commentID string) (*Comment, error) {
	path := fmt.Sprintf("%s/issue/%s/comment/%s", s.client.JiraBaseURL(), key, commentID)

	var result Comment
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// GetComments gets comments for an issue.
func (s *JiraService) GetComments(ctx context.Context, key string) ([]*Comment, error) {
	path := fmt.Sprintf("%s/issue/%s/comment", s.client.JiraBaseURL(), key)

	var result Comments
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result.Comments, nil
}

// UpdateComment updates an existing comment.
func (s *JiraService) UpdateComment(ctx context.Context, key string, commentID string, opts *CommentOptions) (*Comment, error) {
	path := fmt.Sprintf("%s/issue/%s/comment/%s", s.client.JiraBaseURL(), key, commentID)

	body, err := s.commentBodyADF(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to process mentions: %w", err)
	}

	req := &AddCommentRequest{
		Body: body,
	}

	if opts.VisibilityType != "" && opts.VisibilityName != "" {
		req.Visibility = &CommentVisibility{
			Type:  opts.VisibilityType,
			Value: opts.VisibilityName,
		}
	}

	var result Comment
	if err := s.client.Put(ctx, path, req, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// DeleteComment deletes a comment.
func (s *JiraService) DeleteComment(ctx context.Context, key string, commentID string) error {
	path := fmt.Sprintf("%s/issue/%s/comment/%s", s.client.JiraBaseURL(), key, commentID)
	return s.client.Delete(ctx, path)
}

// AssignIssue assigns an issue to a user.
func (s *JiraService) AssignIssue(ctx context.Context, key string, accountID string) error {
	path := fmt.Sprintf("%s/issue/%s/assignee", s.client.JiraBaseURL(), key)

	var body interface{}
	if accountID == "" {
		body = map[string]interface{}{"accountId": nil}
	} else {
		body = map[string]string{"accountId": accountID}
	}

	return s.client.Put(ctx, path, body, nil)
}

// GetMyself gets the current user.
func (s *JiraService) GetMyself(ctx context.Context) (*User, error) {
	path := fmt.Sprintf("%s/myself", s.client.JiraBaseURL())

	var user User
	if err := s.client.Get(ctx, path, &user); err != nil {
		return nil, err
	}

	return &user, nil
}

// SearchUsers searches for users.
func (s *JiraService) SearchUsers(ctx context.Context, query string) ([]*User, error) {
	return s.searchUsersPage(ctx, query, 0, 0)
}

// searchUsersPage fetches one page of the user search; maxResults 0 keeps
// Jira's default page size.
func (s *JiraService) searchUsersPage(ctx context.Context, query string, startAt, maxResults int) ([]*User, error) {
	path := fmt.Sprintf("%s/user/search", s.client.JiraBaseURL())

	params := url.Values{}
	params.Set("query", query)
	if startAt > 0 {
		params.Set("startAt", strconv.Itoa(startAt))
	}
	if maxResults > 0 {
		params.Set("maxResults", strconv.Itoa(maxResults))
	}

	var users []*User
	if err := s.client.Get(ctx, path+"?"+params.Encode(), &users); err != nil {
		return nil, err
	}

	return users, nil
}

// GetUser fetches a user by account id.
func (s *JiraService) GetUser(ctx context.Context, accountID string) (*User, error) {
	params := url.Values{}
	params.Set("accountId", accountID)
	path := fmt.Sprintf("%s/user?%s", s.client.JiraBaseURL(), params.Encode())

	var user User
	if err := s.client.Get(ctx, path, &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// IssueLinkType represents a type of issue link.
type IssueLinkType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Inward  string `json:"inward"`
	Outward string `json:"outward"`
}

// IssueLinkTypesResponse represents the response from getting link types.
type IssueLinkTypesResponse struct {
	IssueLinkTypes []*IssueLinkType `json:"issueLinkTypes"`
}

// GetIssueLinkTypes gets all available issue link types.
func (s *JiraService) GetIssueLinkTypes(ctx context.Context) ([]*IssueLinkType, error) {
	path := fmt.Sprintf("%s/issueLinkType", s.client.JiraBaseURL())

	var result IssueLinkTypesResponse
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result.IssueLinkTypes, nil
}

// CreateIssueLinkRequest represents a request to create an issue link.
type CreateIssueLinkRequest struct {
	Type         *IssueLinkTypeID `json:"type"`
	InwardIssue  *IssueKeyID      `json:"inwardIssue"`
	OutwardIssue *IssueKeyID      `json:"outwardIssue"`
}

// IssueLinkTypeID identifies a link type by name.
type IssueLinkTypeID struct {
	Name string `json:"name"`
}

// IssueKeyID identifies an issue by key.
type IssueKeyID struct {
	Key string `json:"key"`
}

// CreateIssueLink creates a link between two issues.
func (s *JiraService) CreateIssueLink(ctx context.Context, inwardKey, outwardKey, linkTypeName string) error {
	path := fmt.Sprintf("%s/issueLink", s.client.JiraBaseURL())

	req := &CreateIssueLinkRequest{
		Type:         &IssueLinkTypeID{Name: linkTypeName},
		InwardIssue:  &IssueKeyID{Key: inwardKey},
		OutwardIssue: &IssueKeyID{Key: outwardKey},
	}

	return s.client.Post(ctx, path, req, nil)
}

// IssueLink represents a link between two issues as returned by the issue fields.
type IssueLink struct {
	ID           string         `json:"id"`
	Type         *IssueLinkType `json:"type"`
	InwardIssue  *LinkedIssue   `json:"inwardIssue,omitempty"`
	OutwardIssue *LinkedIssue   `json:"outwardIssue,omitempty"`
}

// LinkedIssue represents the linked issue summary in a link response.
type LinkedIssue struct {
	Key    string             `json:"key"`
	Fields *LinkedIssueFields `json:"fields,omitempty"`
}

// LinkedIssueFields contains summary fields for a linked issue.
type LinkedIssueFields struct {
	Summary string `json:"summary"`
}

// issueLinksResponse is used to parse issuelinks from the issue fields.
type issueLinksResponse struct {
	Fields struct {
		IssueLinks []*IssueLink `json:"issuelinks"`
	} `json:"fields"`
}

// GetIssueLinks returns all issue links for the given issue key.
func (s *JiraService) GetIssueLinks(ctx context.Context, issueKey string) ([]*IssueLink, error) {
	path := fmt.Sprintf("%s/issue/%s?fields=issuelinks", s.client.JiraBaseURL(), issueKey)

	var result issueLinksResponse
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}

	return result.Fields.IssueLinks, nil
}

// DeleteIssueLink deletes an issue link by its ID.
func (s *JiraService) DeleteIssueLink(ctx context.Context, linkID string) error {
	path := fmt.Sprintf("%s/issueLink/%s", s.client.JiraBaseURL(), linkID)
	return s.client.Delete(ctx, path)
}

// RemoteLink represents a remote/web link on an issue.
type RemoteLink struct {
	ID           int               `json:"id"`
	Self         string            `json:"self,omitempty"`
	GlobalID     string            `json:"globalId,omitempty"`
	Application  *RemoteLinkApp    `json:"application,omitempty"`
	Relationship string            `json:"relationship,omitempty"`
	Object       *RemoteLinkObject `json:"object"`
}

// RemoteLinkApp represents the application info for a remote link.
type RemoteLinkApp struct {
	Type string `json:"type,omitempty"`
	Name string `json:"name,omitempty"`
}

// RemoteLinkObject represents the linked object details.
type RemoteLinkObject struct {
	URL     string            `json:"url"`
	Title   string            `json:"title"`
	Summary string            `json:"summary,omitempty"`
	Icon    *RemoteLinkIcon   `json:"icon,omitempty"`
	Status  *RemoteLinkStatus `json:"status,omitempty"`
}

// RemoteLinkIcon represents an icon for a remote link.
type RemoteLinkIcon struct {
	URL16x16 string `json:"url16x16,omitempty"`
	Title    string `json:"title,omitempty"`
}

// RemoteLinkStatus represents the status of a remote link.
type RemoteLinkStatus struct {
	Resolved bool            `json:"resolved,omitempty"`
	Icon     *RemoteLinkIcon `json:"icon,omitempty"`
}

// GetRemoteLinks gets all remote/web links for an issue.
func (s *JiraService) GetRemoteLinks(ctx context.Context, issueKey string) ([]*RemoteLink, error) {
	path := fmt.Sprintf("%s/issue/%s/remotelink", s.client.JiraBaseURL(), issueKey)

	var links []*RemoteLink
	if err := s.client.Get(ctx, path, &links); err != nil {
		return nil, err
	}

	return links, nil
}

// CreateRemoteLinkRequest represents a request to create a remote link.
type CreateRemoteLinkRequest struct {
	GlobalID     string            `json:"globalId,omitempty"`
	Application  *RemoteLinkApp    `json:"application,omitempty"`
	Relationship string            `json:"relationship,omitempty"`
	Object       *RemoteLinkObject `json:"object"`
}

// CreateRemoteLink creates a remote/web link on an issue.
func (s *JiraService) CreateRemoteLink(ctx context.Context, issueKey, url, title, summary string) (*RemoteLink, error) {
	path := fmt.Sprintf("%s/issue/%s/remotelink", s.client.JiraBaseURL(), issueKey)

	req := &CreateRemoteLinkRequest{
		Object: &RemoteLinkObject{
			URL:     url,
			Title:   title,
			Summary: summary,
		},
	}

	var result RemoteLink
	if err := s.client.Post(ctx, path, req, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// DeleteRemoteLink deletes a remote/web link from an issue.
func (s *JiraService) DeleteRemoteLink(ctx context.Context, issueKey string, linkID int) error {
	path := fmt.Sprintf("%s/issue/%s/remotelink/%d", s.client.JiraBaseURL(), issueKey, linkID)
	return s.client.Delete(ctx, path)
}

// Field represents a Jira field definition.
type Field struct {
	ID          string       `json:"id"`
	Key         string       `json:"key"`
	Name        string       `json:"name"`
	Custom      bool         `json:"custom"`
	Orderable   bool         `json:"orderable"`
	Navigable   bool         `json:"navigable"`
	Searchable  bool         `json:"searchable"`
	Schema      *FieldSchema `json:"schema,omitempty"`
	ClauseNames []string     `json:"clauseNames,omitempty"`
}

// FieldSchema describes the type of a field.
type FieldSchema struct {
	Type     string `json:"type"`
	Items    string `json:"items,omitempty"`
	System   string `json:"system,omitempty"`
	Custom   string `json:"custom,omitempty"`
	CustomID int    `json:"customId,omitempty"`
}

// GetFields gets all field definitions.
func (s *JiraService) GetFields(ctx context.Context) ([]*Field, error) {
	if s.fieldsCache != nil {
		return s.fieldsCache, nil
	}

	path := fmt.Sprintf("%s/field", s.client.JiraBaseURL())

	var fields []*Field
	if err := s.client.Get(ctx, path, &fields); err != nil {
		return nil, err
	}

	s.fieldsCache = fields
	return fields, nil
}

// GetFieldByName finds a field by name and returns it.
// Returns nil if not found.
func (s *JiraService) GetFieldByName(ctx context.Context, name string) (*Field, error) {
	fields, err := s.GetFields(ctx)
	if err != nil {
		return nil, err
	}

	nameLower := strings.ToLower(name)
	for _, f := range fields {
		if strings.ToLower(f.Name) == nameLower {
			return f, nil
		}
	}

	return nil, nil
}

// GetFieldByID finds a field by its ID (e.g., "customfield_10016") and returns it.
// Returns nil if not found.
func (s *JiraService) GetFieldByID(ctx context.Context, id string) (*Field, error) {
	fields, err := s.GetFields(ctx)
	if err != nil {
		return nil, err
	}

	for _, f := range fields {
		if f.ID == id {
			return f, nil
		}
	}

	return nil, nil
}

// GetFlaggedField finds the "Flagged" custom field.
// Returns the field or nil if not found.
func (s *JiraService) GetFlaggedField(ctx context.Context) (*Field, error) {
	fields, err := s.GetFields(ctx)
	if err != nil {
		return nil, err
	}

	for _, f := range fields {
		// The Flagged field has untranslatedName or name "Flagged"
		if f.Name == "Flagged" || strings.EqualFold(f.Name, "Flagged") {
			return f, nil
		}
	}

	return nil, nil
}

// FlagIssue flags an issue (adds the Impediment flag).
func (s *JiraService) FlagIssue(ctx context.Context, issueKey string) error {
	// First, find the Flagged field ID
	field, err := s.GetFlaggedField(ctx)
	if err != nil {
		return fmt.Errorf("failed to get Flagged field: %w", err)
	}
	if field == nil {
		return fmt.Errorf("flagged field not found: make sure the Flagged field is available in your Jira instance")
	}

	path := fmt.Sprintf("%s/issue/%s", s.client.JiraBaseURL(), issueKey)

	body := map[string]interface{}{
		"fields": map[string]interface{}{
			field.ID: []map[string]string{
				{"value": "Impediment"},
			},
		},
	}

	return s.client.Put(ctx, path, body, nil)
}

// UnflagIssue removes the flag from an issue.
func (s *JiraService) UnflagIssue(ctx context.Context, issueKey string) error {
	// First, find the Flagged field ID
	field, err := s.GetFlaggedField(ctx)
	if err != nil {
		return fmt.Errorf("failed to get Flagged field: %w", err)
	}
	if field == nil {
		return fmt.Errorf("flagged field not found: make sure the Flagged field is available in your Jira instance")
	}

	path := fmt.Sprintf("%s/issue/%s", s.client.JiraBaseURL(), issueKey)

	body := map[string]interface{}{
		"fields": map[string]interface{}{
			field.ID: []map[string]string{},
		},
	}

	return s.client.Put(ctx, path, body, nil)
}

// IsIssueFlagged checks if an issue is flagged.
func (s *JiraService) IsIssueFlagged(ctx context.Context, issueKey string) (bool, error) {
	// First, find the Flagged field ID
	field, err := s.GetFlaggedField(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to get Flagged field: %w", err)
	}
	if field == nil {
		return false, nil // No flagged field means can't be flagged
	}

	// Get the issue with the flagged field
	path := fmt.Sprintf("%s/issue/%s?fields=%s", s.client.JiraBaseURL(), issueKey, field.ID)

	var result struct {
		Fields map[string]interface{} `json:"fields"`
	}

	if err := s.client.Get(ctx, path, &result); err != nil {
		return false, err
	}

	// Check if the field has a value
	if result.Fields == nil {
		return false, nil
	}

	flagValue := result.Fields[field.ID]
	if flagValue == nil {
		return false, nil
	}

	// The field value is an array of objects with "value" keys
	if arr, ok := flagValue.([]interface{}); ok {
		return len(arr) > 0, nil
	}

	return false, nil
}

// Sprint represents a Jira sprint.
type Sprint struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	State         string `json:"state"` // future, active, closed
	StartDate     string `json:"startDate,omitempty"`
	EndDate       string `json:"endDate,omitempty"`
	OriginBoardID int    `json:"originBoardId,omitempty"`
	Goal          string `json:"goal,omitempty"`
}

// SprintsResponse represents a paginated list of sprints.
type SprintsResponse struct {
	MaxResults int       `json:"maxResults"`
	StartAt    int       `json:"startAt"`
	IsLast     bool      `json:"isLast"`
	Values     []*Sprint `json:"values"`
}

// Board represents a Jira board.
type Board struct {
	ID       int            `json:"id"`
	Name     string         `json:"name"`
	Type     string         `json:"type"` // scrum, kanban
	Location *BoardLocation `json:"location,omitempty"`
}

// BoardLocation represents the location of a board.
type BoardLocation struct {
	ProjectID  int    `json:"projectId"`
	ProjectKey string `json:"projectKey"`
	Name       string `json:"displayName"`
}

// BoardsResponse represents a paginated list of boards.
type BoardsResponse struct {
	MaxResults int      `json:"maxResults"`
	StartAt    int      `json:"startAt"`
	IsLast     bool     `json:"isLast"`
	Values     []*Board `json:"values"`
}

// GetBoards gets all boards, optionally filtered by project.
func (s *JiraService) GetBoards(ctx context.Context, projectKey string) ([]*Board, error) {
	path := fmt.Sprintf("%s/board", s.client.AgileBaseURL())

	params := url.Values{}
	if projectKey != "" {
		params.Set("projectKeyOrId", projectKey)
	}
	params.Set("maxResults", "100")

	var result BoardsResponse
	if err := s.client.Get(ctx, path+"?"+params.Encode(), &result); err != nil {
		return nil, err
	}

	return result.Values, nil
}

// GetSprints gets sprints for a board.
func (s *JiraService) GetSprints(ctx context.Context, boardID int, state string) ([]*Sprint, error) {
	basePath := fmt.Sprintf("%s/board/%d/sprint", s.client.AgileBaseURL(), boardID)

	// The Agile sprint endpoint paginates and caps the page size server-side
	// (typically 50), so a board with many sprints requires following startAt
	// until isLast. Accumulate every page to return the full set.
	const (
		pageSize = 50
		maxPages = 1000 // safety bound: >> any real board, guards a non-advancing server
	)
	var all []*Sprint
	for startAt, page := 0, 0; page < maxPages; page++ {
		params := url.Values{}
		if state != "" {
			params.Set("state", state)
		}
		params.Set("startAt", strconv.Itoa(startAt))
		params.Set("maxResults", strconv.Itoa(pageSize))

		var result SprintsResponse
		if err := s.client.Get(ctx, basePath+"?"+params.Encode(), &result); err != nil {
			return nil, err
		}
		all = append(all, result.Values...)

		// Terminate on the last page. A short page (fewer than requested) also
		// means the last page, which guards the loop even if a non-conformant
		// server omits isLast or fails to advance on startAt.
		if result.IsLast || len(result.Values) < pageSize {
			break
		}
		// Advance by the count actually returned, not the requested size, so a
		// short non-final page never skips records.
		startAt += len(result.Values)
	}

	return all, nil
}

// MoveIssuesToSprint moves issues to a sprint.
func (s *JiraService) MoveIssuesToSprint(ctx context.Context, sprintID int, issueKeys []string) error {
	path := fmt.Sprintf("%s/sprint/%d/issue", s.client.AgileBaseURL(), sprintID)

	body := map[string]interface{}{
		"issues": issueKeys,
	}

	return s.client.Post(ctx, path, body, nil)
}

// RemoveIssuesFromSprint moves issues to the backlog (removes from sprint).
func (s *JiraService) RemoveIssuesFromSprint(ctx context.Context, issueKeys []string) error {
	path := fmt.Sprintf("%s/backlog/issue", s.client.AgileBaseURL())

	body := map[string]interface{}{
		"issues": issueKeys,
	}

	return s.client.Post(ctx, path, body, nil)
}

// CreateSprint creates a new sprint. The body must include name and
// originBoardId; goal/startDate/endDate are optional. Returns the created sprint.
func (s *JiraService) CreateSprint(ctx context.Context, body map[string]any) (*Sprint, error) {
	path := fmt.Sprintf("%s/sprint", s.client.AgileBaseURL())
	var result Sprint
	if err := s.client.Post(ctx, path, body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateSprint partially updates a sprint (name, goal, dates, or state).
// It uses the Agile partial-update verb (POST): only fields present in body are
// modified. PUT performs a full replace that nulls any omitted field, which
// would wipe unrelated sprint data when sending a partial body (e.g. state-only).
func (s *JiraService) UpdateSprint(ctx context.Context, sprintID int, body map[string]any) (*Sprint, error) {
	path := fmt.Sprintf("%s/sprint/%d", s.client.AgileBaseURL(), sprintID)
	var result Sprint
	if err := s.client.Post(ctx, path, body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetSprint fetches a single sprint by ID.
func (s *JiraService) GetSprint(ctx context.Context, sprintID int) (*Sprint, error) {
	path := fmt.Sprintf("%s/sprint/%d", s.client.AgileBaseURL(), sprintID)
	var result Sprint
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RankIssuesBefore ranks issues before a target issue.
// The issues will be placed directly before rankBeforeIssue in the backlog/board order.
func (s *JiraService) RankIssuesBefore(ctx context.Context, issueKeys []string, rankBeforeIssue string) error {
	path := fmt.Sprintf("%s/issue/rank", s.client.AgileBaseURL())

	body := map[string]interface{}{
		"issues":          issueKeys,
		"rankBeforeIssue": rankBeforeIssue,
	}

	return s.client.Put(ctx, path, body, nil)
}

// RankIssuesAfter ranks issues after a target issue.
// The issues will be placed directly after rankAfterIssue in the backlog/board order.
func (s *JiraService) RankIssuesAfter(ctx context.Context, issueKeys []string, rankAfterIssue string) error {
	path := fmt.Sprintf("%s/issue/rank", s.client.AgileBaseURL())

	body := map[string]interface{}{
		"issues":         issueKeys,
		"rankAfterIssue": rankAfterIssue,
	}

	return s.client.Put(ctx, path, body, nil)
}

// RankIssuesToTop ranks issues to the top of the backlog.
func (s *JiraService) RankIssuesToTop(ctx context.Context, issueKeys []string, boardID int) error {
	// Get the first issue on the board to rank before it
	path := fmt.Sprintf("%s/board/%d/issue", s.client.AgileBaseURL(), boardID)

	params := url.Values{}
	params.Set("maxResults", "1")

	var result struct {
		Issues []struct {
			Key string `json:"key"`
		} `json:"issues"`
	}

	if err := s.client.Get(ctx, path+"?"+params.Encode(), &result); err != nil {
		return err
	}

	if len(result.Issues) == 0 {
		// No issues on board, nothing to rank against
		return nil
	}

	// If the first issue is already one we're ranking, we're done
	for _, key := range issueKeys {
		if key == result.Issues[0].Key {
			return nil
		}
	}

	return s.RankIssuesBefore(ctx, issueKeys, result.Issues[0].Key)
}

// GetBoardIssues gets issues on a board.
func (s *JiraService) GetBoardIssues(ctx context.Context, boardID int, maxResults int) ([]*Issue, error) {
	path := fmt.Sprintf("%s/board/%d/issue", s.client.AgileBaseURL(), boardID)

	params := url.Values{}
	if maxResults > 0 {
		params.Set("maxResults", fmt.Sprintf("%d", maxResults))
	} else {
		params.Set("maxResults", "50")
	}

	var result struct {
		Issues []*Issue `json:"issues"`
	}

	if err := s.client.Get(ctx, path+"?"+params.Encode(), &result); err != nil {
		return nil, err
	}

	return result.Issues, nil
}

// ChangelogEntry represents a single changelog entry for an issue.
type ChangelogEntry struct {
	ID      string           `json:"id"`
	Author  *User            `json:"author,omitempty"`
	Created string           `json:"created"`
	Items   []*ChangelogItem `json:"items"`
}

// ChangelogItem represents a single field change within a changelog entry.
type ChangelogItem struct {
	Field      string `json:"field"`
	FieldType  string `json:"fieldtype"`
	FieldID    string `json:"fieldId,omitempty"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	FromString string `json:"fromString,omitempty"`
	ToString   string `json:"toString,omitempty"`
}

// ChangelogResponse represents a paginated list of changelog entries.
type ChangelogResponse struct {
	StartAt    int               `json:"startAt"`
	MaxResults int               `json:"maxResults"`
	Total      int               `json:"total"`
	IsLast     bool              `json:"isLast"`
	Values     []*ChangelogEntry `json:"values"`
}

// GetChangelog fetches the changelog for an issue.
// Use startAt for pagination (0-indexed). Returns up to 100 entries per call.
func (s *JiraService) GetChangelog(ctx context.Context, issueKey string, startAt int) (*ChangelogResponse, error) {
	path := fmt.Sprintf("%s/issue/%s/changelog", s.client.JiraBaseURL(), issueKey)

	params := url.Values{}
	params.Set("startAt", strconv.Itoa(startAt))
	params.Set("maxResults", "100")

	var result ChangelogResponse
	if err := s.client.Get(ctx, path+"?"+params.Encode(), &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// TextToADF converts plain text or markdown to Atlassian Document Format.
// Supports markdown syntax including: headings (#), bold (**), italic (*),
// inline code (`), code blocks (```), links, bullet lists (-/*), ordered lists,
// blockquotes (>), and horizontal rules (---).
func TextToADF(text string) *ADF {
	return MarkdownToADF(text)
}

// The user search behind a name mention reads pages of mentionSearchPageSize
// until an empty page. Jira may return a short page before the last one, so
// only an empty page ends the scan. mentionSearchMaxResults is the most
// accounts read; a search that reaches it may be missing a namesake, so the
// mention fails instead of claiming the name is unique.
const (
	mentionSearchPageSize   = 100
	mentionSearchMaxResults = 1000
)

// errMentionSearchCapped reports a user search that hit mentionSearchMaxResults.
var errMentionSearchCapped = fmt.Errorf("more than %d accounts match", mentionSearchMaxResults)

// NewMentionResolver returns a MentionResolver that looks up users via the Jira
// API. A name that matches no account, or several equally ranked accounts,
// returns an error so the caller never posts a mention to nobody or to the
// wrong person.
func (s *JiraService) NewMentionResolver() MentionResolver {
	return func(ctx context.Context, displayName string) (string, error) {
		users, err := s.searchUsersAll(ctx, displayName)
		if errors.Is(err, errMentionSearchCapped) {
			return "", fmt.Errorf("mention @[%s]: %w: %w; write @[id:<accountId>]", displayName, ErrMentionAmbiguous, err)
		}
		if err != nil {
			return "", err
		}
		user, err := selectMentionUser(displayName, users)
		if err != nil {
			return "", err
		}
		return user.AccountID, nil
	}
}

// searchUsersAll returns every account the search yields, each once with its
// latest copy (offset paging over a live directory can repeat an account on
// adjacent pages). An empty page ends the scan. A page at
// mentionSearchMaxResults only confirms it: complete when the page adds no new
// account, capped otherwise.
func (s *JiraService) searchUsersAll(ctx context.Context, query string) ([]*User, error) {
	var all []*User
	index := map[string]int{}
	for startAt := 0; ; startAt += mentionSearchPageSize {
		page, err := s.searchUsersPage(ctx, query, startAt, mentionSearchPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			return all, nil
		}
		added := 0
		for _, u := range page {
			if u == nil {
				continue
			}
			if i, ok := index[u.AccountID]; ok {
				all[i] = u
				continue
			}
			index[u.AccountID] = len(all)
			all = append(all, u)
			added++
		}
		if startAt >= mentionSearchMaxResults {
			if added == 0 {
				return all, nil
			}
			return nil, errMentionSearchCapped
		}
	}
}

// ResolveDocMentions resolves @[Name] mentions to account ids (failing on an
// unknown or ambiguous name) and gives @[id:...] mentions the user's display
// name as their text.
func (s *JiraService) ResolveDocMentions(ctx context.Context, doc *ADF) error {
	if err := ResolveMentions(ctx, doc, s.NewMentionResolver()); err != nil {
		return err
	}
	FillMentionNames(ctx, doc, func(ctx context.Context, accountID string) (string, error) {
		user, err := s.GetUser(ctx, accountID)
		if err != nil {
			return "", err
		}
		return user.DisplayName, nil
	})
	return nil
}

// TextToADFWithResolver converts markdown to ADF, resolving mentions
// against the Jira instance (see ResolveDocMentions).
func TextToADFWithResolver(ctx context.Context, text string, jira *JiraService) (*ADF, error) {
	doc := MarkdownToADF(text)
	if err := jira.ResolveDocMentions(ctx, doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// ADFToText converts Atlassian Document Format to Markdown text.
// Uses the jira-cli adf library for proper Markdown formatting.
func ADFToText(ourADF *ADF) string {
	if ourADF == nil {
		return ""
	}

	// Convert our ADF type to the library's ADF type
	libADF := convertToLibraryADF(ourADF)
	if libADF == nil || len(libADF.Content) == 0 {
		return ""
	}

	// Use the library's Markdown translator
	translator := adf.NewTranslator(libADF, adf.NewMarkdownTranslator())
	result := translator.Translate()

	return strings.TrimSpace(result)
}

// convertToLibraryADF converts our ADF type to the jira-cli library's ADF type.
func convertToLibraryADF(ourADF *ADF) *adf.ADF {
	if ourADF == nil {
		return nil
	}

	return &adf.ADF{
		Version: ourADF.Version,
		DocType: ourADF.Type,
		Content: convertNodes(ourADF.Content),
	}
}

// convertNodes converts our ADFContent slice to the library's Node slice.
func convertNodes(content []ADFContent) []*adf.Node {
	if len(content) == 0 {
		return nil
	}

	nodes := make([]*adf.Node, 0, len(content))
	for _, c := range content {
		node := convertNode(c)
		if node != nil {
			nodes = append(nodes, node)
		}
	}
	return nodes
}

// convertNode converts a single ADFContent to the library's Node.
func convertNode(c ADFContent) *adf.Node {
	// Handle mention nodes - convert to text with @display name
	if c.Type == "mention" {
		displayText := "@Unknown"
		if c.Attrs != nil && c.Attrs.Text != "" {
			displayText = c.Attrs.Text
		}
		return &adf.Node{
			NodeType: adf.NodeType("text"),
			NodeValue: adf.NodeValue{
				Text: displayText,
			},
		}
	}

	// Handle task lists - the library's Markdown translator does not know
	// taskList/taskItem and would silently drop their structure, so render
	// them as a bullet list with GFM checkbox markers. This also round-trips:
	// MarkdownToADF parses "- [ ]"/"- [x]" back into taskList nodes.
	if c.Type == "taskList" {
		return &adf.Node{
			NodeType: adf.NodeType("bulletList"),
			Content:  convertNodes(c.Content),
		}
	}
	if c.Type == "taskItem" {
		marker := "[ ] "
		if c.Attrs != nil && c.Attrs.State == "DONE" {
			marker = "[x] "
		}
		// taskItem holds inline content directly; wrap it in a paragraph so
		// the listItem renders like a regular list entry. The marker is
		// merged into the leading text node where possible because the
		// translator drops trailing spaces of standalone text nodes.
		inline := convertNodes(c.Content)
		if len(inline) > 0 && inline[0].NodeType == adf.NodeType("text") && len(inline[0].Marks) == 0 {
			inline[0].Text = marker + inline[0].Text
		} else {
			inline = append(
				[]*adf.Node{{NodeType: adf.NodeType("text"), NodeValue: adf.NodeValue{Text: marker}}},
				inline...,
			)
		}
		return &adf.Node{
			NodeType: adf.NodeType("listItem"),
			Content: []*adf.Node{{
				NodeType: adf.NodeType("paragraph"),
				Content:  inline,
			}},
		}
	}

	// Handle media nodes specially - convert to text with descriptive placeholder
	if c.Type == "media" {
		altText := "[Embedded image]"
		if c.Attrs != nil && c.Attrs.Alt != "" {
			altText = fmt.Sprintf("[Image: %s]", c.Attrs.Alt)
		}
		return &adf.Node{
			NodeType: adf.NodeType("text"),
			NodeValue: adf.NodeValue{
				Text: altText,
			},
		}
	}

	node := &adf.Node{
		NodeType: adf.NodeType(c.Type),
		Content:  convertNodes(c.Content),
		NodeValue: adf.NodeValue{
			Text:  c.Text,
			Marks: convertMarks(c.Marks),
		},
	}

	// Convert attributes
	if c.Attrs != nil {
		node.Attributes = convertAttrs(c.Attrs)
	}

	return node
}

// convertMarks converts our ADFMark slice to the library's MarkNode slice.
func convertMarks(marks []ADFMark) []adf.MarkNode {
	if len(marks) == 0 {
		return nil
	}

	result := make([]adf.MarkNode, 0, len(marks))
	for _, m := range marks {
		markNode := adf.MarkNode{
			MarkType: adf.NodeType(m.Type),
		}
		if m.Attrs != nil {
			markNode.Attributes = convertAttrs(m.Attrs)
		}
		result = append(result, markNode)
	}
	return result
}

// convertAttrs converts our ADFAttrs to a map for the library.
func convertAttrs(attrs *ADFAttrs) map[string]interface{} {
	if attrs == nil {
		return nil
	}

	result := make(map[string]interface{})

	// Note: All numeric values must be float64 for jira-cli/adf library compatibility
	if attrs.Level > 0 {
		result["level"] = float64(attrs.Level)
	}
	if attrs.URL != "" {
		result["url"] = attrs.URL
	}
	if attrs.Href != "" {
		result["href"] = attrs.Href
	}
	if attrs.Language != "" {
		result["language"] = attrs.Language
	}
	if attrs.ID != "" {
		result["id"] = attrs.ID
	}
	if attrs.Type != "" {
		result["type"] = attrs.Type
	}
	if attrs.Collection != "" {
		result["collection"] = attrs.Collection
	}
	if attrs.Alt != "" {
		result["alt"] = attrs.Alt
	}
	if attrs.Width > 0 {
		result["width"] = attrs.Width
	}
	if attrs.Height > 0 {
		result["height"] = attrs.Height
	}
	// Panel attributes
	if attrs.PanelType != "" {
		result["panelType"] = attrs.PanelType
	}
	// Expand attributes
	if attrs.Title != "" {
		result["title"] = attrs.Title
	}
	// Table attributes
	if attrs.Layout != "" {
		result["layout"] = attrs.Layout
	}
	// Table cell attributes
	if attrs.Colspan > 0 {
		result["colspan"] = float64(attrs.Colspan)
	}
	if attrs.Rowspan > 0 {
		result["rowspan"] = float64(attrs.Rowspan)
	}
	if len(attrs.Colwidth) > 0 {
		result["colwidth"] = attrs.Colwidth
	}

	// Mention attributes
	if attrs.Text != "" {
		result["text"] = attrs.Text
	}
	if attrs.AccessLevel != "" {
		result["accessLevel"] = attrs.AccessLevel
	}

	if len(result) == 0 {
		return nil
	}
	return result
}
