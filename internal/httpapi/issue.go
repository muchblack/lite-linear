package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/service"
)

func issueData(i service.Issue, detail bool) map[string]any {
	labels := make([]map[string]any, 0, len(i.Labels))
	for _, l := range i.Labels {
		labels = append(labels, map[string]any{"id": strconv.FormatInt(l.ID, 10), "name": l.Name, "color": l.Color})
	}
	var parent, archived any
	if i.ParentID != nil {
		parent = strconv.FormatInt(*i.ParentID, 10)
	}
	if i.ArchivedAt != nil {
		archived = createdAt(*i.ArchivedAt)
	}
	d := map[string]any{"id": strconv.FormatInt(i.ID, 10), "workspace_id": strconv.FormatInt(i.WorkspaceID, 10), "workspace_key": i.WorkspaceKey, "project_id": strconv.FormatInt(i.ProjectID, 10), "project_key": i.ProjectKey, "identifier": i.Identifier(), "seq": i.Seq, "title": i.Title, "status": i.Status, "priority": i.Priority, "parent_id": parent, "version": i.Version, "labels": labels, "archived_at": archived, "created_at": createdAt(i.CreatedAt), "updated_at": createdAt(i.UpdatedAt)}
	d["estimate_hours"], d["actual_hours"], d["started_on"], d["completed_on"] = i.EstimateHours, i.ActualHours, i.StartedOn, i.CompletedOn
	d["tokens_claude"], d["tokens_codex"], d["tokens_agy"] = i.TokensClaude, i.TokensCodex, i.TokensAgy
	if detail {
		for key, summaries := range map[string][]service.IssueSummary{"children": i.Children, "blocks": i.Blocks, "blocked_by": i.BlockedBy, "relates": i.Relates} {
			data := make([]map[string]any, 0, len(summaries))
			for _, summary := range summaries {
				var archived any
				if summary.ArchivedAt != nil {
					archived = createdAt(*summary.ArchivedAt)
				}
				data = append(data, map[string]any{"id": strconv.FormatInt(summary.ID, 10), "identifier": summary.Identifier(), "title": summary.Title, "status": summary.Status, "archived_at": archived})
			}
			d[key] = data
		}
		d["description"] = i.Description
		comments := make([]map[string]any, 0, len(i.Comments))
		for _, c := range i.Comments {
			comments = append(comments, commentData(c))
		}
		d["comments"] = comments
		d["comments_next_cursor"] = i.CommentsNextCursor
	}
	return d
}
func (s *server) createIssue(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		TokensClaude  json.RawMessage `json:"tokens_claude"`
		TokensCodex   json.RawMessage `json:"tokens_codex"`
		TokensAgy     json.RawMessage `json:"tokens_agy"`
		EstimateHours json.RawMessage `json:"estimate_hours"`
		ActualHours   json.RawMessage `json:"actual_hours"`
		StartedOn     json.RawMessage `json:"started_on"`
		CompletedOn   json.RawMessage `json:"completed_on"`
		ProjectKey    json.RawMessage `json:"project_key"`
		Title         json.RawMessage `json:"title"`
		Description   json.RawMessage `json:"description"`
		Status        json.RawMessage `json:"status"`
		Priority      json.RawMessage `json:"priority"`
		ParentID      json.RawMessage `json:"parent_id"`
		LabelIDs      json.RawMessage `json:"label_ids"`
		RequestID     json.RawMessage `json:"request_id"`
	}
	if !decodeJSON(w, r, &raw) {
		return
	}
	if raw.ProjectKey == nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	in := service.CreateIssueInput{Status: "todo"}
	for _, f := range []struct {
		value  json.RawMessage
		target any
	}{
		{raw.TokensClaude, &in.TokensClaude}, {raw.TokensCodex, &in.TokensCodex}, {raw.TokensAgy, &in.TokensAgy},
		{raw.EstimateHours, &in.EstimateHours}, {raw.ActualHours, &in.ActualHours}, {raw.StartedOn, &in.StartedOn}, {raw.CompletedOn, &in.CompletedOn},
	} {
		if f.value != nil && (!utf8.Valid(f.value) || json.Unmarshal(f.value, f.target) != nil) {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	for _, field := range []struct {
		value  json.RawMessage
		target any
	}{
		{raw.ProjectKey, &in.ProjectKey}, {raw.Title, &in.Title},
		{raw.Description, &in.Description}, {raw.Status, &in.Status},
		{raw.Priority, &in.Priority}, {raw.ParentID, &in.ParentID},
		{raw.LabelIDs, &in.LabelIDs}, {raw.RequestID, &in.RequestID},
	} {
		if field.value == nil {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(field.value), []byte("null")) || !utf8.Valid(field.value) || json.Unmarshal(field.value, field.target) != nil {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	if in.Status == "" {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	actor := r.Context().Value(identityKey{}).(identity).actor
	i, replayed, err := s.svc.CreateIssue(r.Context(), actor, r.PathValue("workspace_key"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	status := 201
	if replayed {
		status = 200
	}
	jsonResponse(w, status, map[string]any{"data": issueData(i, true), "replayed": replayed})
}
func (s *server) getIssue(w http.ResponseWriter, r *http.Request) {
	i, err := s.svc.GetIssue(r.Context(), r.PathValue("workspace_key"), r.PathValue("ref"))
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": issueData(i, true)})
}
func (s *server) updateIssue(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		TokensClaude  json.RawMessage `json:"tokens_claude"`
		TokensCodex   json.RawMessage `json:"tokens_codex"`
		TokensAgy     json.RawMessage `json:"tokens_agy"`
		EstimateHours json.RawMessage `json:"estimate_hours"`
		ActualHours   json.RawMessage `json:"actual_hours"`
		StartedOn     json.RawMessage `json:"started_on"`
		CompletedOn   json.RawMessage `json:"completed_on"`
		Version       json.RawMessage `json:"version"`
		Title         json.RawMessage `json:"title"`
		Description   json.RawMessage `json:"description"`
		Status        json.RawMessage `json:"status"`
		Priority      json.RawMessage `json:"priority"`
		ParentID      json.RawMessage `json:"parent_id"`
		LabelIDs      json.RawMessage `json:"label_ids"`
		Archived      json.RawMessage `json:"archived"`
	}
	if !decodeJSON(w, r, &raw) {
		return
	}
	var in service.UpdateIssueInput
	for _, f := range []struct {
		value  json.RawMessage
		target any
		set    *bool
	}{
		{raw.TokensClaude, &in.TokensClaude, &in.TokensClaudeSet}, {raw.TokensCodex, &in.TokensCodex, &in.TokensCodexSet}, {raw.TokensAgy, &in.TokensAgy, &in.TokensAgySet},
		{raw.EstimateHours, &in.EstimateHours, &in.EstimateHoursSet}, {raw.ActualHours, &in.ActualHours, &in.ActualHoursSet}, {raw.StartedOn, &in.StartedOn, &in.StartedOnSet}, {raw.CompletedOn, &in.CompletedOn, &in.CompletedOnSet},
	} {
		*f.set = f.value != nil
		if *f.set && (!utf8.Valid(f.value) || json.Unmarshal(f.value, f.target) != nil) {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	for _, f := range []struct {
		value  json.RawMessage
		target any
	}{
		{raw.Version, &in.Version}, {raw.Title, &in.Title}, {raw.Description, &in.Description}, {raw.Status, &in.Status}, {raw.Priority, &in.Priority}, {raw.LabelIDs, &in.LabelIDs}, {raw.Archived, &in.Archived},
	} {
		if f.value != nil && (bytes.Equal(bytes.TrimSpace(f.value), []byte("null")) || !utf8.Valid(f.value) || json.Unmarshal(f.value, f.target) != nil) {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	if raw.ParentID != nil {
		in.ParentSet = true
		if !utf8.Valid(raw.ParentID) || json.Unmarshal(raw.ParentID, &in.ParentID) != nil {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	actor := r.Context().Value(identityKey{}).(identity).actor
	i, err := s.svc.UpdateIssue(r.Context(), actor, r.PathValue("workspace_key"), r.PathValue("ref"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": issueData(i, true)})
}
func (s *server) listIssues(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	for key, values := range q {
		switch key {
		case "project_key", "status", "priority", "label", "include_archived", "limit", "cursor", "query":
		default:
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
		if len(values) != 1 {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	in := service.ListIssuesInput{ProjectKey: q.Get("project_key"), Status: q.Get("status"), Label: q.Get("label"), Query: q.Get("query"), Limit: 50}
	if q.Has("status") && !service.ValidIssueStatus(in.Status) {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	if q.Has("project_key") && strings.TrimSpace(in.ProjectKey) == "" || q.Has("label") && in.Label == "" {
		if r.Context().Value(identityKey{}).(identity).guest {
			failure(w, 401, "UNAUTHENTICATED")
			return
		}
		failure(w, 404, "NOT_FOUND")
		return
	}
	if q.Has("priority") {
		n, e := strconv.Atoi(q.Get("priority"))
		if e != nil {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
		in.Priority = &n
	}
	if q.Has("limit") {
		n, e := strconv.Atoi(q.Get("limit"))
		if e != nil || n < 1 || n > 100 {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
		in.Limit = n
	}
	if q.Has("include_archived") {
		v := q.Get("include_archived")
		if v != "true" && v != "false" {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
		in.IncludeArchived = v == "true"
	}
	if q.Has("cursor") {
		v := q.Get("cursor")
		in.Cursor = &v
	}
	issues, next, err := s.svc.ListIssues(r.Context(), r.PathValue("workspace_key"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(issues))
	for _, i := range issues {
		data = append(data, issueData(i, false))
	}
	jsonResponse(w, 200, map[string]any{"data": data, "next_cursor": next})
}
