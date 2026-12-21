package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/muchblack/lite-linear/internal/service"
)

type exportJSON struct {
	ExportVersion int                    `json:"export_version"`
	SchemaVersion int64                  `json:"schema_version"`
	ExportedAt    string                 `json:"exported_at"`
	Workspace     workspaceJSON          `json:"workspace"`
	Projects      []exportProjectJSON    `json:"projects"`
	Issues        []exportIssueJSON      `json:"issues"`
	Comments      []exportCommentJSON    `json:"comments"`
	Activity      []exportActivityJSON   `json:"activity"`
	Labels        []labelJSON            `json:"labels"`
	IssueLabels   []exportIssueLabelJSON `json:"issue_labels"`
	Relations     []exportRelationJSON   `json:"relations"`
	Documents     []exportDocumentJSON   `json:"documents"`
}

type exportDocumentJSON struct {
	ID         int64                `json:"id,string"`
	ProjectID  int64                `json:"project_id,string"`
	ProjectKey string               `json:"project_key"`
	Title      string               `json:"title"`
	Body       string               `json:"body"`
	Version    int64                `json:"version"`
	RequestID  *string              `json:"request_id"`
	ArchivedAt *string              `json:"archived_at"`
	CreatedAt  string               `json:"created_at"`
	UpdatedAt  string               `json:"updated_at"`
	Revisions  []exportRevisionJSON `json:"revisions"`
}

