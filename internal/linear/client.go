package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Label struct{ Name, Color string }
type Comment struct {
	Body      string
	CreatedAt time.Time
	User      *struct{ Name string }
}
type Relation struct {
	Type         string
	RelatedIssue struct{ ID string }
}
type Issue struct {
	ID, Identifier, Title, Description, URL string
	CreatedAt                               time.Time
	ArchivedAt                              *time.Time
	Priority                                int
	State                                   struct{ Type string }
	Parent                                  *struct{ ID string }
	Labels                                  []Label
	Comments                                []Comment
	Relations                               []Relation
}
type Client struct {
	HTTP          *http.Client
	Endpoint, Key string
}

type pageInfo struct {
	HasNextPage bool
	EndCursor   string
}
type connection[T any] struct {
	Nodes    *[]T
	PageInfo *pageInfo
}
type issuePage struct {
	Issue
	Comments  connection[Comment]
	Relations connection[Relation]
	Labels    connection[Label]
}

func (c Client) query(ctx context.Context, query string, variables map[string]any) (json.RawMessage, error) {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return nil, errors.New("Linear 查詢無效")
	}
	endpoint := c.Endpoint
	if endpoint == "" {
		endpoint = "https://api.linear.app/graphql"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("Linear 請求無效")
	}
	req.Header.Set("Authorization", c.Key)
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	// Do not forward credentials through redirects, including custom test clients.
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := safeClient.Do(req)
	if err != nil {
		return nil, errors.New("Linear 網路請求失敗")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, errors.New("Linear API key 無效")
	}
	if resp.StatusCode == 429 {
		return nil, errors.New("Linear API 速率限制")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Linear HTTP 錯誤：%d", resp.StatusCode)
	}
	var envelope struct {
		Data   json.RawMessage
		Errors []struct{ Extensions struct{ Code string } }
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
	if dec.Decode(&envelope) != nil {
		return nil, errors.New("Linear 回應格式錯誤")
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("Linear 回應格式錯誤")
	}
	for _, e := range envelope.Errors {
		switch e.Extensions.Code {
		case "AUTHENTICATION_ERROR":
			return nil, errors.New("Linear API key 無效")
		case "RATELIMITED":
			return nil, errors.New("Linear API 速率限制")
		}
	}
	if len(envelope.Errors) > 0 {
		return nil, errors.New("Linear GraphQL 查詢失敗")
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return nil, errors.New("Linear 回應缺少資料")
	}
	return envelope.Data, nil
}

func pages[T any](ctx context.Context, c Client, query, field string, nested bool, variables map[string]any) ([]T, error) {
	var all []T
	seen := map[string]bool{}
	if after, ok := variables["after"].(string); ok {
		seen[after] = true
	}
	for {
		data, err := c.query(ctx, query, variables)
		if err != nil {
			return nil, err
		}
		var root map[string]json.RawMessage
		if json.Unmarshal(data, &root) != nil {
			return nil, errors.New("Linear 回應格式錯誤")
		}
		if nested {
			if json.Unmarshal(root["issue"], &root) != nil {
				return nil, errors.New("Linear 票券資料缺失")
			}
		}
		var page connection[T]
		if json.Unmarshal(root[field], &page) != nil || page.Nodes == nil || page.PageInfo == nil {
			return nil, errors.New("Linear 分頁資料缺失")
		}
		all = append(all, (*page.Nodes)...)
		if !page.PageInfo.HasNextPage {
			return all, nil
		}
		cursor := page.PageInfo.EndCursor
		if cursor == "" || seen[cursor] {
			return nil, errors.New("Linear 分頁游標無效")
		}
		seen[cursor] = true
		variables["after"] = cursor
	}
}

const pageFields = `pageInfo { hasNextPage endCursor }`

func remaining[T any](ctx context.Context, c Client, first connection[T], query, field, id string) ([]T, error) {
	if first.Nodes == nil || first.PageInfo == nil {
		return nil, errors.New("Linear 分頁資料缺失")
	}
	if !first.PageInfo.HasNextPage {
		return *first.Nodes, nil
	}
	if first.PageInfo.EndCursor == "" {
		return nil, errors.New("Linear 分頁游標無效")
	}
	rest, err := pages[T](ctx, c, query, field, true, map[string]any{"id": id, "after": first.PageInfo.EndCursor})
	if err != nil {
		return nil, err
	}
	return append(*first.Nodes, rest...), nil
}

func (c Client) Fetch(ctx context.Context, project string) ([]Issue, error) {
	if strings.TrimSpace(c.Key) == "" {
		return nil, errors.New("缺少 LINEAR_API_KEY")
	}
	projects, err := pages[struct{ ID, Name string }](ctx, c, `query Projects($after:String){projects(first:100,after:$after,includeArchived: true){nodes{id name} `+pageFields+`}}`, "projects", false, map[string]any{})
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, p := range projects {
		if p.ID == project {
			ids = []string{p.ID}
			break
		}
		if strings.EqualFold(p.Name, project) {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("找不到 Linear project")
	}
	if len(ids) > 1 {
		return nil, fmt.Errorf("Linear project 名稱不唯一，候選 ID：%s", strings.Join(ids, ", "))
	}
	rows, err := pages[issuePage](ctx, c, `query Issues($project:ID!,$after:String){issues(first:25,after:$after,includeArchived: true,filter:{project:{id:{eq:$project}}}){nodes{id identifier title description url createdAt archivedAt priority state{type} parent{id}
 comments(first: 50,includeArchived: true){nodes{body createdAt user{name}} `+pageFields+`}
 relations(first: 50,includeArchived: true){nodes{type relatedIssue{id}} `+pageFields+`}
 labels(first: 50,includeArchived: true){nodes{name color} `+pageFields+`}
 } `+pageFields+`}}`, "issues", false, map[string]any{"project": ids[0]})
	if err != nil {
		return nil, err
	}
	issues := make([]Issue, 0, len(rows))
	for _, row := range rows {
		i := row.Issue
		if i.ID == "" || i.Identifier == "" || i.CreatedAt.IsZero() {
			return nil, errors.New("Linear 票券資料缺失")
		}
		i.Comments, err = remaining(ctx, c, row.Comments, `query Comments($id:String!,$after:String){issue(id:$id){comments(first:100,after:$after,includeArchived: true){nodes{body createdAt user{name}} `+pageFields+`}}}`, "comments", i.ID)
		if err != nil {
			return nil, err
		}
		for _, comment := range i.Comments {
			if comment.CreatedAt.IsZero() {
				return nil, errors.New("Linear comment 時間資料缺失")
			}
		}
		i.Relations, err = remaining(ctx, c, row.Relations, `query Relations($id:String!,$after:String){issue(id:$id){relations(first:100,after:$after,includeArchived: true){nodes{type relatedIssue{id}} `+pageFields+`}}}`, "relations", i.ID)
		if err != nil {
			return nil, err
		}
		i.Labels, err = remaining(ctx, c, row.Labels, `query Labels($id:String!,$after:String){issue(id:$id){labels(first:100,after:$after,includeArchived: true){nodes{name color} `+pageFields+`}}}`, "labels", i.ID)
		if err != nil {
			return nil, err
		}
		issues = append(issues, i)
	}
	return issues, nil
}
