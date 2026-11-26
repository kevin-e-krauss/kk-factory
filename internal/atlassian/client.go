package atlassian

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Client struct {
	baseURL string
	auth    string
	http    *http.Client
}

func NewClient(baseURL, email, token string) *Client {
	raw := email + ":" + token
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(raw))
	return &Client{
		baseURL: baseURL,
		auth:    auth,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

type Page struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  struct {
		Storage struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
}

func (c *Client) GetPage(id string) (*Page, error) {
	params := url.Values{"body-format": {"storage"}}
	var page Page
	if err := c.get("/wiki/api/v2/pages/"+id, params, &page); err != nil {
		return nil, fmt.Errorf("get confluence page %s: %w", id, err)
	}
	return &page, nil
}

var confluencePageRE = regexp.MustCompile(`/wiki/spaces/[^/]+/pages/(\d+)`)

func (c *Client) ExtractConfluenceLinks(text string) []string {
	matches := confluencePageRE.FindAllStringSubmatch(text, -1)
	seen := map[string]bool{}
	var ids []string
	for _, m := range matches {
		if id := m[1]; !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func (c *Client) get(path string, params url.Values, out interface{}) error {
	u := c.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("http get %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("atlassian api %s returned %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
