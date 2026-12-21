package httpapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
)

func TestIssueTokensIdempotency(t *testing.T) {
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
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"legacy","request_id":"legacy-time","tokens_claude":null,"tokens_codex":null,"tokens_agy":null}`), 200, `"replayed":true`)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"legacy","request_id":"legacy-time","estimate_hours":1}`), 409, "IDEMPOTENCY_CONFLICT")
	const timed = `{"project_key":"WEB","title":"timed","request_id":"timed","estimate_hours":1.5}`
	expect(t, issueCall(f, "POST", "personal", "", timed), 201, "")
	if err := f.db.QueryRow(`SELECT request_hash FROM issues WHERE id=2`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	want = fmt.Sprintf("%x", sha256.Sum256([]byte(`[1,1,"timed","","todo",0,null,[],1.5,null,null,null]`)))
	if hash != want {
		t.Fatalf("timed legacy hash %s want %s", hash, want)
	}
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"tokens","request_id":"tokens","tokens_claude":1}`), 201, "")
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"tokens","request_id":"tokens","tokens_claude":2}`), 409, "IDEMPOTENCY_CONFLICT")

	expect(t, issueCall(f, "POST", "personal", "", timed), 200, `"replayed":true`)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"timed","request_id":"timed","estimate_hours":2}`), 409, "IDEMPOTENCY_CONFLICT")
}

func TestIssueTokensHTTP(t *testing.T) {
	f := issueSetup(t)
	const fields = `"tokens_claude":100,"tokens_codex":0,"tokens_agy":9007199254740991`
	w := issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"time",`+fields+`}`)
	expect(t, w, 201, "")
	want := map[string]any{"tokens_claude": float64(100), "tokens_codex": float64(0), "tokens_agy": float64(9007199254740991)}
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
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"tokens_claude":200,"tokens_codex":1,"tokens_agy":2}`), 200, `"version":2`)
	for k, v := range map[string]string{"tokens_claude": "200", "tokens_codex": "1", "tokens_agy": "2"} {
		var old, new string
		if err := f.db.QueryRow(`SELECT old_value,new_value FROM activity WHERE field=?`, k).Scan(&old, &new); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(want[k])
		if old != string(b) || new != v {
			t.Fatalf("activity %s: %s %s", k, old, new)
		}
	}
	w = issueCall(f, "PATCH", "personal", "/1", `{"version":2,"tokens_claude":null,"tokens_codex":null,"tokens_agy":null}`)
	expect(t, w, 200, `"version":3`)
	for k := range want {
		want[k] = nil
	}
	check(issueData(t, w))
	w = issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"unset"}`)
	expect(t, w, 201, "")
	check(issueData(t, w))
	w = issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"null","tokens_claude":null,"tokens_codex":null,"tokens_agy":null}`)
	expect(t, w, 201, "")
	check(issueData(t, w))
}

func TestIssueTokensValidation(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"stored"}`), 201, "")
	for _, field := range []string{"tokens_claude", "tokens_codex", "tokens_agy"} {
		for _, v := range []string{"-1", "1.5", `"100"`, "true", "9007199254740992"} {
			extra := fmt.Sprintf(`%q:%s`, field, v)
			expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"bad",`+extra+`}`), 400, "INVALID_ARGUMENT")
			expect(t, issueCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":%v,`, issueData(t, issueCall(f, "GET", "personal", "/1", ""))["version"])+extra+`}`), 400, "INVALID_ARGUMENT")
		}
		for _, v := range []string{"0", "9007199254740991"} {
			extra := fmt.Sprintf(`%q:%s`, field, v)
			expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"boundary",`+extra+`}`), 201, extra)
			expect(t, issueCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":%v,`, issueData(t, issueCall(f, "GET", "personal", "/1", ""))["version"])+extra+`}`), 200, extra)
		}
	}
}
