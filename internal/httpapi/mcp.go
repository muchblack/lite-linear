package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/muchblack/lite-linear/internal/service"
	"net/http"
	"strings"
	"unicode/utf8"
)

const issueHelp = "Status: backlog, todo, in_progress, paused, done, canceled. Priority: 0 = none/unspecified, 1 urgent, 2 high, 3 medium, 4 low; 0 sorts first. "

type mcpToolSpec struct {
	name, description string
	fields            map[string]mcpField
	required          []string
	readOnly          bool
	call              func(*server, context.Context, string, string, map[string]any) (any, error)
}

type mcpField struct {
	kind             string
	nullableOnUpdate bool
	nullable         bool
}

var mcpTools = []mcpToolSpec{
	{"list_projects", "List the workspace's projects (key, name, optional Chinese name_zh and read-only public setting); use the key as project_key.", map[string]mcpField{}, nil, true, (*server).mcpListProjects},
	{"save_project", "Create without id; key and name are required, name_zh is optional. Key format: [A-Z][A-Z0-9]{1,9}. Duplicate key returns KEY_EXISTS. Update with id using the numeric id from list_projects; at least one of key, name or name_zh is required. Absent fields are unchanged; name_zh: null clears the Chinese name. Changing key keeps the old key as an alias so old issue identifiers still resolve. The public setting cannot be changed over MCP; new projects are not public. If the create result is uncertain, call list_projects to check before deciding whether to resend.", map[string]mcpField{"id": {kind: "string"}, "key": {kind: "string"}, "name": {kind: "string"}, "name_zh": {kind: "string", nullable: true}}, nil, false, (*server).mcpSaveProject},
	{"list_labels", "List the workspace's labels (id and name); use the id in save_issue label_ids.", map[string]mcpField{}, nil, true, (*server).mcpListLabels},
	{"list_issues", issueHelp + "List issues; include_archived includes archived issues.", map[string]mcpField{"project_key": {kind: "string"}, "status": {kind: "string"}, "priority": {kind: "integer"}, "label": {kind: "string"}, "query": {kind: "string"}, "include_archived": {kind: "boolean"}, "limit": {kind: "integer"}, "cursor": {kind: "string"}}, nil, true, (*server).mcpListIssues},
	{"get_issue", "Read issue detail by ID or identifier, with comments_cursor and comments_limit paging.", map[string]mcpField{"id": {kind: "string"}, "comments_cursor": {kind: "string"}, "comments_limit": {kind: "integer"}}, []string{"id"}, true, (*server).mcpGetIssue},
	{"save_issue", issueHelp + "Create without id, update with id and version. On VERSION_CONFLICT re-read with get_issue and retry with current version. Archive via archived. Retry an uncertain create with the same request_id; different content causes IDEMPOTENCY_CONFLICT.", map[string]mcpField{"id": {kind: "string"}, "project_key": {kind: "string"}, "title": {kind: "string"}, "description": {kind: "string"}, "status": {kind: "string"}, "priority": {kind: "integer"}, "parent_id": {kind: "string", nullableOnUpdate: true}, "label_ids": {kind: "array"}, "request_id": {kind: "string"}, "version": {kind: "integer"}, "archived": {kind: "boolean"}, "estimate_hours": {kind: "number", nullable: true}, "actual_hours": {kind: "number", nullable: true}, "started_on": {kind: "string", nullable: true}, "completed_on": {kind: "string", nullable: true}, "tokens_claude": {kind: "integer", nullable: true}, "tokens_codex": {kind: "integer", nullable: true}, "tokens_agy": {kind: "integer", nullable: true}}, nil, false, (*server).mcpSaveIssue},
	{"save_comment", "Create a comment; not idempotent. On an uncertain result read comments before resending.", map[string]mcpField{"issue_id": {kind: "string"}, "body": {kind: "string"}}, []string{"issue_id", "body"}, false, (*server).mcpSaveComment},
	{"manage_relation", "Add or remove a blocks or relates relation; repeated calls return changed false.", map[string]mcpField{"action": {kind: "string"}, "issue_id": {kind: "string"}, "related_issue_id": {kind: "string"}, "type": {kind: "string"}}, []string{"action", "issue_id", "related_issue_id", "type"}, false, (*server).mcpManageRelation},
	{"list_documents", "List project documents; query supports keyword search including Chinese; include_archived includes archived documents. The list omits body; use get_document for full text.", map[string]mcpField{"project_key": {kind: "string"}, "query": {kind: "string"}, "include_archived": {kind: "boolean"}, "limit": {kind: "integer"}, "cursor": {kind: "string"}}, nil, true, (*server).mcpListDocuments},
	{"get_document", "Read a document by id, returning its full body and version.", map[string]mcpField{"id": {kind: "string"}}, []string{"id"}, true, (*server).mcpGetDocument},
	{"save_document", "Create without id, update with id and version. On VERSION_CONFLICT re-read with get_document and retry with current version. Archive or unarchive via archived. Retry an uncertain create with the same request_id; different content causes IDEMPOTENCY_CONFLICT.", map[string]mcpField{"id": {kind: "string"}, "project_key": {kind: "string"}, "title": {kind: "string"}, "body": {kind: "string"}, "request_id": {kind: "string"}, "version": {kind: "integer"}, "archived": {kind: "boolean"}}, nil, false, (*server).mcpSaveDocument},
}

