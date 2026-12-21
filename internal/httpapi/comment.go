package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/service"
)

func commentData(c service.Comment) map[string]any {
	return map[string]any{"id": strconv.FormatInt(c.ID, 10), "issue_id": strconv.FormatInt(c.IssueID, 10), "author": c.Author, "body": c.Body, "created_at": createdAt(c.CreatedAt)}
}

func (s *server) createComment(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		Body json.RawMessage `json:"body"`
	}
	if !decodeJSON(w, r, &raw) {
		return
	}
	var body string
	if !utf8.Valid(raw.Body) || json.Unmarshal(raw.Body, &body) != nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	actor := r.Context().Value(identityKey{}).(identity).actor
	c, err := s.svc.CreateComment(r.Context(), actor, r.PathValue("workspace_key"), r.PathValue("ref"), body)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 201, map[string]any{"data": commentData(c)})
}

func historyQuery(r *http.Request) (int, *string, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 0, nil, service.ErrInvalidArgument
	}
	for k, v := range q {
		if (k != "limit" && k != "cursor") || len(v) != 1 {
			return 0, nil, service.ErrInvalidArgument
		}
	}
	limit := 50
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return 0, nil, service.ErrInvalidArgument
		}
	}
	var cursor *string
	if q.Has("cursor") {
		v := q.Get("cursor")
		cursor = &v
	}
	return limit, cursor, nil
}

func (s *server) listComments(w http.ResponseWriter, r *http.Request) {
	limit, cursor, err := historyQuery(r)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	comments, next, err := s.svc.ListComments(r.Context(), r.PathValue("workspace_key"), r.PathValue("ref"), limit, cursor)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(comments))
	for _, c := range comments {
		data = append(data, commentData(c))
	}
	jsonResponse(w, 200, map[string]any{"data": data, "next_cursor": next})
}

func (s *server) listActivity(w http.ResponseWriter, r *http.Request) {
	limit, cursor, err := historyQuery(r)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	activity, next, err := s.svc.ListActivity(r.Context(), r.PathValue("workspace_key"), r.PathValue("ref"), limit, cursor)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(activity))
	for _, a := range activity {
		data = append(data, map[string]any{"id": strconv.FormatInt(a.ID, 10), "issue_id": strconv.FormatInt(a.IssueID, 10), "actor": a.Actor, "field": a.Field, "old_value": a.OldValue, "new_value": a.NewValue, "created_at": createdAt(a.CreatedAt)})
	}
	jsonResponse(w, 200, map[string]any{"data": data, "next_cursor": next})
}