type exportRevisionJSON struct {
	ID        int64  `json:"id,string"`
	Version   int64  `json:"version"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Actor     string `json:"actor"`
	CreatedAt string `json:"created_at"`
}

type exportProjectJSON struct {
	ID          int64   `json:"id,string"`
	WorkspaceID int64   `json:"workspace_id,string"`
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	NameZh      *string `json:"name_zh"`
	NextSeq     int64   `json:"next_seq"`
	CreatedAt   string  `json:"created_at"`
}

type exportIssueJSON struct {
	TokensClaude  *int64   `json:"tokens_claude"`
	TokensCodex   *int64   `json:"tokens_codex"`
	TokensAgy     *int64   `json:"tokens_agy"`
	EstimateHours *float64 `json:"estimate_hours"`
	ActualHours   *float64 `json:"actual_hours"`
	StartedOn     *string  `json:"started_on"`
	CompletedOn   *string  `json:"completed_on"`
	ID            int64    `json:"id,string"`
	ProjectID     int64    `json:"project_id,string"`
	ProjectKey    string   `json:"project_key"`
	Seq           int64    `json:"seq"`
	Identifier    string   `json:"identifier"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	Status        string   `json:"status"`
	Priority      int      `json:"priority"`
	ParentID      *int64   `json:"parent_id,string"`
	Version       int64    `json:"version"`
	RequestID     *string  `json:"request_id"`
	ArchivedAt    *string  `json:"archived_at"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

type exportCommentJSON struct {
	ID        int64  `json:"id,string"`
	IssueID   int64  `json:"issue_id,string"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type exportActivityJSON struct {
	ID        int64           `json:"id,string"`
	IssueID   int64           `json:"issue_id,string"`
	Actor     string          `json:"actor"`
	Field     string          `json:"field"`
	OldValue  json.RawMessage `json:"old_value"`
	NewValue  json.RawMessage `json:"new_value"`
	CreatedAt string          `json:"created_at"`
}

type exportIssueLabelJSON struct {
	IssueID int64 `json:"issue_id,string"`
	LabelID int64 `json:"label_id,string"`
}

type exportRelationJSON struct {
	IssueID        int64  `json:"issue_id,string"`
	RelatedIssueID int64  `json:"related_issue_id,string"`
	Type           string `json:"type"`
}

func exportData(snapshot service.ExportSnapshot, stamp time.Time) exportJSON {
	doc := exportJSON{
		ExportVersion: 1, SchemaVersion: snapshot.SchemaVersion, ExportedAt: stamp.UTC().Format(time.RFC3339), Workspace: workspaceData(snapshot.Workspace),
		Projects:    make([]exportProjectJSON, 0, len(snapshot.Projects)),
		Issues:      make([]exportIssueJSON, 0, len(snapshot.Issues)),
		Comments:    make([]exportCommentJSON, 0, len(snapshot.Comments)),
		Activity:    make([]exportActivityJSON, 0, len(snapshot.Activity)),
		Labels:      make([]labelJSON, 0, len(snapshot.Labels)),
		IssueLabels: make([]exportIssueLabelJSON, 0, len(snapshot.IssueLabels)),
		Relations:   make([]exportRelationJSON, 0, len(snapshot.Relations)),
		Documents:   make([]exportDocumentJSON, 0, len(snapshot.Documents)),
	}
	for _, p := range snapshot.Projects {
		doc.Projects = append(doc.Projects, exportProjectJSON{ID: p.ID, WorkspaceID: p.WorkspaceID, Key: p.Key, Name: p.Name, NameZh: p.NameZh, NextSeq: p.NextSeq, CreatedAt: createdAt(p.CreatedAt)})
	}
	for _, i := range snapshot.Issues {
		var archived *string
		if i.ArchivedAt != nil {
			value := createdAt(*i.ArchivedAt)
			archived = &value
		}
		doc.Issues = append(doc.Issues, exportIssueJSON{TokensClaude: i.TokensClaude, TokensCodex: i.TokensCodex, TokensAgy: i.TokensAgy, EstimateHours: i.EstimateHours, ActualHours: i.ActualHours, StartedOn: i.StartedOn, CompletedOn: i.CompletedOn, ID: i.ID, ProjectID: i.ProjectID, ProjectKey: i.ProjectKey, Seq: i.Seq, Identifier: i.Identifier, Title: i.Title, Description: i.Description, Status: i.Status, Priority: i.Priority, ParentID: i.ParentID, Version: i.Version, RequestID: i.RequestID, ArchivedAt: archived, CreatedAt: createdAt(i.CreatedAt), UpdatedAt: createdAt(i.UpdatedAt)})
	}
	for _, c := range snapshot.Comments {
		doc.Comments = append(doc.Comments, exportCommentJSON{ID: c.ID, IssueID: c.IssueID, Author: c.Author, Body: c.Body, CreatedAt: createdAt(c.CreatedAt)})
	}
	for _, a := range snapshot.Activity {
		var oldValue, newValue json.RawMessage
		if a.OldValue != nil {
			oldValue = json.RawMessage(*a.OldValue)
		}
		if a.NewValue != nil {
			newValue = json.RawMessage(*a.NewValue)
		}
		doc.Activity = append(doc.Activity, exportActivityJSON{ID: a.ID, IssueID: a.IssueID, Actor: a.Actor, Field: a.Field, OldValue: oldValue, NewValue: newValue, CreatedAt: createdAt(a.CreatedAt)})
	}
	for _, l := range snapshot.Labels {
		doc.Labels = append(doc.Labels, labelData(l))
	}
	for _, il := range snapshot.IssueLabels {
		doc.IssueLabels = append(doc.IssueLabels, exportIssueLabelJSON{IssueID: il.IssueID, LabelID: il.LabelID})
	}
	for _, r := range snapshot.Relations {
		doc.Relations = append(doc.Relations, exportRelationJSON{IssueID: r.IssueID, RelatedIssueID: r.RelatedIssueID, Type: r.Type})
	}
	for _, d := range snapshot.Documents {
		var archived *string
		if d.ArchivedAt != nil {
			value := createdAt(*d.ArchivedAt)
			archived = &value
		}
		revisions := make([]exportRevisionJSON, 0, len(d.Revisions))
		for _, r := range d.Revisions {
			revisions = append(revisions, exportRevisionJSON{ID: r.ID, Version: r.Version, Title: r.Title, Body: r.Body, Actor: r.Actor, CreatedAt: createdAt(r.CreatedAt)})
		}
		doc.Documents = append(doc.Documents, exportDocumentJSON{ID: d.ID, ProjectID: d.ProjectID, ProjectKey: d.ProjectKey, Title: d.Title, Body: d.Body, Version: d.Version, RequestID: d.RequestID, ArchivedAt: archived, CreatedAt: createdAt(d.CreatedAt), UpdatedAt: createdAt(d.UpdatedAt), Revisions: revisions})
	}
	return doc
}

func (s *server) exportWorkspace(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	stamp := s.now().UTC()
	key := r.PathValue("workspace_key")
	snapshot, err := s.svc.ExportWorkspace(r.Context(), key)
	if err != nil {
		s.resourceError(w, err)
		return
	}
	body, err := json.Marshal(exportData(snapshot, stamp))
	if err != nil {
		s.resourceError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="lite-linear-%s-%s.json"`, key, stamp.Format("20060102T150405Z")))
	if _, err = w.Write(body); err == nil {
		s.logger.Info("Workspace 已匯出", "workspace_key", key, "actor", r.Context().Value(identityKey{}).(identity).actor, "bytes", len(body), "duration", time.Since(started))
	}
}
