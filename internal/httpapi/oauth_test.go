package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/muchblack/lite-linear/internal/config"
	"github.com/muchblack/lite-linear/internal/httpapi"
	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
	"golang.org/x/crypto/bcrypt"
)

type oauthTransport func(*http.Request) (*http.Response, error)

func (f oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOAuthLookupDatabaseError(t *testing.T) {
	f := setup(t)
	w := f.request("POST", "/mcp", "{}", "", "Bearer unknown", "", "", nil)
	expect(t, w, 401, "UNAUTHENTICATED")
	if w.Header().Get("WWW-Authenticate") != `Bearer resource_metadata="`+origin+`/.well-known/oauth-protected-resource"` {
		t.Fatal("unknown token missing challenge")
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	w = f.request("POST", "/mcp", "{}", "", "Bearer unknown", "", "", nil)
	expect(t, w, 500, "INTERNAL_ERROR")
	if w.Header().Get("WWW-Authenticate") != "" || !strings.Contains(f.log.String(), "database is closed") {
		t.Fatalf("database failure must be logged without auth challenge: %s %s", w.Header(), f.log.String())
	}
}

func TestOAuthDuplicateClientParameters(t *testing.T) {
	f := oauthSetup(t, nil)
	cookie := f.login("secret").Result().Cookies()[0]
	for _, field := range []string{"client_id", "redirect_uri"} {
		for _, method := range []string{"GET", "POST", "POST-query"} {
			t.Run(method+"/"+field, func(t *testing.T) {
				p := oauthParams()
				p.Set("decision", "deny")
				path := "/authorize"
				verb := method
				if method == "POST-query" {
					verb = "POST"
					path += "?" + url.Values{field: {p.Get(field)}}.Encode()
				} else {
					p.Add(field, p.Get(field))
				}
				w := oauthRequest(f, verb, path, p, cookie, origin)
				if w.Code != 400 || w.Header().Get("Location") != "" {
					t.Fatalf("duplicate %s: %d %s", field, w.Code, w.Header().Get("Location"))
				}
			})
		}
	}
}

func TestOAuthDuplicateAuthorizeParameters(t *testing.T) {
	f := oauthSetup(t, nil)
	cookie := f.login("secret").Result().Cookies()[0]
	for _, field := range []string{"response_type", "code_challenge", "code_challenge_method", "resource", "state"} {
		for _, method := range []string{"GET", "POST", "POST-query"} {
			t.Run(method+"/"+field, func(t *testing.T) {
				p := oauthParams()
				p.Set("decision", "deny")
				path, verb := "/authorize", method
				if method == "POST-query" {
					verb = "POST"
					path += "?" + url.Values{field: {p.Get(field)}}.Encode()
				} else {
					p.Add(field, p.Get(field))
				}
				w := oauthRequest(f, verb, path, p, cookie, origin)
				u, err := url.Parse(w.Header().Get("Location"))
				if err != nil {
					t.Fatal(err)
				}
				if w.Code != 302 || u.Host != "chatgpt.com" || u.Query().Get("error") != "invalid_request" || u.Query().Get("iss") != origin {
					t.Fatalf("duplicate %s: %d %s", field, w.Code, w.Header().Get("Location"))
				}
			})
		}
	}
}

func TestOAuthDuplicateTokenParameters(t *testing.T) {
	f := oauthSetup(t, nil)
	for _, field := range []string{"grant_type", "code", "client_id", "redirect_uri", "code_verifier", "resource"} {
		for _, mode := range []string{"form", "query-and-form"} {
			t.Run(field+"/"+mode, func(t *testing.T) {
				p := oauthTokenParams("unknown")
				path := "/token"
				if mode == "query-and-form" {
					path += "?" + url.Values{field: {p.Get(field)}}.Encode()
				} else {
					p.Add(field, p.Get(field))
				}
				w := oauthRequest(f, "POST", path, p, nil, "")
				var body map[string]any
				err := json.Unmarshal(w.Body.Bytes(), &body)
				if w.Code != 400 || err != nil || !reflect.DeepEqual(body, map[string]any{"error": "invalid_request"}) {
					t.Fatalf("duplicate %s: %d %s", field, w.Code, w.Body.String())
				}
			})
		}
	}
}

const oauthClient = "https://chatgpt.com/oauth/client.json"
const oauthRedirect = "https://chatgpt.com/connector_platform_oauth_redirect"
const oauthVerifier = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"

func oauthParams() url.Values {
	digest := sha256.Sum256([]byte(oauthVerifier))
	return url.Values{"client_id": {oauthClient}, "redirect_uri": {oauthRedirect}, "response_type": {"code"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"}, "resource": {origin + "/mcp"}, "state": {"state & value"}}
}
func oauthSetup(t *testing.T, transport oauthTransport) *fixture {
	f := setup(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if transport == nil {
		transport = func(r *http.Request) (*http.Response, error) {
			return oauthDocument(200, fmt.Sprintf(`{"client_id":%q,"redirect_uris":[%q],"client_name":"<ChatGPT>"}`, r.URL.String(), oauthRedirect)), nil
		}
	}
	f.h = httpapi.New(f.db, httpapi.Options{Config: config.Config{PublicOrigin: origin, PasswordHash: string(hash), APITokens: []config.Token{{Name: "ci", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("api-secret")))}}}, Now: func() time.Time { return f.now }, OAuthHTTPClient: &http.Client{Transport: transport}})
	return f
}
func oauthDocument(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func oauthRequest(f *fixture, method, path string, params url.Values, cookie *http.Cookie, requestOrigin string) *httptest.ResponseRecorder {
	body := ""
	if method == "GET" {
		path += "?" + params.Encode()
	} else {
		body = params.Encode()
	}
	r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if requestOrigin != "" {
		r.Header.Set("Origin", requestOrigin)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func TestOAuthAuthorizeValidation(t *testing.T) {
	f := oauthSetup(t, nil)
	cookie := f.login("secret").Result().Cookies()[0]
	for _, client := range []string{"https://evil.test/oauth/client.json", "http://chatgpt.com/oauth/client.json", oauthClient + "?x=y", "https://chatgpt.com/wrong", "https://chatgpt.com:443/oauth/client.json", "https://x@chatgpt.com/oauth/client.json", oauthClient + "#x", "https://CHATGPT.com/oauth/client.json", "https://chatgpt.com/oauth/a/b/client.json", "https://chatgpt.com/oauth//client.json"} {
		for _, method := range []string{"GET", "POST"} {
			p := oauthParams()
			p.Set("client_id", client)
			w := oauthRequest(f, method, "/authorize", p, cookie, origin)
			if w.Code != 400 || w.Header().Get("Location") != "" {
				t.Fatalf("untrusted %s %s: %d %s", method, client, w.Code, w.Header().Get("Location"))
			}
		}
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		fail   bool
	}{
		{"non200", 404, `{}`, false}, {"redirect", 302, `{}`, false}, {"oversize", 200, strings.Repeat(" ", 65537), false}, {"json", 200, `{`, false}, {"array", 200, `[]`, false}, {"timeout", 200, `{}`, true},
		{"client mismatch", 200, `{"client_id":"other","redirect_uris":["` + oauthRedirect + `"]}`, false},
		{"redirect mismatch", 200, `{"client_id":"` + oauthClient + `","redirect_uris":["` + oauthRedirect + `/other"]}`, false},
		{"redirect type", 200, `{"client_id":"` + oauthClient + `","redirect_uris":"` + oauthRedirect + `"}`, false},
		{"redirect null element", 200, `{"client_id":"` + oauthClient + `","redirect_uris":[null,"` + oauthRedirect + `"]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := oauthSetup(t, func(r *http.Request) (*http.Response, error) {
				deadline, ok := r.Context().Deadline()
				if !ok || time.Until(deadline) > 5*time.Second {
					t.Error("missing bounded fetch deadline")
				}
				if tc.fail {
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				resp := oauthDocument(tc.status, tc.body)
				resp.Header.Set("Location", "https://evil.test")
				return resp, nil
			})
			cookie := f.login("secret").Result().Cookies()[0]
			for _, method := range []string{"GET", "POST"} {
				w := oauthRequest(f, method, "/authorize", oauthParams(), cookie, origin)
				if w.Code != 400 || w.Header().Get("Location") != "" {
					t.Fatalf("CIMD %s: %d %s", method, w.Code, w.Header().Get("Location"))
				}
			}
		})
	}
	for field, value := range map[string]string{"response_type": "token", "code_challenge": "short", "code_challenge_method": "plain", "resource": "https://evil.test/mcp"} {
		p := oauthParams()
		p.Set(field, value)
		w := oauthRequest(f, "GET", "/authorize", p, nil, "")
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if w.Code != 302 || u.Query().Get("error") == "" || u.Query().Get("iss") != origin || u.Query().Get("state") != p.Get("state") {
			t.Fatalf("invalid authorize: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	p := oauthParams()
	w := oauthRequest(f, "GET", "/authorize", p, nil, "")
	u, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != 302 || u.Path != "/login" || u.Query().Get("next") != "/authorize?"+p.Encode() {
		t.Fatalf("login next: %d %s", w.Code, w.Header().Get("Location"))
	}
	for _, client := range []string{oauthClient, "https://chatgpt.com/oauth/callback-id/client.json"} {
		p.Set("client_id", client)
		w = oauthRequest(f, "GET", "/authorize", p, cookie, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;ChatGPT&gt;") || !strings.Contains(w.Body.String(), "chatgpt.com") || !strings.Contains(w.Body.String(), "允許") || !strings.Contains(w.Body.String(), "拒絕") {
			t.Fatalf("consent: %d %s", w.Code, w.Body.String())
		}
		for k, v := range map[string]string{"Cache-Control": "no-store", "X-Frame-Options": "DENY", "Content-Security-Policy": "frame-ancestors 'none'"} {
			if w.Header().Get(k) != v {
				t.Fatalf("consent header %s", k)
			}
		}
	}
}

func TestOAuthDiscovery(t *testing.T) {
	f := setup(t)
	for path, want := range map[string]map[string]any{
		"/.well-known/oauth-protected-resource":   {"resource": origin + "/mcp", "authorization_servers": []any{origin}},
		"/.well-known/oauth-authorization-server": {"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "code_challenge_methods_supported": []any{"S256"}, "client_id_metadata_document_supported": true, "token_endpoint_auth_methods_supported": []any{"none"}, "grant_types_supported": []any{"authorization_code", "refresh_token"}, "response_types_supported": []any{"code"}, "authorization_response_iss_parameter_supported": true},
	} {
		w := f.request("GET", path, "", "", "", "", "", nil)
		var got map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("discovery %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	cookie := f.login("secret").Result().Cookies()[0]
	for _, tc := range []struct {
		token  string
		cookie *http.Cookie
	}{{"", nil}, {"Bearer unknown", nil}, {"", cookie}} {
		w := f.request("POST", "/mcp", "{}", "", tc.token, "", "", tc.cookie)
		expect(t, w, 401, "UNAUTHENTICATED")
		if got := w.Header().Get("WWW-Authenticate"); got != `Bearer resource_metadata="`+origin+`/.well-known/oauth-protected-resource"` {
			t.Fatalf("challenge: %q", got)
		}
	}
}

func oauthCode(t *testing.T, f *fixture, p url.Values) string {
	t.Helper()
	cookie := f.login("secret").Result().Cookies()[0]
	p = p.Clone()
	p.Set("decision", "allow")
	w := oauthRequest(f, "POST", "/authorize", p, cookie, origin)
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := u.Query().Get("code")
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if w.Code != 302 || err != nil || len(raw) < 32 || u.Query().Get("state") != p.Get("state") || u.Query().Get("iss") != origin {
		t.Fatalf("allow: %d %s", w.Code, w.Header().Get("Location"))
	}
	return code
}

func TestOAuthConsentDecision(t *testing.T) {
	f := oauthSetup(t, nil)
	p := oauthParams()
	p.Set("decision", "allow")
	cookie := f.login("secret").Result().Cookies()[0]
	for _, o := range []string{"", "https://evil.test"} {
		w := oauthRequest(f, "POST", "/authorize", p, cookie, o)
		expect(t, w, 403, "ORIGIN_REJECTED")
	}
	w := oauthRequest(f, "POST", "/authorize", p, nil, origin)
	expect(t, w, 401, "UNAUTHENTICATED")
	r := httptest.NewRequest("POST", origin+"/authorize", strings.NewReader(p.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	r.Header.Set("Authorization", "Bearer api-secret")
	w = httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	expect(t, w, 401, "UNAUTHENTICATED")
	p.Set("decision", "deny")
	w = oauthRequest(f, "POST", "/authorize", p, cookie, origin)
	u, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != 302 || u.Query().Get("error") != "access_denied" || u.Query().Get("iss") != origin || u.Query().Get("state") != p.Get("state") {
		t.Fatalf("deny: %d %s", w.Code, w.Header().Get("Location"))
	}
	code := oauthCode(t, f, oauthParams())
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(code)))
	var id, name, resource, redirect, challenge, expires, created string
	var used any
	err := f.db.QueryRow(`SELECT client_id,client_name,resource,redirect_uri,code_challenge,expires_at,created_at,used_at FROM oauth_codes WHERE hash=?`, digest).Scan(&id, &name, &resource, &redirect, &challenge, &expires, &created, &used)
	if err != nil || id != oauthClient || name != "<ChatGPT>" || resource != origin+"/mcp" || redirect != oauthRedirect || challenge != p.Get("code_challenge") || expires != f.now.Add(10*time.Minute).Format("2006-01-02 15:04:05") || used != nil {
		t.Fatalf("stored code: %s %s %s %s %s %s %v %v", id, name, resource, redirect, challenge, expires, used, err)
	}
}

func oauthTokenParams(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {oauthClient}, "redirect_uri": {oauthRedirect}, "resource": {origin + "/mcp"}, "code_verifier": {oauthVerifier}}
}

type oauthPair struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Type    string `json:"token_type"`
	Expires int    `json:"expires_in"`
}

func oauthPairResponse(t *testing.T, w *httptest.ResponseRecorder) oauthPair {
	t.Helper()
	var pair oauthPair
	if err := json.Unmarshal(w.Body.Bytes(), &pair); err != nil || w.Code != 200 {
		t.Fatalf("token pair: %d %s", w.Code, w.Body.String())
	}
	for _, token := range []string{pair.Access, pair.Refresh} {
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) < 32 {
			t.Fatalf("missing or invalid token in response: %s", w.Body.String())
		}
	}
	if pair.Type != "Bearer" || pair.Expires != 3600 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("token response: %s %v", w.Body.String(), w.Header())
	}
	return pair
}

func oauthIssuePair(t *testing.T, f *fixture) oauthPair {
	t.Helper()
	return oauthPairResponse(t, oauthRequest(f, "POST", "/token", oauthTokenParams(oauthCode(t, f, oauthParams())), nil, ""))
}

func refreshParams(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {oauthClient}}
}

func TestOAuthRefreshIssue(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	var expires, grant string
	if err := f.db.QueryRow(`SELECT expires_at,grant_id FROM oauth_refresh_tokens WHERE hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(pair.Refresh)))).Scan(&expires, &grant); err != nil || expires != f.now.Add(30*24*time.Hour).Format("2006-01-02 15:04:05") || grant == "" {
		t.Fatalf("refresh storage: %s %s %v", expires, grant, err)
	}
	expect(t, f.request("GET", "/mcp", "", "", "Bearer "+pair.Refresh, "", "", nil), 401, "UNAUTHENTICATED")
}

func oauthMCPStatus(f *fixture, token string) int {
	r := httptest.NewRequest("POST", origin+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w.Code
}

func TestOAuthGrantRevocation(t *testing.T) {
	f := oauthSetup(t, nil)
	f.now = time.Now() // RevokeOAuthGrant uses the real clock; a fixed date would expire the grant.
	a, b := oauthIssuePair(t, f), oauthIssuePair(t, f)
	var id int64
	if err := f.db.QueryRow(`SELECT g.id FROM oauth_grants g JOIN oauth_tokens a ON a.grant_id=g.grant_id WHERE a.hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(a.Access)))).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := service.New(f.db, nil).RevokeOAuthGrant(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if got := oauthMCPStatus(f, a.Access); got != 401 {
		t.Fatalf("revoked access=%d", got)
	}
	oauthRefreshError(t, f, refreshParams(a.Refresh), "invalid_grant")
	for _, token := range []string{b.Access, "api-secret"} {
		if got := oauthMCPStatus(f, token); got != 200 {
			t.Fatalf("unrelated access=%d", got)
		}
	}
	_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(b.Refresh), nil, ""))
}

func TestOAuthGrantIDNotReused(t *testing.T) {
	f := oauthSetup(t, nil)
	f.now = time.Now() // RevokeOAuthGrant uses the real clock; a fixed date would expire the grant.
	_ = oauthIssuePair(t, f)
	_ = oauthIssuePair(t, f)
	var revokedID int64
	if err := f.db.QueryRow(`SELECT MAX(id) FROM oauth_grants`).Scan(&revokedID); err != nil {
		t.Fatal(err)
	}
	if err := service.New(f.db, nil).RevokeOAuthGrant(context.Background(), revokedID); err != nil {
		t.Fatal(err)
	}
	pair := oauthIssuePair(t, f)
	var newID int64
	if err := f.db.QueryRow(`SELECT g.id FROM oauth_grants g JOIN oauth_tokens a ON a.grant_id=g.grant_id WHERE a.hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(pair.Access)))).Scan(&newID); err != nil {
		t.Fatal(err)
	}
	if newID <= revokedID {
		t.Fatalf("new grant id %d must exceed revoked id %d", newID, revokedID)
	}
}

func TestOAuthGrantLastUsed(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	read := func() string {
		t.Helper()
		var used string
		if err := f.db.QueryRow(`SELECT last_used_at FROM oauth_grants`).Scan(&used); err != nil {
			t.Fatal(err)
		}
		return used
	}
	if got := oauthMCPStatus(f, pair.Access); got != 200 {
		t.Fatalf("MCP=%d", got)
	}
	first := read()
	if first != f.now.UTC().Format("2006-01-02 15:04:05") {
		t.Fatalf("first use=%s", first)
	}
	if _, err := f.db.Exec(`CREATE TRIGGER fail_touch BEFORE UPDATE ON oauth_grants BEGIN SELECT RAISE(ABORT,'injected touch failure'); END`); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(59 * time.Second)
	if got := oauthMCPStatus(f, pair.Access); got != 200 || read() != first {
		t.Fatalf("throttle=%d", got)
	}
	f.now = f.now.Add(time.Second)
	if got := oauthMCPStatus(f, pair.Access); got != 500 {
		t.Fatalf("update DB error=%d", got)
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_touch`); err != nil {
		t.Fatal(err)
	}
	if got := oauthMCPStatus(f, pair.Access); got != 200 || read() != f.now.UTC().Format("2006-01-02 15:04:05") {
		t.Fatalf("60 second update=%d", got)
	}
}

func TestOAuthGrantCreation(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	check := func() {
		t.Helper()
		var count int
		if err := f.db.QueryRow(`SELECT count(*) FROM oauth_grants g JOIN oauth_tokens a ON a.grant_id=g.grant_id WHERE a.hash=? AND g.client_id=? AND g.client_name=? AND g.created_at=? AND g.last_used_at IS NULL`, fmt.Sprintf("%x", sha256.Sum256([]byte(pair.Access))), oauthClient, "<ChatGPT>", f.now.Format("2006-01-02 15:04:05")).Scan(&count); err != nil || count != 1 {
			t.Fatalf("grant creation: %d %v", count, err)
		}
		if err := f.db.QueryRow(`SELECT count(*) FROM oauth_grants`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("grants=%d %v", count, err)
		}
	}
	check()
	_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(pair.Refresh), nil, ""))
	check()
}

func TestOAuthRefreshRotation(t *testing.T) {
	f := oauthSetup(t, nil)
	old := oauthIssuePair(t, f)
	f.now = f.now.Add(time.Minute)
	pair := oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(old.Refresh), nil, ""))
	if pair.Access == old.Access || pair.Refresh == old.Refresh {
		t.Fatal("rotation reused a token")
	}
	for _, token := range []string{old.Access, pair.Access, "api-secret"} {
		w := f.request("GET", "/mcp", "", "", "Bearer "+token, "", "", nil)
		if w.Code != 405 {
			t.Fatalf("access token rejected: %d %s", w.Code, w.Body.String())
		}
	}
	expect(t, f.request("GET", "/api/me", "", "", "Bearer api-secret", "", "", nil), 200, `{"data":{"actor":"mcp:ci"}}`)
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM oauth_tokens a JOIN oauth_refresh_tokens r ON a.grant_id=r.grant_id WHERE a.hash=? AND r.hash=? AND a.client_id=r.client_id AND a.client_name=r.client_name AND a.resource=r.resource AND a.expires_at=? AND r.expires_at=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(pair.Access))), fmt.Sprintf("%x", sha256.Sum256([]byte(pair.Refresh))), f.now.Add(time.Hour).Format("2006-01-02 15:04:05"), f.now.Add(30*24*time.Hour).Format("2006-01-02 15:04:05")).Scan(&count); err != nil || count != 1 {
		t.Fatalf("rotated binding/lifetime: %d %v", count, err)
	}
}

func oauthRefreshError(t *testing.T, f *fixture, p url.Values, want string) {
	t.Helper()
	w := oauthRequest(f, "POST", "/token", p, nil, "")
	if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"error":"`+want+`"}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("refresh error: %d %s", w.Code, w.Body.String())
	}
}

func TestOAuthRefreshReplay(t *testing.T) {
	for _, mode := range []string{"normal", "wrong-binding", "expired-used"} {
		t.Run(mode, func(t *testing.T) {
			f := oauthSetup(t, nil)
			old := oauthIssuePair(t, f)
			pair := oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(old.Refresh), nil, ""))
			other := oauthIssuePair(t, f)
			p := refreshParams(old.Refresh)
			if mode == "wrong-binding" {
				p.Set("client_id", "wrong")
				p.Set("resource", "wrong")
			}
			if mode == "expired-used" {
				if _, err := f.db.Exec(`UPDATE oauth_refresh_tokens SET expires_at='2000-01-01 00:00:00' WHERE hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(old.Refresh)))); err != nil {
					t.Fatal(err)
				}
			}
			oauthRefreshError(t, f, p, "invalid_grant")
			var grants int
			if err := f.db.QueryRow(`SELECT count(*) FROM oauth_grants`).Scan(&grants); err != nil || grants != 1 {
				t.Fatalf("replay left grant: %d %v", grants, err)
			}
			for _, token := range []string{old.Access, pair.Access} {
				expect(t, f.request("GET", "/mcp", "", "", "Bearer "+token, "", "", nil), 401, "UNAUTHENTICATED")
			}
			oauthRefreshError(t, f, refreshParams(pair.Refresh), "invalid_grant")
			w := f.request("GET", "/mcp", "", "", "Bearer "+other.Access, "", "", nil)
			if w.Code != 405 {
				t.Fatalf("other grant revoked: %d", w.Code)
			}
			_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(other.Refresh), nil, ""))
			var count int
			if err := f.db.QueryRow(`SELECT count(*) FROM oauth_refresh_tokens WHERE hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(old.Refresh)))).Scan(&count); err != nil || count != 0 {
				t.Fatalf("replay not deleted: %d %v", count, err)
			}
		})
	}
}

func TestOAuthRefreshValidation(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	for _, field := range []string{"refresh_token", "client_id"} {
		for _, empty := range []bool{false, true} {
			p := refreshParams(pair.Refresh)
			if empty {
				p.Set(field, "")
			} else {
				p.Del(field)
			}
			oauthRefreshError(t, f, p, "invalid_request")
		}
	}
	for _, field := range []string{"grant_type", "refresh_token", "client_id", "resource"} {
		for _, query := range []bool{false, true} {
			p := refreshParams(pair.Refresh)
			p.Set("resource", origin+"/mcp")
			path := "/token"
			if query {
				path += "?" + url.Values{field: {p.Get(field)}}.Encode()
			} else {
				p.Add(field, p.Get(field))
			}
			w := oauthRequest(f, "POST", path, p, nil, "")
			if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"error":"invalid_request"}` {
				t.Fatalf("duplicate %s: %d %s", field, w.Code, w.Body.String())
			}
		}
	}
	for _, token := range []string{"unknown", pair.Access, oauthCode(t, f, oauthParams())} {
		oauthRefreshError(t, f, refreshParams(token), "invalid_grant")
	}
	for _, tc := range []struct{ field, value string }{{"client_id", "wrong"}, {"resource", "wrong"}, {"resource", ""}} {
		p := refreshParams(pair.Refresh)
		p.Set(tc.field, tc.value)
		oauthRefreshError(t, f, p, "invalid_grant")
		p = refreshParams(pair.Refresh)
		p.Set("resource", origin+"/mcp")
		// Code-grant parameters have no meaning on refresh.
		p.Set("code", "ignored")
		p.Set("redirect_uri", "ignored")
		p.Set("code_verifier", "ignored")
		pair = oauthPairResponse(t, oauthRequest(f, "POST", "/token", p, nil, ""))
	}
	_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(pair.Refresh), nil, ""))
}

