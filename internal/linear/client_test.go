package linear

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func TestFetchProjectIDType(t *testing.T) {
	c := Client{Key: "secret", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var req struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(req.Query, "query Issues") {
			if !strings.Contains(req.Query, "$project:ID!") {
				t.Fatal("Issues query must declare $project:ID!")
			}
			return response(`{"data":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}`), nil
		}
		return response(`{"data":{"projects":{"nodes":[{"id":"p","name":"Target"}],"pageInfo":{"hasNextPage":false}}}}`), nil
	})}}
	if _, err := c.Fetch(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
}
func TestFetchInlineConnections(t *testing.T) {
	for _, more := range []bool{false, true} {
		t.Run(fmt.Sprint(more), func(t *testing.T) {
			calls := 0
			c := Client{Key: "secret", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				calls++
				var req struct {
					Query     string
					Variables map[string]any
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(req.Query, "query Projects") {
					return response(`{"data":{"projects":{"nodes":[{"id":"p","name":"Target"}],"pageInfo":{"hasNextPage":false}}}}`), nil
				}
				if strings.Contains(req.Query, "query Issues") {
					var nodes []map[string]any
					for n := 1; n <= 3; n++ {
						nodes = append(nodes, map[string]any{"id": fmt.Sprint(n), "identifier": fmt.Sprintf("OLD-%d", n), "createdAt": "2020-01-01T00:00:00Z", "comments": map[string]any{"nodes": []map[string]string{{"body": "first", "createdAt": "2020-01-01T00:00:00Z"}}, "pageInfo": map[string]any{"hasNextPage": more && n == 1, "endCursor": "inline"}}, "relations": map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false}}, "labels": map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false}}})
					}
					raw, _ := json.Marshal(nodes)
					return response(`{"data":{"issues":{"nodes":` + string(raw) + `,"pageInfo":{"hasNextPage":false}}}}`), nil
				}
				if !more || !strings.Contains(req.Query, "query Comments") || req.Variables["id"] != "1" || req.Variables["after"] != "inline" {
					t.Fatalf("unexpected nested request: %s %+v", req.Query, req.Variables)
				}
				return response(`{"data":{"issue":{"comments":{"nodes":[{"body":"second","createdAt":"2020-01-02T00:00:00Z"}],"pageInfo":{"hasNextPage":false}}}}}`), nil
			})}}
			issues, err := c.Fetch(context.Background(), "p")
			if err != nil {
				t.Fatal(err)
			}
			want := 2
			if more {
				want++
			}
			if calls != want {
				t.Fatalf("requests %d want %d", calls, want)
			}
			if len(issues) != 3 || issues[0].Comments[0].Body != "first" {
				t.Fatalf("inline data %+v", issues)
			}
			if more && (len(issues[0].Comments) != 2 || issues[0].Comments[1].Body != "second") {
				t.Fatalf("continuation %+v", issues[0].Comments)
			}
		})
	}
}
func TestFetchPagination(t *testing.T) {
	calls := map[string]int{}
	c := Client{Key: "secret", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "secret" {
			t.Fatal("missing key")
		}
		var req struct {
			Query     string
			Variables map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		q := req.Query
		kind := ""
		for _, k := range []string{"Projects", "Issues", "Comments", "Relations", "Labels"} {
			if strings.Contains(q, "query "+k) {
				kind = k
			}
		}
		calls[kind]++
		page := calls[kind]
		if (kind == "Issues" && page == 2) || (kind != "Projects" && kind != "Issues") {
			if req.Variables["after"] != "next" {
				t.Fatal("missing pagination cursor")
			}
		}
		more := page == 1
		cursor := "next"
		if !more {
			cursor = ""
		}
		info := fmt.Sprintf(`"pageInfo":{"hasNextPage":%t,"endCursor":%q}`, more, cursor)
		switch kind {
		case "Projects":
			return response(`{"data":{"projects":{"nodes":[{"id":"p","name":"Target"}],"pageInfo":{"hasNextPage":false}}}}`), nil
		case "Issues":
			if !strings.Contains(q, "includeArchived: true") {
				t.Fatal("archived omitted")
			}
			return response(fmt.Sprintf(`{"data":{"issues":{"nodes":[{"id":"i%d","identifier":"OLD-%d","createdAt":"2020-01-01T00:00:00Z","state":{"type":"started"},
 "comments":{"nodes":[{"body":"first","createdAt":"2020-01-01T00:00:00Z"}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}},
 "relations":{"nodes":[{"type":"blocks","relatedIssue":{"id":"i2"}}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}},
 "labels":{"nodes":[{"name":"Label","color":"#abcdef"}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}
 }],%s}}}`, page, page, info)), nil
		default:
			field := strings.ToLower(kind)
			node := `{"name":"Label","color":"#abcdef"}`
			if kind == "Comments" {
				node = `{"body":"body","createdAt":"2020-01-01T00:00:00Z","user":{"name":"Author"}}`
			}
			if kind == "Relations" {
				node = `{"type":"blocks","relatedIssue":{"id":"i2"}}`
			}
			info = `"pageInfo":{"hasNextPage":false}`
			return response(fmt.Sprintf(`{"data":{"issue":{%q:{"nodes":[%s],%s}}}}`, field, node, info)), nil
		}
	})}}
	issues, err := c.Fetch(context.Background(), "target")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 {
		t.Fatalf("issues %d", len(issues))
	}
	for _, i := range issues {
		if len(i.Comments) != 2 || len(i.Relations) != 2 || len(i.Labels) != 2 {
			t.Fatalf("nested pagination: %+v", i)
		}
	}
}

func TestFetchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"unauthorized", "secret", "API key 無效", 401},
		{"forbidden", "secret", "API key 無效", 403},
		{"auth graphql", `{"errors":[{"message":"secret","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`, "API key 無效", 200},
		{"rate http", "secret", "速率限制", 429},
		{"rate graphql", `{"errors":[{"extensions":{"code":"RATELIMITED"}}]}`, "速率限制", 200},
		{"http error", "secret", "HTTP", 500},
		{"malformed", "secret", "格式錯誤", 200},
		{"missing data", `{"data":null}`, "缺少資料", 200},
		{"missing connection", `{"data":{"projects":null}}`, "分頁資料缺失", 200},
		{"trailing json", `{"data":{"projects":{"nodes":[],"pageInfo":{"hasNextPage":false}}}} {}`, "格式錯誤", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Client{Key: "secret", HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
				r := response(tc.body)
				r.StatusCode = tc.status
				return r, nil
			})}}
			_, err := c.Fetch(context.Background(), "target")
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func TestFetchMalformedComment(t *testing.T) {
	c := Client{Key: "secret", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var req struct{ Query string }
		json.NewDecoder(r.Body).Decode(&req)
		body := `{"data":{"projects":{"nodes":[{"id":"p","name":"target"}],"pageInfo":{"hasNextPage":false}}}}`
		if strings.Contains(req.Query, "query Issues") {
			body = `{"data":{"issues":{"nodes":[{"id":"i","identifier":"OLD-1","createdAt":"2020-01-01T00:00:00Z","comments":{"nodes":[{"body":"missing timestamp"}],"pageInfo":{"hasNextPage":false}},"relations":{"nodes":[],"pageInfo":{"hasNextPage":false}},"labels":{"nodes":[],"pageInfo":{"hasNextPage":false}}}],"pageInfo":{"hasNextPage":false}}}}`
		}
		for _, field := range []string{"comments", "relations", "labels"} {
			if strings.Contains(strings.ToLower(req.Query), "query "+field) {
				nodes := `[]`
				if field == "comments" {
					nodes = `[{"body":"missing timestamp"}]`
				}
				body = fmt.Sprintf(`{"data":{"issue":{%q:{"nodes":%s,"pageInfo":{"hasNextPage":false}}}}}`, field, nodes)
			}
		}
		return response(body), nil
	})}}
	if _, err := c.Fetch(context.Background(), "target"); err == nil {
		t.Fatal("malformed comment must abort fetch before writes")
	}
}
