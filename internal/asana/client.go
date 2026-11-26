package asana

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const baseURL = "https://app.asana.com/api/1.0"

type Client struct {
	pat  string
	http *http.Client
}

func NewClient(pat string) *Client {
	return &Client{
		pat:  pat,
		http: &http.Client{Timeout: 30 * time.Second},
	}
}

type Tag struct {
	GID  string `json:"gid"`
	Name string `json:"name"`
}

type Project struct {
	GID  string `json:"gid"`
	Name string `json:"name"`
}

type CustomField struct {
	GID       string `json:"gid"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	TextValue string `json:"text_value"`
}

type Task struct {
	GID          string        `json:"gid"`
	Name         string        `json:"name"`
	Notes        string        `json:"notes"`
	HTMLNotes    string        `json:"html_notes"`
	Permalink    string        `json:"permalink_url"`
	ModifiedAt   string        `json:"modified_at"`
	Tags         []Tag         `json:"tags"`
	Projects     []Project     `json:"projects"`
	CustomFields []CustomField `json:"custom_fields"`
	Completed    bool          `json:"completed"`
}

// RepoName returns the value of the "Repository" custom field, or empty string if not set.
func (t *Task) RepoName() string {
	for _, f := range t.CustomFields {
		if strings.EqualFold(f.Name, "repository") && f.TextValue != "" {
			return strings.TrimSpace(f.TextValue)
		}
	}
	return ""
}

type Story struct {
	GID       string `json:"gid"`
	Text      string `json:"text"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
}

type Attachment struct {
	GID          string `json:"gid"`
	Name         string `json:"name"`
	DownloadURL  string `json:"download_url"`
	PermanentURL string `json:"permanent_url"`
	ViewURL      string `json:"view_url"`
}

func (c *Client) ListAssignedTasks(workspaceGID string) ([]*Task, error) {
	params := url.Values{
		"workspace":       {workspaceGID},
		"assignee":        {"me"},
		"completed_since": {"now"},
		"opt_fields":      {"gid,name,notes,html_notes,permalink_url,modified_at,tags.name,tags.gid,projects.gid,projects.name,custom_fields.name,custom_fields.text_value,custom_fields.type,completed"},
		"limit":           {"100"},
	}

	var tasks []*Task
	offset := ""
	for {
		if offset != "" {
			params.Set("offset", offset)
		}
		var resp struct {
			Data     []*Task `json:"data"`
			NextPage *struct {
				Offset string `json:"offset"`
			} `json:"next_page"`
		}
		if err := c.get("/tasks", params, &resp); err != nil {
			return nil, fmt.Errorf("list assigned tasks: %w", err)
		}
		tasks = append(tasks, resp.Data...)
		if resp.NextPage == nil || resp.NextPage.Offset == "" {
			break
		}
		offset = resp.NextPage.Offset
	}
	return tasks, nil
}

func (c *Client) GetTask(gid string) (*Task, error) {
	params := url.Values{
		"opt_fields": {"gid,name,notes,html_notes,permalink_url,modified_at,tags.name,tags.gid,projects.gid,projects.name,custom_fields.name,custom_fields.text_value,custom_fields.type,completed"},
	}
	var resp struct {
		Data Task `json:"data"`
	}
	if err := c.get("/tasks/"+gid, params, &resp); err != nil {
		return nil, fmt.Errorf("get task %s: %w", gid, err)
	}
	return &resp.Data, nil
}

func (c *Client) ListTaskStories(gid string) ([]*Story, error) {
	params := url.Values{
		"opt_fields": {"gid,text,type,created_at"},
	}
	var resp struct {
		Data []*Story `json:"data"`
	}
	if err := c.get("/tasks/"+gid+"/stories", params, &resp); err != nil {
		return nil, fmt.Errorf("list stories for task %s: %w", gid, err)
	}
	return resp.Data, nil
}

func (c *Client) ListTaskAttachments(gid string) ([]*Attachment, error) {
	params := url.Values{
		"opt_fields": {"gid,name,download_url,permanent_url,view_url"},
	}
	var resp struct {
		Data []*Attachment `json:"data"`
	}
	if err := c.get("/tasks/"+gid+"/attachments", params, &resp); err != nil {
		return nil, fmt.Errorf("list attachments for task %s: %w", gid, err)
	}
	return resp.Data, nil
}

func (c *Client) get(path string, params url.Values, out interface{}) error {
	u := baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.pat)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("http get %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("asana api %s returned %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
