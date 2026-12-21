package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/muchblack/lite-linear/internal/service"
)

type labelJSON struct {
	ID          int64  `json:"id,string"`
	WorkspaceID int64  `json:"workspace_id,string"`
	Name        string `json:"name"`
	Color       string `json:"color"`
}

func labelData(l service.Label) labelJSON { return labelJSON{l.ID, l.WorkspaceID, l.Name, l.Color} }

func (s *server) createLabel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name  *string         `json:"name"`
		Color json.RawMessage `json:"color"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Name == nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	var color *string
	if body.Color != nil {
		if json.Unmarshal(body.Color, &color) != nil || color == nil {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	workspace := r.PathValue("workspace_key")
	id := r.Context().Value(identityKey{}).(identity)
	l, err := s.svc.CreateLabel(r.Context(), id.actor, workspace, *body.Name, color)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 201, map[string]any{"data": labelData(l)})
}

func (s *server) listLabels(w http.ResponseWriter, r *http.Request) {
	labels, err := s.svc.ListLabels(r.Context(), r.PathValue("workspace_key"))
	if err != nil {
		s.resourceError(w, err)
		return
	}
	data := make([]labelJSON, 0, len(labels))
	for _, l := range labels {
		data = append(data, labelData(l))
	}
	jsonResponse(w, 200, struct {
		Data       []labelJSON `json:"data"`
		NextCursor any         `json:"next_cursor"`
	}{Data: data})
}
