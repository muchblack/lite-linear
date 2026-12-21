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

func documentData(d service.Document, detail bool) map[string]any {
	var archived any
	if d.ArchivedAt != nil {
		archived = createdAt(*d.ArchivedAt)
	}
	data := map[string]any{"id": strconv.FormatInt(d.ID, 10), "workspace_key": d.WorkspaceKey, "project_key": d.ProjectKey, "title": d.Title, "version": d.Version, "archived_at": archived, "created_at": createdAt(d.CreatedAt), "updated_at": createdAt(d.UpdatedAt)}
	if detail {
		data["body"] = d.Body
	}
	return data
}

func (s *server) createDocument(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		ProjectKey json.RawMessage `json:"project_key"`
		Title      json.RawMessage `json:"title"`
		Body       json.RawMessage `json:"body"`
		RequestID  json.RawMessage `json:"request_id"`
	}
	if !decodeJSON(w, r, &raw) {
		return
	}
	if raw.ProjectKey == nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	var in service.CreateDocumentInput
	for _, field := range []struct {
		value  json.RawMessage
		target any
	}{
		{raw.ProjectKey, &in.ProjectKey}, {raw.Title, &in.Title}, {raw.Body, &in.Body}, {raw.RequestID, &in.RequestID},
	} {
		if field.value != nil && (bytes.Equal(bytes.TrimSpace(field.value), []byte("null")) || !utf8.Valid(field.value) || json.Unmarshal(field.value, field.target) != nil) {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	actor := r.Context().Value(identityKey{}).(identity).actor
	d, replayed, err := s.svc.CreateDocument(r.Context(), actor, r.PathValue("workspace_key"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	status := 201
	if replayed {
		status = 200
	}
	jsonResponse(w, status, map[string]any{"data": documentData(d, true), "replayed": replayed})
}

func (s *server) getDocument(w http.ResponseWriter, r *http.Request) {
	d, err := s.svc.GetDocument(r.Context(), r.PathValue("workspace_key"), r.PathValue("id"))
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": documentData(d, true)})
}

func revisionData(r service.DocumentRevision, detail bool) map[string]any {
	data := map[string]any{"version": r.Version, "title": r.Title, "actor": r.Actor, "created_at": createdAt(r.CreatedAt)}
	if detail {
		data["document_id"] = strconv.FormatInt(r.DocumentID, 10)
		data["body"] = r.Body
	}
	return data
}

func (s *server) listDocumentRevisions(w http.ResponseWriter, r *http.Request) {
	limit, cursor, err := historyQuery(r)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	rows, next, err := s.svc.ListDocumentRevisions(r.Context(), r.PathValue("workspace_key"), r.PathValue("id"), limit, cursor)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		data = append(data, revisionData(row, false))
	}
	jsonResponse(w, 200, map[string]any{"data": data, "next_cursor": next})
}

func (s *server) getDocumentRevision(w http.ResponseWriter, r *http.Request) {
	row, err := s.svc.GetDocumentRevision(r.Context(), r.PathValue("workspace_key"), r.PathValue("id"), r.PathValue("version"))
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": revisionData(row, true)})
}

func (s *server) updateDocument(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		Version  json.RawMessage `json:"version"`
		Title    json.RawMessage `json:"title"`
		Body     json.RawMessage `json:"body"`
		Archived json.RawMessage `json:"archived"`
	}
	if !decodeJSON(w, r, &raw) {
		return
	}
	var in service.UpdateDocumentInput
	for _, field := range []struct {
		value  json.RawMessage
		target any
	}{
		{raw.Version, &in.Version}, {raw.Title, &in.Title}, {raw.Body, &in.Body}, {raw.Archived, &in.Archived},
	} {
		if field.value != nil && (bytes.Equal(bytes.TrimSpace(field.value), []byte("null")) || !utf8.Valid(field.value) || json.Unmarshal(field.value, field.target) != nil) {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	actor := r.Context().Value(identityKey{}).(identity).actor
	d, err := s.svc.UpdateDocument(r.Context(), actor, r.PathValue("workspace_key"), r.PathValue("id"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": documentData(d, true)})
}

func (s *server) listDocuments(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	for key, values := range q {
		switch key {
		case "project_key", "include_archived", "limit", "cursor", "query":
		default:
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
		if len(values) != 1 {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	in := service.ListDocumentsInput{ProjectKey: q.Get("project_key"), Query: q.Get("query"), Limit: 50}
	if q.Has("project_key") && strings.TrimSpace(in.ProjectKey) == "" {
		failure(w, 404, "NOT_FOUND")
		return
	}
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 100 {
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
	documents, next, err := s.svc.ListDocuments(r.Context(), r.PathValue("workspace_key"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(documents))
	for _, d := range documents {
		data = append(data, documentData(d, false))
	}
	jsonResponse(w, 200, map[string]any{"data": data, "next_cursor": next})
}
