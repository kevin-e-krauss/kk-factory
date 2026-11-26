package github

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const apiBase = "https://api.github.com"

type Client struct {
	token string
	http  *http.Client
}

func NewClient(token string) *Client {
	return &Client{
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
	}
}

type PR struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	Head   struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
	Draft   bool   `json:"draft"`
}

type PRDetail struct {
	Number     int
	Title      string
	HeadBranch string
	HeadSHA    string
	URL        string
	State      string
}

type ReviewComment struct {
	ID          int    `json:"id"`
	NodeID      string `json:"node_id"`
	Body        string `json:"body"`
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Position    int    `json:"position"`
	InReplyToID int    `json:"in_reply_to_id"`
}

func (c *Client) GetPRDetail(owner, repo string, number int) (*PRDetail, error) {
	var pr PR
	if err := c.get(fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, number), &pr); err != nil {
		return nil, fmt.Errorf("get pr detail %d: %w", number, err)
	}
	state := pr.State
	if pr.Merged {
		state = "merged"
	}
	return &PRDetail{
		Number:     pr.Number,
		Title:      pr.Title,
		HeadBranch: pr.Head.Ref,
		HeadSHA:    pr.Head.SHA,
		URL:        pr.HTMLURL,
		State:      state,
	}, nil
}

func (c *Client) CreateDraftPR(owner, repo, title, body, head, base string) (int, error) {
	payload := map[string]interface{}{
		"title": title,
		"body":  body,
		"head":  head,
		"base":  base,
		"draft": true,
	}
	var pr PR
	if err := c.post(fmt.Sprintf("/repos/%s/%s/pulls", owner, repo), payload, &pr); err != nil {
		return 0, fmt.Errorf("create draft pr: %w", err)
	}
	return pr.Number, nil
}

func (c *Client) GetPR(owner, repo string, prNumber int) (*PR, error) {
	var pr PR
	if err := c.get(fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, prNumber), &pr); err != nil {
		return nil, fmt.Errorf("get pr %d: %w", prNumber, err)
	}
	return &pr, nil
}

// ListPRReviewComments returns all inline review comments on a PR, following pagination.
func (c *Client) ListPRReviewComments(owner, repo string, prNumber int) ([]*ReviewComment, error) {
	const perPage = 100
	var all []*ReviewComment
	for page := 1; ; page++ {
		var batch []*ReviewComment
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/comments?per_page=%d&page=%d", owner, repo, prNumber, perPage, page)
		if err := c.get(path, &batch); err != nil {
			return nil, fmt.Errorf("list review comments for pr %d: %w", prNumber, err)
		}
		all = append(all, batch...)
		if len(batch) < perPage {
			return all, nil
		}
	}
}

// FindOpenPR returns the number of the open PR whose head is owner:branch, or 0 if none exists.
func (c *Client) FindOpenPR(owner, repo, branch string) (int, error) {
	var prs []PR
	q := url.Values{"head": {owner + ":" + branch}, "state": {"open"}}
	if err := c.get(fmt.Sprintf("/repos/%s/%s/pulls?%s", owner, repo, q.Encode()), &prs); err != nil {
		return 0, fmt.Errorf("find open pr for %s: %w", branch, err)
	}
	if len(prs) == 0 {
		return 0, nil
	}
	return prs[0].Number, nil
}

func (c *Client) UpdatePRBody(owner, repo string, prNumber int, body string) error {
	payload := map[string]string{"body": body}
	return c.patch(fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, prNumber), payload, nil)
}

// ReplyToReviewComment posts a reply in the same thread as commentID and returns the new comment's ID.
func (c *Client) ReplyToReviewComment(owner, repo string, prNumber, commentID int, body string) (int, error) {
	payload := map[string]string{"body": body}
	var created ReviewComment
	if err := c.post(fmt.Sprintf("/repos/%s/%s/pulls/%d/comments/%d/replies", owner, repo, prNumber, commentID), payload, &created); err != nil {
		return 0, fmt.Errorf("reply to comment %d: %w", commentID, err)
	}
	return created.ID, nil
}

// ReviewThread identifies the thread a review comment belongs to.
type ReviewThread struct {
	NodeID   string
	Resolved bool
}

// ListPRReviewThreads returns a map of comment database ID → its review thread, via GraphQL.
func (c *Client) ListPRReviewThreads(owner, repo string, prNumber int) (map[int]ReviewThread, error) {
	const q = `query($owner:String!,$repo:String!,$number:Int!){
		repository(owner:$owner,name:$repo){
			pullRequest(number:$number){
				reviewThreads(first:100){
					nodes{
						id
						isResolved
						comments(first:100){nodes{databaseId}}
					}
				}
			}
		}
	}`
	var data struct {
		Repository struct {
			PullRequest struct {
				ReviewThreads struct {
					Nodes []struct {
						ID         string `json:"id"`
						IsResolved bool   `json:"isResolved"`
						Comments   struct {
							Nodes []struct {
								DatabaseID int `json:"databaseId"`
							} `json:"nodes"`
						} `json:"comments"`
					} `json:"nodes"`
				} `json:"reviewThreads"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	err := c.graphql(q, map[string]interface{}{"owner": owner, "repo": repo, "number": prNumber}, &data)
	if err != nil {
		return nil, err
	}
	out := map[int]ReviewThread{}
	for _, t := range data.Repository.PullRequest.ReviewThreads.Nodes {
		for _, cm := range t.Comments.Nodes {
			out[cm.DatabaseID] = ReviewThread{NodeID: t.ID, Resolved: t.IsResolved}
		}
	}
	return out, nil
}

// ResolveReviewThread resolves a PR review thread by its GraphQL node ID.
func (c *Client) ResolveReviewThread(threadNodeID string) error {
	const m = `mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{isResolved}}}`
	return c.graphql(m, map[string]interface{}{"id": threadNodeID}, nil)
}

func (c *Client) graphql(query string, variables map[string]interface{}, out interface{}) error {
	payload := map[string]interface{}{"query": query, "variables": variables}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, "https://api.github.com/graphql", bytes.NewReader(b))
	if err != nil {
		return err
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	var wrapper struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := c.do(req, &wrapper); err != nil {
		return err
	}
	if len(wrapper.Errors) > 0 {
		return fmt.Errorf("graphql: %s", wrapper.Errors[0].Message)
	}
	if out != nil && wrapper.Data != nil {
		return json.Unmarshal(wrapper.Data, out)
	}
	return nil
}

func (c *Client) get(path string, out interface{}) error {
	req, err := http.NewRequest(http.MethodGet, apiBase+path, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	return c.do(req, out)
}

func (c *Client) post(path string, body, out interface{}) error {
	return c.doJSON(http.MethodPost, path, body, out)
}

func (c *Client) patch(path string, body, out interface{}) error {
	return c.doJSON(http.MethodPatch, path, body, out)
}

func (c *Client) doJSON(method, path string, body, out interface{}) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, apiBase+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
}

func (c *Client) do(req *http.Request, out interface{}) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("http %s %s: %w", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("github api %s %s returned %d: %s", req.Method, req.URL.Path, resp.StatusCode, string(b))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}