func (s *server) mcpHandler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "lite-linear", Version: "1"}, nil)
	for _, spec := range mcpTools {
		properties := map[string]any{"workspace_key": map[string]any{"type": "string"}}
		for name, declaration := range spec.fields {
			field := map[string]any{"type": declaration.kind}
			if declaration.kind == "array" {
				field["items"] = map[string]any{"type": "string"}
			}
			if declaration.nullableOnUpdate || declaration.nullable {
				field["type"] = []string{declaration.kind, "null"}
			}
			properties[name] = field
		}
		server.AddTool(&mcp.Tool{Name: spec.name, Description: spec.description, InputSchema: map[string]any{"type": "object", "properties": properties, "additionalProperties": false, "required": append([]string{"workspace_key"}, spec.required...)}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: spec.readOnly}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args, err := decodeMCP(spec, req.Params.Arguments)
			var body any
			if err == nil {
				actor := ctx.Value(identityKey{}).(identity).actor
				body, err = spec.call(s, ctx, actor, mcpString(args, "workspace_key"), args)
			}
			if err != nil {
				status, code, details := resourceFailure(err)
				if status >= 500 {
					s.logger.Error("資料庫操作失敗", "error", err)
				}
				failure := map[string]any{"code": code, "message": http.StatusText(status)}
				if details != nil {
					failure["details"] = details
				}
				body = map[string]any{"error": failure}
			}
			data, marshalErr := json.Marshal(body)
			if marshalErr != nil {
				return nil, marshalErr
			}
			return &mcp.CallToolResult{IsError: err != nil, Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true, MaxRequestBodyBytes: 1 << 20, Logger: s.logger})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A listen stream never finishes on its own; the SDK ends it when the
		// request context is canceled. Other requests are left to drain.
		if r.Header.Get("Mcp-Method") == "subscriptions/listen" {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			defer context.AfterFunc(s.streams, cancel)()
			r = r.WithContext(ctx)
		}
		handler.ServeHTTP(w, r)
	})
}

