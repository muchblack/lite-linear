package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/service"
)

func (s *server) changeRelation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Issue   json.RawMessage `json:"issue_id"`
		Related json.RawMessage `json:"related_issue_id"`
		Type    json.RawMessage `json:"type"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	var in service.RelationInput
	for _, f := range []struct {
		raw    json.RawMessage
		target *string
	}{{body.Issue, &in.IssueRef}, {body.Related, &in.RelatedRef}, {body.Type, &in.Type}} {
		if len(f.raw) == 0 || bytes.Equal(bytes.TrimSpace(f.raw), []byte("null")) || !utf8.Valid(f.raw) || json.Unmarshal(f.raw, f.target) != nil {
			failure(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	actor := r.Context().Value(identityKey{}).(identity).actor
	change := s.svc.AddRelation
	if r.Method == "DELETE" {
		change = s.svc.RemoveRelation
	}
	changed, err := change(r.Context(), actor, r.PathValue("workspace_key"), in)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"data": map[string]bool{"changed": changed}})
}
