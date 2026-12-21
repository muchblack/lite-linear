package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/muchblack/lite-linear/internal/config"
	"github.com/muchblack/lite-linear/internal/linear"
	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func runImportLinear(stop context.Context, args []string, stdout, stderr io.Writer) int {
	key := os.Getenv("LINEAR_API_KEY")
	var out, errout bytes.Buffer
	code := importLinear(stop, args, key, &out, &errout)
	clean := func(s string) string {
		if key != "" {
			return strings.ReplaceAll(s, key, "[REDACTED]")
		}
		return s
	}
	if _, err := io.WriteString(stdout, clean(out.String())); err != nil {
		code = 1
	}
	if _, err := io.WriteString(stderr, clean(errout.String())); err != nil {
		code = 1
	}
	return code
}

func importLinear(stop context.Context, args []string, key string, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	if strings.TrimSpace(key) == "" {
		return fail(errors.New("缺少 LINEAR_API_KEY"))
	}
	flags := flag.NewFlagSet("import linear", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", config.DefaultPath, "設定檔路徑")
	workspace := flags.String("workspace", "", "目標 Workspace key")
	project := flags.String("project", "", "目標 Project key")
	source := flags.String("linear-project", "", "Linear project 名稱或 ID")
	if flags.Parse(args) != nil {
		return 1
	}
	if *workspace == "" || *project == "" || *source == "" || flags.NArg() != 0 {
		return fail(errors.New("usage: lite-linear import linear --workspace <key> --project <KEY> --linear-project <name-or-id> [--config <path>]"))
	}
	*project = strings.ToUpper(strings.TrimSpace(*project))
	c, err := config.Load(*path)
	if err != nil {
		return fail(err)
	}
	if err = c.Validate(false); err != nil {
		return fail(err)
	}
	db, err := store.Open(c.DatabasePath)
	if err != nil {
		return fail(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(stop, 30*time.Minute)
	defer cancel()
	// The target must already exist; do not migrate or create anything on a failed fetch.
	svc := service.New(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	targetID, err := importTarget(ctx, svc, *workspace, *project)
	if err != nil {
		return fail(err)
	}
	issues, err := (linear.Client{Key: key}).Fetch(ctx, *source)
	if err != nil {
		return fail(err)
	}
	report := linearImportReport{}
	local, err := importLinearIssues(ctx, svc, *workspace, *project, issues, &report)
	if err != nil {
		return fail(err)
	}
	importLinearLinks(ctx, svc, *workspace, targetID, issues, local, &report)
	if err = report.write(stdout); err != nil {
		return fail(err)
	}
	if report.failed > 0 {
		return 1
	}
	return 0
}

func importTarget(ctx context.Context, svc *service.Service, workspace, project string) (int64, error) {
	projects, err := svc.ListProjects(ctx, workspace)
	if err != nil {
		return 0, err
	}
	for _, p := range projects {
		if p.Key == project {
			return p.ID, nil
		}
	}
	return 0, errors.New("目標 Project not found")
}

type linearImportReport struct {
	imported, skipped, failed int
	lines                     []string
}

func (r *linearImportReport) item(kind string, i linear.Issue, ref, reason string) {
	r.lines = append(r.lines, fmt.Sprintf("%s\t%s\t%s\t%s", kind, i.Identifier, ref, reason))
	switch kind {
	case "imported":
		r.imported++
	case "skipped":
		r.skipped++
	case "failed":
		r.failed++
	}
}
func (r *linearImportReport) write(out io.Writer) error {
	_, err := fmt.Fprintf(out, "imported: %d / skipped: %d / failed: %d\n%s\n", r.imported, r.skipped, r.failed, strings.Join(r.lines, "\n"))
	return err
}

// linearStatus maps a Linear workflow state type to a lite-linear status.
// Linear closes duplicates without doing the work, which is what canceled means here.
var linearStatus = map[string]string{
	"triage":    "backlog",
	"backlog":   "backlog",
	"unstarted": "todo",
	"started":   "in_progress",
	"completed": "done",
	"canceled":  "canceled",
	"duplicate": "canceled",
}

func importLinearIssues(ctx context.Context, svc *service.Service, workspace, project string, issues []linear.Issue, report *linearImportReport) (map[string]service.Issue, error) {
	slices.SortStableFunc(issues, func(a, b linear.Issue) int {
		if n := a.CreatedAt.Compare(b.CreatedAt); n != 0 {
			return n
		}
		number := func(id string) int64 { _, v, _ := strings.Cut(id, "-"); n, _ := strconv.ParseInt(v, 10, 64); return n }
		if number(a.Identifier) < number(b.Identifier) {
			return -1
		}
		if number(a.Identifier) > number(b.Identifier) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	labels, err := svc.ListLabels(ctx, workspace)
	if err != nil {
		return nil, err
	}
	labelIDs := map[string]string{}
	for _, l := range labels {
		labelIDs[l.Name] = strconv.FormatInt(l.ID, 10)
	}
	labelErrors := map[string]error{}
	local := map[string]service.Issue{}
	item := report.item
	const layout = "2006-01-02 15:04:05"
	for _, i := range issues {
		requestID := "linear:" + i.ID
		// Resolve replays before inspecting changed source content or creating labels.
		existing, lookupErr := svc.ImportedIssue(ctx, workspace, requestID)
		if lookupErr == nil {
			local[i.ID] = existing
			item("skipped", i, existing.Identifier(), "already imported")
			continue
		}
		if !errors.Is(lookupErr, service.ErrNotFound) {
			item("failed", i, "", lookupErr.Error())
			continue
		}
		status := linearStatus[i.State.Type]
		if status == "" {
			item("failed", i, "", "未知 Linear state type")
			continue
		}
		in := service.CreateIssueInput{ProjectKey: project, Title: i.Title, Description: i.Description + "\n\nLinear: " + i.Identifier + "\n" + i.URL, Status: status, Priority: i.Priority, RequestID: &requestID}
		var issueErr error
		in.LabelIDs, issueErr = resolveImportLabels(ctx, svc, workspace, i.Labels, labelIDs, labelErrors)
		if issueErr != nil {
			item("failed", i, "", issueErr.Error())
			continue
		}
		slices.SortStableFunc(i.Comments, func(a, b linear.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
		comments := make([]string, 0, len(i.Comments))
		for _, c := range i.Comments {
			author := "unknown"
			if c.User != nil && c.User.Name != "" {
				author = c.User.Name
			}
			comments = append(comments, author+" — "+c.CreatedAt.UTC().Format(time.RFC3339)+"\n\n"+c.Body)
		}
		var archived *string
		if i.ArchivedAt != nil {
			v := i.ArchivedAt.UTC().Format(layout)
			archived = &v
		}
		created, replay, err := svc.ImportIssue(ctx, workspace, in, i.CreatedAt.UTC().Format(layout), archived, comments)
		if err != nil {
			reason := err.Error()
			if errors.Is(err, service.ErrIdempotencyConflict) {
				reason = "request_id 已存在於其他 Workspace"
			}
			item("failed", i, "", reason)
			continue
		}
		local[i.ID] = created
		if replay {
			item("skipped", i, created.Identifier(), "already imported")
		} else {
			item("imported", i, created.Identifier(), "")
		}
	}
	return local, nil
}

func importLinearLinks(ctx context.Context, svc *service.Service, workspace string, targetID int64, issues []linear.Issue, local map[string]service.Issue, report *linearImportReport) {
	item := report.item
	for _, i := range issues {
		current, ok := local[i.ID]
		if !ok {
			continue
		}
		if i.Parent != nil {
			parent, ok := local[i.Parent.ID]
			if !ok {
				item("skipped", i, current.Identifier(), "parent: 目標不在本次已匯入集合")
			} else if parent.ProjectID != targetID || current.ProjectID != targetID {
				item("skipped", i, current.Identifier(), "parent: 目標不在目標 Project")
			} else {
				// Refresh optimistic version because another parent's update may have changed it.
				latest, err := svc.ImportedIssue(ctx, workspace, "linear:"+i.ID)
				if err == nil && (latest.ParentID == nil || *latest.ParentID != parent.ID) {
					ref := strconv.FormatInt(parent.ID, 10)
					_, err = svc.UpdateIssue(ctx, "cli", workspace, current.Identifier(), service.UpdateIssueInput{Version: latest.Version, ParentSet: true, ParentID: &ref})
				}
				if err != nil {
					item("failed", i, current.Identifier(), "parent: "+err.Error())
				} else {
					item("applied", i, current.Identifier(), "parent")
				}
			}
		}
		for _, r := range i.Relations {
			kind := map[string]string{"blocks": "blocks", "related": "relates"}[r.Type]
			if kind == "" {
				item("skipped", i, current.Identifier(), "relation: 不支援 "+r.Type)
				continue
			}
			target, ok := local[r.RelatedIssue.ID]
			if !ok {
				item("skipped", i, current.Identifier(), "relation: 目標不在本次已匯入集合")
				continue
			}
			_, err := svc.AddRelation(ctx, "cli", workspace, service.RelationInput{IssueRef: current.Identifier(), RelatedRef: target.Identifier(), Type: kind})
			if err != nil {
				item("failed", i, current.Identifier(), "relation: "+err.Error())
			} else {
				item("applied", i, current.Identifier(), "relation: "+kind+" "+target.Identifier())
			}
		}
	}
}

func resolveImportLabels(ctx context.Context, svc *service.Service, workspace string, labels []linear.Label, ids map[string]string, failures map[string]error) ([]string, error) {
	var result []string
	for _, l := range labels {
		name := strings.TrimSpace(l.Name)
		color := strings.ToLower(l.Color)
		if len(color) == 4 && color[0] == '#' {
			color = fmt.Sprintf("#%c%c%c%c%c%c", color[1], color[1], color[2], color[2], color[3], color[3])
		}
		// Validate even reused labels; malformed source labels fail their issues.
		valid := len(color) == 7 && strings.HasPrefix(color, "#")
		if valid {
			_, err := strconv.ParseUint(color[1:], 16, 24)
			valid = err == nil
		}
		if !valid {
			return nil, errors.New("Linear label color 無效")
		}
		if err := failures[name]; err != nil {
			return nil, err
		}
		id, ok := ids[name]
		if !ok {
			created, err := svc.CreateLabel(ctx, "cli", workspace, name, &color)
			if errors.Is(err, service.ErrKeyExists) {
				all, e := svc.ListLabels(ctx, workspace)
				err = e
				for _, v := range all {
					if v.Name == name {
						created = v
					}
				}
			}
			if err != nil {
				failures[name] = err
				return nil, err
			}
			id = strconv.FormatInt(created.ID, 10)
			ids[name] = id
		}
		result = append(result, id)
	}
	return result, nil
}