func TestOAuthRefreshExpiry(t *testing.T) {
	for _, offset := range []time.Duration{-time.Second, 0, time.Second} {
		t.Run(offset.String(), func(t *testing.T) {
			f := oauthSetup(t, nil)
			pair := oauthIssuePair(t, f)
			f.now = f.now.Add(30*24*time.Hour + offset)
			if offset < 0 {
				_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(pair.Refresh), nil, ""))
			} else {
				oauthRefreshError(t, f, refreshParams(pair.Refresh), "invalid_grant")
				var used any
				if err := f.db.QueryRow(`SELECT used_at FROM oauth_refresh_tokens WHERE hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(pair.Refresh)))).Scan(&used); err != nil || used != nil {
					t.Fatalf("expired token changed: %v %v", used, err)
				}
			}
		})
	}
}

func TestOAuthRefreshConcurrent(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	p := refreshParams(pair.Refresh)
	var wg sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); responses <- oauthRequest(f, "POST", "/token", p, nil, "") }()
	}
	wg.Wait()
	close(responses)
	counts := map[int]int{}
	for w := range responses {
		counts[w.Code]++
		if w.Code == 200 {
			rotated := oauthPairResponse(t, w)
			expect(t, f.request("GET", "/mcp", "", "", "Bearer "+rotated.Access, "", "", nil), 401, "UNAUTHENTICATED")
			oauthRefreshError(t, f, refreshParams(rotated.Refresh), "invalid_grant")
		} else if strings.TrimSpace(w.Body.String()) != `{"error":"invalid_grant"}` {
			t.Fatalf("concurrent error: %d %s", w.Code, w.Body.String())
		}
	}
	if counts[200] != 1 || counts[400] != 1 {
		t.Fatalf("concurrent outcomes: %v", counts)
	}
	expect(t, f.request("GET", "/mcp", "", "", "Bearer "+pair.Access, "", "", nil), 401, "UNAUTHENTICATED")
}

func TestOAuthRefreshRestart(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	var seq int
	var name, path string
	if err := f.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f.db = db
	f.h = httpapi.New(db, httpapi.Options{Config: config.Config{PublicOrigin: origin}, Now: func() time.Time { return f.now }})
	_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(pair.Refresh), nil, ""))
}

func TestOAuthRefreshLegacyAccess(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0007" {
			continue
		}
		data, err := fs.ReadFile(store.Migrations, "migrations/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: data}
	}
	if err := store.Migrate(context.Background(), db, old); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, now: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
	if _, err := db.Exec(`INSERT INTO oauth_tokens(hash,client_id,client_name,resource,expires_at) VALUES (?,?,?,?,?)`, fmt.Sprintf("%x", sha256.Sum256([]byte("legacy-secret"))), oauthClient, "name", origin+"/mcp", f.now.Add(time.Hour).Format("2006-01-02 15:04:05")); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	f.h = httpapi.New(db, httpapi.Options{Config: config.Config{PublicOrigin: origin}, Now: func() time.Time { return f.now }})
	if w := f.request("GET", "/mcp", "", "", "Bearer legacy-secret", "", "", nil); w.Code != 405 {
		t.Fatalf("legacy token rejected: %d %s", w.Code, w.Body.String())
	}
	f.now = f.now.Add(time.Hour + time.Second)
	expect(t, f.request("GET", "/mcp", "", "", "Bearer legacy-secret", "", "", nil), 401, "UNAUTHENTICATED")
}

func TestOAuthRefreshAtomicity(t *testing.T) {
	f := oauthSetup(t, nil)
	pair := oauthIssuePair(t, f)
	if _, err := f.db.Exec(`CREATE TRIGGER fail_refresh BEFORE INSERT ON oauth_refresh_tokens BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	w := oauthRequest(f, "POST", "/token", refreshParams(pair.Refresh), nil, "")
	if w.Code != 500 || strings.TrimSpace(w.Body.String()) != `{"error":"server_error"}` {
		t.Fatalf("DB error: %d %s", w.Code, w.Body.String())
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM oauth_tokens`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("partial access token: %d %v", count, err)
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_refresh`); err != nil {
		t.Fatal(err)
	}
	_ = oauthPairResponse(t, oauthRequest(f, "POST", "/token", refreshParams(pair.Refresh), nil, ""))
}
func oauthToken(t *testing.T, f *fixture) string {
	t.Helper()
	code := oauthCode(t, f, oauthParams())
	w := oauthRequest(f, "POST", "/token", oauthTokenParams(code), nil, "")
	var body struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	err := json.Unmarshal(w.Body.Bytes(), &body)
	raw, decodeErr := base64.RawURLEncoding.DecodeString(body.AccessToken)
	if w.Code != 200 || err != nil || decodeErr != nil || len(raw) < 32 || body.TokenType != "Bearer" || body.ExpiresIn != 3600 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	return body.AccessToken
}

func TestOAuthTokenExchange(t *testing.T) {
	f := oauthSetup(t, nil)
	checkError := func(p url.Values, want string) {
		t.Helper()
		w := oauthRequest(f, "POST", "/token", p, nil, "")
		var got map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != 400 || got["error"] != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("token error: %d %s", w.Code, w.Body.String())
		}
	}
	checkError(url.Values{"grant_type": {"unknown"}}, "unsupported_grant_type")
	for _, field := range []string{"code", "client_id", "redirect_uri", "code_verifier"} {
		p := oauthTokenParams("unknown")
		p.Del(field)
		checkError(p, "invalid_request")
	}
	for _, tc := range []struct{ field, value string }{
		{"code", "unknown"}, {"code_verifier", strings.Repeat("z", 43)}, {"code_verifier", "short"}, {"code_verifier", strings.Repeat("!", 43)}, {"code_verifier", strings.Repeat("a", 129)},
		{"resource", origin + "/other"}, {"resource", ""}, {"redirect_uri", oauthRedirect + "/other"}, {"client_id", "https://chatgpt.com/oauth/other/client.json"},
	} {
		t.Run(tc.field+tc.value, func(t *testing.T) {
			p := oauthTokenParams(oauthCode(t, f, oauthParams()))
			p.Set(tc.field, tc.value)
			checkError(p, "invalid_grant")
		})
	}
	p := oauthTokenParams(oauthCode(t, f, oauthParams()))
	f.now = f.now.Add(10*time.Minute + time.Second)
	checkError(p, "invalid_grant")
	code := oauthCode(t, f, oauthParams())
	p = oauthTokenParams(code)
	w := oauthRequest(f, "POST", "/token", p, nil, "")
	if w.Code != 200 {
		t.Fatalf("exchange: %d %s", w.Code, w.Body.String())
	}
	checkError(p, "invalid_grant")
	var data map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &data)
	token := data["access_token"].(string)
	refresh := data["refresh_token"].(string)
	for _, table := range []string{"oauth_codes", "oauth_tokens", "oauth_refresh_tokens"} {
		rows, err := f.db.Query("SELECT * FROM " + table)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err = rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			for _, value := range values {
				if s, ok := value.(string); ok && (strings.Contains(s, code) || strings.Contains(s, token) || strings.Contains(s, refresh)) {
					t.Fatalf("plaintext secret in %s", table)
				}
			}
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	// Token endpoint ignores cookies and browser Origin; it is a public server-to-server exchange.
	cookie := f.login("secret").Result().Cookies()[0]
	p = oauthTokenParams(oauthCode(t, f, oauthParams()))
	w = oauthRequest(f, "POST", "/token", p, cookie, "https://elsewhere.test")
	if w.Code != 200 {
		t.Fatalf("token origin: %d %s", w.Code, w.Body.String())
	}
	_ = oauthToken(t, f)
	p = oauthTokenParams(oauthCode(t, f, oauthParams()))
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); statuses <- oauthRequest(f, "POST", "/token", p, nil, "").Code }()
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for status := range statuses {
		counts[status]++
	}
	if counts[200] != 1 || counts[400] != 1 {
		t.Fatalf("concurrent code exchange: %v", counts)
	}
}