func decodeMCP(spec mcpToolSpec, raw json.RawMessage) (map[string]any, error) {
	var fields map[string]json.RawMessage
	if !utf8.Valid(raw) || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, service.ErrInvalidArgument
	}
	for _, name := range append([]string{"workspace_key"}, spec.required...) {
		if fields[name] == nil {
			return nil, service.ErrInvalidArgument
		}
	}
	args := make(map[string]any, len(fields))
	for name, value := range fields {
		field, ok := spec.fields[name]
		if name == "workspace_key" {
			field, ok = mcpField{kind: "string"}, true
		}
		if !ok {
			return nil, service.ErrInvalidArgument
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			if field.nullable || field.nullableOnUpdate && fields["id"] != nil {
				args[name] = nil
				continue
			}
			return nil, service.ErrInvalidArgument
		}
		var target any
		switch field.kind {
		case "string":
			target = new(string)
		case "integer":
			target = new(int)
		case "number":
			target = new(float64)
		case "boolean":
			target = new(bool)
		case "array":
			var items []json.RawMessage
			if json.Unmarshal(value, &items) != nil {
				return nil, service.ErrInvalidArgument
			}
			for _, item := range items {
				var text string
				if bytes.Equal(bytes.TrimSpace(item), []byte("null")) || json.Unmarshal(item, &text) != nil {
					return nil, service.ErrInvalidArgument
				}
			}
			target = new([]string)
		}
		if json.Unmarshal(value, target) != nil {
			return nil, service.ErrInvalidArgument
		}
		switch v := target.(type) {
		case *string:
			args[name] = *v
		case *int:
			args[name] = *v
		case *float64:
			args[name] = *v
		case *bool:
			args[name] = *v
		case *[]string:
			args[name] = *v
		}
	}
	return args, nil
}

func mcpValue[T any](args map[string]any, key string) *T {
	value, ok := args[key].(T)
	if !ok {
		return nil
	}
	return &value
}
func mcpString(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}
func mcpLimit(args map[string]any, key string) (int, error) {
	limit := 50
	if v := mcpValue[int](args, key); v != nil {
		limit = *v
	}
	if limit < 1 || limit > 100 {
		return 0, service.ErrInvalidArgument
	}
	return limit, nil
}

func (s *server) mcpManageRelation(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	change := s.svc.AddRelation
	switch mcpString(args, "action") {
	case "add":
	case "remove":
		change = s.svc.RemoveRelation
	default:
		return nil, service.ErrInvalidArgument
	}
	changed, err := change(ctx, actor, workspace, service.RelationInput{IssueRef: mcpString(args, "issue_id"), RelatedRef: mcpString(args, "related_issue_id"), Type: mcpString(args, "type")})
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": map[string]bool{"changed": changed}}, nil
}

