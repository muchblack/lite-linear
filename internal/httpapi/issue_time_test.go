package httpapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
)

func TestIssueTimeIdempotency(t *testing.T) {
	f := issueSetup(t)
	const body = `{"project_key":"WEB","title":"legacy","request_id":"legacy-time"}`
	expect(t, issueCall(f, "POST", "personal", "", body), 201, "")
	var hash string
	if err := f.db.QueryRow(`SELECT request_hash FROM issues WHERE id=1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	canonical := `[1,1,"legacy","","todo",0,null,[]]`
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(canonical)))
	if hash != want {
		t.Fatalf("legacy hash %s want %s", hash, want)
	}
	expect(t, issueCall(f, "POST", "personal", "", body), 200, `"replayed":true`)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"legacy","request_id":"legacy-time","estimate_hours":null,"actual_hours":null,"started_on":null,"completed_on":null}`), 200, `"replayed":true`)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"legacy","request_id":"legacy-time","estimate_hours":1}`), 409, "IDEMPOTENCY_CONFLICT")
	const timed = `{"project_key":"WEB","title":"timed","request_id":"timed","estimate_hours":1.5}`
	expect(t, issueCall(f, "POST", "personal", "", timed), 201, "")
	expect(t, issueCall(f, "POST", "personal", "", timed), 200, `"replayed":true`)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"timed","request_id":"timed","estimate_hours":2}`), 409, "IDEMPOTENCY_CONFLICT")
}

func TestIssueTimeHTTP(t *testing.T) {
	f := issueSetup(t)
	const fields = `"estimate_hours":1.5,"actual_hours":0.25,"started_on":"2026-12-01","completed_on":"2026-12-07"`
	w := issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"time",`+fields+`}`)
	expect(t, w, 201, "")
	want := map[string]any{"estimate_hours": 1.5, "actual_hours": 0.25, "started_on": "2026-12-01", "completed_on": "2026-12-07"}
	check := func(d map[string]any) {
		t.Helper()
		for k, v := range want {
			got, ok := d[k]
			if !ok || got != v {
				t.Fatalf("%s=%v want %v", k, got, v)
			}
		}
	}
	check(issueData(t, w))
	check(issueData(t, issueCall(f, "GET", "personal", "/1", "")))
	var list struct{ Data []map[string]any }
	if err := json.Unmarshal(issueCall(f, "GET", "personal", "", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	check(list.Data[0])
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,`+fields+`}`), 200, `"version":1`)
	before := updateSnapshot(t, f)
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1}`), 200, `"version":1`)
	if updateSnapshot(t, f) != before {
		t.Fatal("no-op mutated")
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"estimate_hours":2,"actual_hours":1,"started_on":"2026-12-02","completed_on":"2026-12-08"}`), 200, `"version":2`)
	for k, v := range map[string]string{"estimate_hours": "2", "actual_hours": "1", "started_on": `"2026-12-02"`, "completed_on": `"2026-12-08"`} {
		var old, new string
		if err := f.db.QueryRow(`SELECT old_value,new_value FROM activity WHERE field=?`, k).Scan(&old, &new); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(want[k])
		if old != string(b) || new != v {
			t.Fatalf("activity %s: %s %s", k, old, new)
		}
	}
	w = issueCall(f, "PATCH", "personal", "/1", `{"version":2,"estimate_hours":null,"actual_hours":null,"started_on":null,"completed_on":null}`)
	expect(t, w, 200, `"version":3`)
	for k := range want {
		want[k] = nil
	}
	check(issueData(t, w))
	w = issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"unset"}`)
	expect(t, w, 201, "")
	check(issueData(t, w))
	w = issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"null","estimate_hours":null,"actual_hours":null,"started_on":null,"completed_on":null}`)
	expect(t, w, 201, "")
	check(issueData(t, w))
}

func TestIssueTimeValidation(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"stored","completed_on":"2026-12-07"}`), 201, "")
	for _, field := range []string{"estimate_hours", "actual_hours"} {
		for _, v := range []string{"-1", "1.3", "10000.25", `"1"`, "true", "1e999"} {
			extra := fmt.Sprintf(`%q:%s`, field, v)
			expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"bad",`+extra+`}`), 400, "INVALID_ARGUMENT")
			expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,`+extra+`}`), 400, "INVALID_ARGUMENT")
		}
	}
	for _, extra := range []string{`"started_on":"2026-02-30"`, `"completed_on":"2026-1-5"`, `"started_on":"2026-01-01T00:00:00Z"`, `"completed_on":1`, `"started_on":"2026-12-08","completed_on":"2026-12-07"`} {
		expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"bad",`+extra+`}`), 400, "INVALID_ARGUMENT")
		expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,`+extra+`}`), 400, "INVALID_ARGUMENT")
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"started_on":"2026-12-08"}`), 400, "INVALID_ARGUMENT")
	for _, v := range []string{"0", "0.25", "10000", "-0"} {
		w := issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"boundary","estimate_hours":`+v+`,"actual_hours":`+v+`,"started_on":"2026-12-07","completed_on":"2026-12-07"}`)
		expect(t, w, 201, "")
		if v == "-0" {
			expect(t, w, 201, `"estimate_hours":0`)
			expect(t, w, 201, `"actual_hours":0`)
		}
	}
}