func TestOAuthMCPFlow(t *testing.T) {
	f := oauthSetup(t, nil)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"work","name":"Work"}`)
	restMCP(t, f, "POST", "/api/workspaces/work/projects", `{"key":"ABC","name":"ABC"}`)
	restMCP(t, f, "POST", "/api/workspaces/work/issues", `{"project_key":"ABC","title":"OAuth"}`)
	cookie := f.login("secret").Result().Cookies()[0]
	w := oauthRequest(f, "GET", "/authorize", oauthParams(), cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;ChatGPT&gt;") {
		t.Fatalf("consent: %d %s", w.Code, w.Body.String())
	}
	token := oauthToken(t, f)
	expect(t, f.request("GET", "/api/workspaces", "", "", "Bearer "+token, "", "", nil), 401, "UNAUTHENTICATED")
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "oauth-test", Version: "1"}, nil)
	transport := oauthTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Host = "ll.example.com"
		r.Header.Set("Authorization", "Bearer "+token)
		return http.DefaultTransport.RoundTrip(r)
	})
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: transport}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	projects := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")
	if len(projects["data"].([]any)) != 1 {
		t.Fatal(projects)
	}
	comment := callMCP(t, session, "save_comment", `{"workspace_key":"work","issue_id":"ABC-1","body":"OAuth comment"}`, "")["data"].(map[string]any)
	if comment["author"] != "mcp:oauth:<ChatGPT>" {
		t.Fatal(comment)
	}
	activity := restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1/activity", "")["data"].([]any)
	found := false
	for _, row := range activity {
		if row.(map[string]any)["actor"] == "mcp:oauth:<ChatGPT>" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing OAuth activity: %v", activity)
	}
	f.now = f.now.Add(time.Hour + time.Second)
	w = f.request("POST", "/mcp", "{}", "", "Bearer "+token, "", "", nil)
	expect(t, w, 401, "UNAUTHENTICATED")
	if w.Header().Get("WWW-Authenticate") != `Bearer resource_metadata="`+origin+`/.well-known/oauth-protected-resource"` {
		t.Fatal("expired token missing challenge")
	}
}

func TestOAuthConsentCannotPreselectDecision(t *testing.T) {
	f := oauthSetup(t, nil)
	cookie := f.login("secret").Result().Cookies()[0]
	p := oauthParams()
	p.Set("decision", "allow")
	p.Set("unexpected", "value")
	w := oauthRequest(f, "GET", "/authorize", p, cookie, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `type="hidden" name="decision"`) || strings.Contains(w.Body.String(), `name="unexpected"`) {
		t.Fatalf("consent reflects an attacker-selected decision: %d %s", w.Code, w.Body.String())
	}
}

func TestOAuthClientNames(t *testing.T) {
	for _, tc := range []struct{ input, want string }{{" \n\t ", "chatgpt.com"}, {"  Chat\nGPT\x00  ", "ChatGPT"}, {strings.Repeat("名", 65), strings.Repeat("名", 64)}} {
		t.Run(tc.want, func(t *testing.T) {
			f := oauthSetup(t, func(r *http.Request) (*http.Response, error) {
				doc, _ := json.Marshal(map[string]any{"client_id": oauthClient, "redirect_uris": []string{oauthRedirect}, "client_name": tc.input})
				return oauthDocument(200, string(doc)), nil
			})
			token := oauthToken(t, f)
			var name string
			if err := f.db.QueryRow(`SELECT client_name FROM oauth_tokens WHERE hash=?`, fmt.Sprintf("%x", sha256.Sum256([]byte(token)))).Scan(&name); err != nil || name != tc.want {
				t.Fatalf("client name %q: %v", name, err)
			}
			w := f.request("GET", "/mcp", "", "", "Bearer "+token, "", "", nil)
			if w.Code != 405 {
				t.Fatalf("valid token: %d %s", w.Code, w.Body.String())
			}
			if _, err := f.db.Exec(`UPDATE oauth_tokens SET resource=?`, origin+"/other"); err != nil {
				t.Fatal(err)
			}
			expect(t, f.request("POST", "/mcp", "{}", "", "Bearer "+token, "", "", nil), 401, "UNAUTHENTICATED")
		})
	}
}
