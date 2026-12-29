package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/muchblack/lite-linear/internal/service"
)

func (s *server) updateProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key    json.RawMessage `json:"key"`
		Name   json.RawMessage `json:"name"`
		NameZh json.RawMessage `json:"name_zh"`
		Public json.RawMessage `json:"public"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	in := service.UpdateProjectInput{NameZhSet: len(body.NameZh) != 0}
	if len(body.Public) != 0 && (json.Unmarshal(body.Public, &in.Public) != nil || in.Public == nil) {
		s.resourceError(w, service.ErrInvalidArgument)
		return
	}
	if len(body.Key) != 0 && (json.Unmarshal(body.Key, &in.Key) != nil || in.Key == nil) {
		s.resourceError(w, service.ErrInvalidArgument)
		return
	}
	if len(body.Name) != 0 && (json.Unmarshal(body.Name, &in.Name) != nil || in.Name == nil) {
		s.resourceError(w, service.ErrInvalidArgument)
		return
	}
	if in.NameZhSet && json.Unmarshal(body.NameZh, &in.NameZh) != nil {
		s.resourceError(w, service.ErrInvalidArgument)
		return
	}
	id := r.Context().Value(identityKey{}).(identity)
	p, err := s.svc.UpdateProject(r.Context(), id.actor, r.PathValue("workspace_key"), r.PathValue("project_key"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": projectData(p)})
}

type projectJSON struct {
	ID           int64   `json:"id,string"`
	WorkspaceID  int64   `json:"workspace_id,string"`
	WorkspaceKey string  `json:"workspace_key"`
	Key          string  `json:"key"`
	Name         string  `json:"name"`
	NameZh       *string `json:"name_zh"`
	CreatedAt    string  `json:"created_at"`
	Public       bool    `json:"public"`
}

func projectData(p service.Project) projectJSON {
	return projectJSON{p.ID, p.WorkspaceID, p.WorkspaceKey, p.Key, p.Name, p.NameZh, createdAt(p.CreatedAt), p.Public}
}

func (s *server) resourceError(w http.ResponseWriter, err error) {
	status, code, details := resourceFailure(err)
	if status >= 500 {
		s.logger.Error("資料庫操作失敗", "error", err)
	}
	failureDetails(w, status, code, details)
}

func resourceFailure(err error) (int, string, any) {
	var conflict *service.ErrVersionConflict
	switch {
	case errors.Is(err, service.ErrGuestUnavailable):
		return 401, "UNAUTHENTICATED", nil
	case errors.Is(err, service.ErrCycleDetected):
		return 409, "CYCLE_DETECTED", nil
	case errors.As(err, &conflict):
		return 409, "VERSION_CONFLICT", map[string]int64{"current_version": conflict.CurrentVersion}
	case errors.Is(err, service.ErrInvalidCursor):
		return 400, "INVALID_CURSOR", nil
	case errors.Is(err, service.ErrIdempotencyConflict):
		return 409, "IDEMPOTENCY_CONFLICT", nil
	case errors.Is(err, service.ErrInvalidArgument):
		return 400, "INVALID_ARGUMENT", nil
	case errors.Is(err, service.ErrNotFound):
		return 404, "NOT_FOUND", nil
	case errors.Is(err, service.ErrKeyExists):
		return 409, "KEY_EXISTS", nil
	default:
		status, code := databaseError(err)
		return status, code, nil
	}
}

func (s *server) createProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key    *string `json:"key"`
		Name   *string `json:"name"`
		NameZh *string `json:"name_zh"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Key == nil || body.Name == nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	id := r.Context().Value(identityKey{}).(identity)
	p, err := s.svc.CreateProject(r.Context(), id.actor, r.PathValue("workspace_key"), *body.Key, *body.Name, body.NameZh)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 201, map[string]any{"data": projectData(p)})
}

func (s *server) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.svc.ListProjects(r.Context(), r.PathValue("workspace_key"))
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]projectJSON, 0, len(projects))
	for _, p := range projects {
		data = append(data, projectData(p))
	}
	jsonResponse(w, 200, struct {
		Data       []projectJSON `json:"data"`
		NextCursor any           `json:"next_cursor"`
	}{Data: data})
}
