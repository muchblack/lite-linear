package httpapi_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestLabelAPI(t *testing.T) {
	f := setup(t)
	for _, workspace := range []string{"personal", "company"} {
		expect(t, f.request("POST", "/api/workspaces", fmt.Sprintf(`{"key":%q,"name":%q}`, workspace, workspace), "", "Bearer api-secret", "", "", nil), 201, "")
		path := "/api/workspaces/" + workspace + "/labels"
		expect(t, f.request("GET", path, "", "", "Bearer api-secret", "", "", nil), 200, `{"data":[],"next_cursor":null}`)
		for _, name := range []string{" 緊急 ", "bug", "Bug"} {
			body := fmt.Sprintf(`{"name":%q}`, name)
			color := "#6b7280"
			if name == "Bug" {
				body = `{"name":"Bug","color":"#AaBbCc"}`
				color = "#aabbcc"
			}
			w := f.request("POST", path, body, "", "Bearer api-secret", "", "", nil)
			expect(t, w, 201, `"color":"`+color+`"`)
			var result struct {
				Data map[string]string `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if d := result.Data; len(d) != 4 || d["id"] == "" || d["workspace_id"] == "" || d["name"] != strings.TrimSpace(name) {
				t.Fatalf("label shape: %s", w.Body.String())
			}
		}
		expect(t, f.request("POST", path, `{"name":"緊急"}`, "", "Bearer api-secret", "", "", nil), 409, "KEY_EXISTS")
		w := f.request("GET", path, "", "", "Bearer api-secret", "", "", nil)
		expect(t, w, 200, `"next_cursor":null`)
		var list struct {
			Data []map[string]string `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if len(list.Data) != 3 || list.Data[0]["name"] != "Bug" || list.Data[1]["name"] != "bug" || list.Data[2]["name"] != "緊急" {
			t.Fatalf("ordering/isolation: %s", w.Body.String())
		}
		var id string
		if err := f.db.QueryRow("SELECT id FROM workspaces WHERE key=?", workspace).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, row := range list.Data {
			if row["workspace_id"] != id {
				t.Fatal("workspace leaked")
			}
		}
	}
	for _, workspace := range []string{"missing", "PERSONAL", "personal%20"} {
		for _, method := range []string{"GET", "POST"} {
			expect(t, f.request(method, "/api/workspaces/"+workspace+"/labels", `{"name":"ok"}`, "", "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
		}
	}
	for _, body := range []string{
		`{}`, `null`, `[]`, `{"name":null}`, `{"name":5}`, `{"name":"ok","color":null}`, `{"name":"ok","color":5}`, `{"name":"ok","workspace":"company"}`, `{"name":"ok","extra":true}`, `{"name":"ok"} {}`, `{"name":"ok"} null`,
		`{"name":" "}`, `{"name":"` + strings.Repeat("中", 51) + `"}`, `{"name":"ok","color":""}`, `{"name":"ok","color":"#123"}`, `{"name":"ok","color":"#gggggg"}`, `{"name":"ok","color":" #aabbcc"}`,
	} {
		for _, workspace := range []string{"personal", "missing"} {
			expect(t, f.request("POST", "/api/workspaces/"+workspace+"/labels", body, "", "Bearer api-secret", "", "", nil), 400, "INVALID_ARGUMENT")
		}
	}
	path := "/api/workspaces/personal/labels"
	expect(t, f.request("POST", "/api/workspaces/missing/labels", strings.Repeat(" ", 1<<20)+`{}`, "", "Bearer api-secret", "", "", nil), 413, "PAYLOAD_TOO_LARGE")
	for _, method := range []string{"GET", "POST"} {
		expect(t, f.request(method, path, `{"name":"ok"}`, "", "", "", "", nil), 401, "UNAUTHENTICATED")
	}
	c := f.login("secret").Result().Cookies()[0]
	for _, o := range []string{"", "https://evil.test"} {
		expect(t, f.request("POST", path, `{"name":"ok"}`, o, "", "", "", c), 403, "ORIGIN_REJECTED")
	}
	expect(t, f.request("POST", path, `{"name":"ok"}`, origin, "", "", "", c), 201, `"name":"ok"`)
	if strings.Count(f.log.String(), "Label 已建立") != 7 || !strings.Contains(f.log.String(), "workspace_key=company") || !strings.Contains(f.log.String(), "name=緊急") || !strings.Contains(f.log.String(), "actor=user") {
		t.Fatalf("creation logs: %s", f.log.String())
	}
	var labels, activity int
	if err := f.db.QueryRow("SELECT count(*) FROM labels").Scan(&labels); err != nil || labels != 7 {
		t.Fatalf("invalid request wrote rows: %d %v", labels, err)
	}
	if err := f.db.QueryRow("SELECT count(*) FROM activity").Scan(&activity); err != nil || activity != 0 {
		t.Fatalf("activity=%d %v", activity, err)
	}
}