func (s *server) mcpSaveProject(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	if _, update := args["id"]; update {
		_, nameZhSet := args["name_zh"]
		p, err := s.svc.UpdateProjectByID(ctx, actor, workspace, mcpString(args, "id"), service.UpdateProjectInput{
			Key: mcpValue[string](args, "key"), Name: mcpValue[string](args, "name"),
			NameZh: mcpValue[string](args, "name_zh"), NameZhSet: nameZhSet,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": projectData(p)}, nil
	}
	if args["key"] == nil || args["name"] == nil {
		return nil, service.ErrInvalidArgument
	}
	p, err := s.svc.CreateProject(ctx, actor, workspace, mcpString(args, "key"), mcpString(args, "name"), mcpValue[string](args, "name_zh"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": projectData(p)}, nil
}

func (s *server) mcpListProjects(ctx context.Context, _, workspace string, _ map[string]any) (any, error) {
	projects, err := s.svc.ListProjects(ctx, workspace)
	if err != nil {
		return nil, err
	}
	data := make([]projectJSON, 0, len(projects))
	for _, p := range projects {
		data = append(data, projectData(p))
	}
	return map[string]any{"data": data, "next_cursor": nil}, nil
}

func (s *server) mcpListLabels(ctx context.Context, _, workspace string, _ map[string]any) (any, error) {
	labels, err := s.svc.ListLabels(ctx, workspace)
	if err != nil {
		return nil, err
	}
	data := make([]labelJSON, 0, len(labels))
	for _, l := range labels {
		data = append(data, labelData(l))
	}
	return map[string]any{"data": data, "next_cursor": nil}, nil
}

func (s *server) mcpSaveComment(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	c, err := s.svc.CreateComment(ctx, actor, workspace, mcpString(args, "issue_id"), mcpString(args, "body"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": commentData(c)}, nil
}

func (s *server) mcpGetIssue(ctx context.Context, _, workspace string, args map[string]any) (any, error) {
	limit, err := mcpLimit(args, "comments_limit")
	if err != nil {
		return nil, err
	}
	i, err := s.svc.GetIssueWithComments(ctx, workspace, mcpString(args, "id"), limit, mcpValue[string](args, "comments_cursor"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": issueData(i, true)}, nil
}

func mcpInt64(args map[string]any, key string) *int64 {
	if v := mcpValue[int](args, key); v != nil {
		n := int64(*v)
		return &n
	}
	return nil
}

func (s *server) mcpSaveIssue(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	if _, update := args["id"]; update {
		return s.mcpUpdateIssue(ctx, actor, workspace, args)
	}
	if args["version"] != nil || args["archived"] != nil || args["project_key"] == nil || args["title"] == nil {
		return nil, service.ErrInvalidArgument
	}
	in := service.CreateIssueInput{
		TokensClaude: mcpInt64(args, "tokens_claude"), TokensCodex: mcpInt64(args, "tokens_codex"), TokensAgy: mcpInt64(args, "tokens_agy"),
		EstimateHours: mcpValue[float64](args, "estimate_hours"), ActualHours: mcpValue[float64](args, "actual_hours"), StartedOn: mcpValue[string](args, "started_on"), CompletedOn: mcpValue[string](args, "completed_on"),
		ProjectKey: mcpString(args, "project_key"), Title: mcpString(args, "title"),
		Description: mcpString(args, "description"), Status: "todo",
		ParentID: mcpValue[string](args, "parent_id"), RequestID: mcpValue[string](args, "request_id"),
	}
	if status := mcpValue[string](args, "status"); status != nil {
		in.Status = *status
	}
	if priority := mcpValue[int](args, "priority"); priority != nil {
		in.Priority = *priority
	}
	if labels := mcpValue[[]string](args, "label_ids"); labels != nil {
		in.LabelIDs = *labels
	}
	if !service.ValidIssueStatus(in.Status) {
		return nil, service.ErrInvalidArgument
	}
	i, replayed, err := s.svc.CreateIssue(ctx, actor, workspace, in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": issueData(i, true), "replayed": replayed}, nil
}

func (s *server) mcpUpdateIssue(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	if args["project_key"] != nil || args["request_id"] != nil || args["version"] == nil {
		return nil, service.ErrInvalidArgument
	}
	_, parentSet := args["parent_id"]
	_, estimateSet := args["estimate_hours"]
	_, actualSet := args["actual_hours"]
	_, startedSet := args["started_on"]
	_, completedSet := args["completed_on"]
	in := service.UpdateIssueInput{Version: int64(*mcpValue[int](args, "version")), Title: mcpValue[string](args, "title"), Description: mcpValue[string](args, "description"), Status: mcpValue[string](args, "status"), Priority: mcpValue[int](args, "priority"), ParentSet: parentSet, ParentID: mcpValue[string](args, "parent_id"), LabelIDs: mcpValue[[]string](args, "label_ids"), Archived: mcpValue[bool](args, "archived")}
	in.EstimateHoursSet, in.ActualHoursSet, in.StartedOnSet, in.CompletedOnSet = estimateSet, actualSet, startedSet, completedSet
	in.EstimateHours, in.ActualHours, in.StartedOn, in.CompletedOn = mcpValue[float64](args, "estimate_hours"), mcpValue[float64](args, "actual_hours"), mcpValue[string](args, "started_on"), mcpValue[string](args, "completed_on")
	_, in.TokensClaudeSet = args["tokens_claude"]
	_, in.TokensCodexSet = args["tokens_codex"]
	_, in.TokensAgySet = args["tokens_agy"]
	in.TokensClaude, in.TokensCodex, in.TokensAgy = mcpInt64(args, "tokens_claude"), mcpInt64(args, "tokens_codex"), mcpInt64(args, "tokens_agy")
	i, err := s.svc.UpdateIssue(ctx, actor, workspace, mcpString(args, "id"), in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": issueData(i, true), "replayed": false}, nil
}

func (s *server) mcpSaveDocument(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	if _, update := args["id"]; update {
		return s.mcpUpdateDocument(ctx, actor, workspace, args)
	}
	if args["version"] != nil || args["archived"] != nil || args["project_key"] == nil || args["title"] == nil {
		return nil, service.ErrInvalidArgument
	}
	d, replayed, err := s.svc.CreateDocument(ctx, actor, workspace, service.CreateDocumentInput{ProjectKey: mcpString(args, "project_key"), Title: mcpString(args, "title"), Body: mcpString(args, "body"), RequestID: mcpValue[string](args, "request_id")})
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": documentData(d, true), "replayed": replayed}, nil
}

func (s *server) mcpUpdateDocument(ctx context.Context, actor, workspace string, args map[string]any) (any, error) {
	if args["project_key"] != nil || args["request_id"] != nil || args["version"] == nil {
		return nil, service.ErrInvalidArgument
	}
	in := service.UpdateDocumentInput{Version: int64(*mcpValue[int](args, "version")), Title: mcpValue[string](args, "title"), Body: mcpValue[string](args, "body"), Archived: mcpValue[bool](args, "archived")}
	d, err := s.svc.UpdateDocument(ctx, actor, workspace, mcpString(args, "id"), in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": documentData(d, true), "replayed": false}, nil
}

func (s *server) mcpGetDocument(ctx context.Context, _, workspace string, args map[string]any) (any, error) {
	d, err := s.svc.GetDocument(ctx, workspace, mcpString(args, "id"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": documentData(d, true)}, nil
}

func (s *server) mcpListDocuments(ctx context.Context, _, workspace string, args map[string]any) (any, error) {
	limit, err := mcpLimit(args, "limit")
	if err != nil {
		return nil, err
	}
	in := service.ListDocumentsInput{ProjectKey: mcpString(args, "project_key"), Query: mcpString(args, "query"), Limit: limit, Cursor: mcpValue[string](args, "cursor")}
	if v := mcpValue[bool](args, "include_archived"); v != nil {
		in.IncludeArchived = *v
	}
	if args["project_key"] != nil && strings.TrimSpace(in.ProjectKey) == "" {
		return nil, service.ErrNotFound
	}
	documents, next, err := s.svc.ListDocuments(ctx, workspace, in)
	if err != nil {
		return nil, err
	}
	data := make([]map[string]any, 0, len(documents))
	for _, d := range documents {
		data = append(data, documentData(d, false))
	}
	return map[string]any{"data": data, "next_cursor": next}, nil
}

func (s *server) mcpListIssues(ctx context.Context, _, workspace string, args map[string]any) (any, error) {
	limit, err := mcpLimit(args, "limit")
	if err != nil {
		return nil, err
	}
	in := service.ListIssuesInput{ProjectKey: mcpString(args, "project_key"), Status: mcpString(args, "status"), Label: mcpString(args, "label"), Query: mcpString(args, "query"), Priority: mcpValue[int](args, "priority"), Limit: limit, Cursor: mcpValue[string](args, "cursor")}
	if v := mcpValue[bool](args, "include_archived"); v != nil {
		in.IncludeArchived = *v
	}
	if args["status"] != nil && !service.ValidIssueStatus(in.Status) {
		return nil, service.ErrInvalidArgument
	}
	if args["project_key"] != nil && strings.TrimSpace(in.ProjectKey) == "" || args["label"] != nil && in.Label == "" {
		return nil, service.ErrNotFound
	}
	issues, next, err := s.svc.ListIssues(ctx, workspace, in)
	if err != nil {
		return nil, err
	}
	data := make([]map[string]any, 0, len(issues))
	for _, i := range issues {
		data = append(data, issueData(i, false))
	}
	return map[string]any{"data": data, "next_cursor": next}, nil
}
