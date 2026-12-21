package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"
)

// 共用情境驗證兩個入口都由服務決定日期，並接受跨午夜的任一日期。
func checkAutoDatesTransport(t *testing.T, create func() map[string]any, update func(map[string]any, map[string]any) map[string]any) {
	t.Helper()
	i := create()
	for _, tc := range []struct{ status, field string }{{"in_progress", "started_on"}, {"done", "completed_on"}} {
		before := time.Now().Format("2006-01-02")
		i = update(i, map[string]any{"status": tc.status})
		after := time.Now().Format("2006-01-02")
		if i[tc.field] != before && i[tc.field] != after {
			t.Fatalf("%s=%v want %s or %s", tc.field, i[tc.field], before, after)
		}
		for _, date := range []any{"2000-01-01", nil} {
			j := update(create(), map[string]any{"status": tc.status, tc.field: date})
			if j[tc.field] != date {
				t.Fatalf("explicit %s=%v want %v", tc.field, j[tc.field], date)
			}
		}
	}
}

func TestAutoDatesHTTP(t *testing.T) {
	f := issueSetup(t)
	checkAutoDatesTransport(t, func() map[string]any {
		w := issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"dates"}`)
		expect(t, w, 201, "")
		return issueData(t, w)
	}, func(i, fields map[string]any) map[string]any {
		fields["version"] = i["version"]
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		w := issueCall(f, "PATCH", "personal", "/"+i["id"].(string), string(body))
		expect(t, w, 200, "")
		return issueData(t, w)
	})
}

func TestAutoDatesMCP(t *testing.T) {
	f := agentFixture(t)
	session := mcpSession(t, f)
	checkAutoDatesTransport(t, func() map[string]any {
		return callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"dates"}`, "")["data"].(map[string]any)
	}, func(i, fields map[string]any) map[string]any {
		fields["workspace_key"], fields["id"], fields["version"] = "work", i["id"], i["version"]
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		result := callMCP(t, session, "save_issue", string(body), "")
		data, ok := result["data"].(map[string]any)
		if !ok {
			t.Fatalf("missing issue data: %v", result)
		}
		return data
	})
}
