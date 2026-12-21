package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var clientPath = regexp.MustCompile(`^/oauth/([^/]+/)?client\.json$`)
var challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)
var verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

func oauthSecret() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:]), err
}
func oauthHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func repeatedParameter(params url.Values, names ...string) bool {
	for _, name := range names {
		if len(params[name]) > 1 {
			return true
		}
	}
	return false
}

type clientMetadata struct {
	ClientID     string `json:"client_id"`
	RedirectURIs []any  `json:"redirect_uris"`
	ClientName   string `json:"client_name"`
}

func (s *server) validateClient(r *http.Request, p url.Values) (clientMetadata, error) {
	id := p.Get("client_id")
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host != "chatgpt.com" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(id, "#") || u.RawPath != "" || !clientPath.MatchString(u.Path) {
		return clientMetadata{}, errors.New("invalid client_id")
	}
	request, err := http.NewRequestWithContext(r.Context(), "GET", id, nil)
	if err != nil {
		return clientMetadata{}, err
	}
	resp, err := s.oauthClient.Do(request)
	if err != nil {
		return clientMetadata{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return clientMetadata{}, errors.New("metadata status")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(body) > 65536 {
		return clientMetadata{}, errors.New("metadata size")
	}
	var doc clientMetadata
	if json.Unmarshal(body, &doc) != nil || doc.ClientID != id {
		return clientMetadata{}, errors.New("metadata document")
	}
	redirect := p.Get("redirect_uri")
	target, err := url.Parse(redirect)
	if err != nil || target.Scheme == "" || target.Host == "" || target.Fragment != "" {
		return clientMetadata{}, errors.New("invalid redirect_uri")
	}
	found := false
	for _, value := range doc.RedirectURIs {
		allowed, ok := value.(string)
		if !ok {
			return clientMetadata{}, errors.New("invalid redirect_uris")
		}
		if redirect == allowed {
			found = true
		}
	}
	if !found {
		return clientMetadata{}, errors.New("unregistered redirect_uri")
	}
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, doc.ClientName))
	runes := []rune(name)
	if len(runes) > 64 {
		name = string(runes[:64])
	}
	if name == "" {
		name = u.Hostname()
	}
	doc.ClientName = name
	return doc, nil
}

func (s *server) authorizationRedirect(w http.ResponseWriter, r *http.Request, p url.Values, key, value string) {
	target, _ := url.Parse(p.Get("redirect_uri"))
	q := target.Query()
	q.Set(key, value)
	q.Set("iss", s.config.PublicOrigin)
	if state := p.Get("state"); state != "" {
		q.Set("state", state)
	}
	target.RawQuery = q.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

var consentTemplate = template.Must(template.New("consent").Parse(`<!doctype html><html lang="zh-Hant"><meta charset="utf-8"><title>授權存取</title><h1>授權 {{.Name}}</h1><p>允許此應用程式存取 lite-linear？回傳網域：{{.Host}}</p><form method="post" action="/authorize">{{range $key,$values := .Params}}{{range $values}}<input type="hidden" name="{{$key}}" value="{{.}}">{{end}}{{end}}<button name="decision" value="allow">允許</button><button name="decision" value="deny">拒絕</button></form></html>`))

func (s *server) authorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := r.URL.Query()
	params := p
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if r.ParseForm() != nil {
			http.Error(w, "無效的授權請求", 400)
			return
		}
		p = r.PostForm
		params = r.Form
	}
	if repeatedParameter(params, "client_id", "redirect_uri") {
		http.Error(w, "無效的用戶端或回傳網址", 400)
		return
	}
	doc, err := s.validateClient(r, p)
	if err != nil {
		http.Error(w, "無效的用戶端或回傳網址", 400)
		return
	}
	invalid := ""
	if repeatedParameter(params, "response_type", "code_challenge", "code_challenge_method", "resource", "state") {
		invalid = "invalid_request"
	} else if p.Get("response_type") != "code" {
		invalid = "unsupported_response_type"
	} else if !challengePattern.MatchString(p.Get("code_challenge")) || p.Get("code_challenge_method") != "S256" || p.Get("resource") != s.config.PublicOrigin+"/mcp" {
		invalid = "invalid_request"
	}
	if invalid != "" {
		s.authorizationRedirect(w, r, p, "error", invalid)
		return
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil || !s.sessions.Valid(cookie.Value, s.now()) {
		if r.Method == "POST" {
			failure(w, 401, "UNAUTHENTICATED")
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), 302)
		return
	}
	if r.Method == "POST" {
		switch p.Get("decision") {
		case "deny":
			s.authorizationRedirect(w, r, p, "error", "access_denied")
		case "allow":
			code, err := oauthSecret()
			if err != nil {
				failure(w, 500, "INTERNAL_ERROR")
				return
			}
			now := s.now().UTC()
			_, err = s.db.ExecContext(r.Context(), `INSERT INTO oauth_codes(hash,client_id,client_name,resource,redirect_uri,code_challenge,expires_at,created_at) VALUES (?,?,?,?,?,?,?,?)`, oauthHash(code), doc.ClientID, doc.ClientName, p.Get("resource"), p.Get("redirect_uri"), p.Get("code_challenge"), now.Add(10*time.Minute).Format(service.OAuthTime), now.Format(service.OAuthTime))
			if err != nil {
				failure(w, 500, "INTERNAL_ERROR")
				return
			}
			s.authorizationRedirect(w, r, p, "code", code)
		default:
			http.Error(w, "無效的授權決定", 400)
		}
		return
	}
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	target, _ := url.Parse(p.Get("redirect_uri"))
	fields := make(url.Values)
	for _, key := range []string{"client_id", "redirect_uri", "response_type", "resource", "code_challenge", "code_challenge_method", "state"} {
		fields.Set(key, p.Get(key))
	}
	_ = consentTemplate.Execute(w, struct {
		Name, Host string
		Params     url.Values
	}{doc.ClientName, target.Hostname(), fields})
}

func (s *server) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	oauthError := func(code string) { jsonResponse(w, 400, map[string]string{"error": code}) }
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if r.ParseForm() != nil {
		oauthError("invalid_request")
		return
	}
	p := r.PostForm
	if repeatedParameter(r.Form, "grant_type", "code", "client_id", "redirect_uri", "code_verifier", "resource", "refresh_token") {
		oauthError("invalid_request")
		return
	}
	var required []string
	var exchange func(*http.Request, url.Values, string, string) error
	invalidGrant := false
	switch p.Get("grant_type") {
	case "authorization_code":
		required = []string{"code", "client_id", "redirect_uri", "code_verifier"}
		exchange = s.exchangeOAuthCode
		invalidGrant = !verifierPattern.MatchString(p.Get("code_verifier")) || p.Get("resource") != s.config.PublicOrigin+"/mcp"
	case "refresh_token":
		required = []string{"refresh_token", "client_id"}
		exchange = s.refreshOAuthTokens
	default:
		oauthError("unsupported_grant_type")
		return
	}
	for _, key := range required {
		if p.Get(key) == "" {
			oauthError("invalid_request")
			return
		}
	}
	if invalidGrant {
		oauthError("invalid_grant")
		return
	}
	token, err := oauthSecret()
	if err != nil {
		jsonResponse(w, 500, map[string]string{"error": "server_error"})
		return
	}
	refresh, err := oauthSecret()
	if err != nil {
		jsonResponse(w, 500, map[string]string{"error": "server_error"})
		return
	}
	err = exchange(r, p, token, refresh)
	if errors.Is(err, sql.ErrNoRows) {
		oauthError("invalid_grant")
		return
	}
	if err != nil {
		jsonResponse(w, 500, map[string]string{"error": "server_error"})
		return
	}
	jsonResponse(w, 200, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600, "refresh_token": refresh})
}

func (s *server) exchangeOAuthCode(r *http.Request, p url.Values, token, refresh string) error {
	digest := sha256.Sum256([]byte(p.Get("code_verifier")))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	now := s.now().UTC()
	return store.WithTx(r.Context(), s.db, func(conn *sql.Conn) error {
		var clientID, clientName, resource string
		err := conn.QueryRowContext(r.Context(), `UPDATE oauth_codes SET used_at=? WHERE hash=? AND used_at IS NULL AND expires_at>? AND client_id=? AND redirect_uri=? AND resource=? AND code_challenge=? RETURNING client_id,client_name,resource`, now.Format(service.OAuthTime), oauthHash(p.Get("code")), now.Format(service.OAuthTime), p.Get("client_id"), p.Get("redirect_uri"), p.Get("resource"), challenge).Scan(&clientID, &clientName, &resource)
		if err != nil {
			return err
		}
		grantID := oauthHash(p.Get("code"))
		if _, err := conn.ExecContext(r.Context(), `INSERT INTO oauth_grants(grant_id,client_id,client_name,created_at) VALUES (?,?,?,?)`, grantID, clientID, clientName, now.Format(service.OAuthTime)); err != nil {
			return err
		}
		return issueOAuthTokens(r, conn, grantID, clientID, clientName, resource, token, refresh, now)
	})
}

func (s *server) refreshOAuthTokens(r *http.Request, p url.Values, token, refresh string) error {
	now := s.now().UTC()
	replayed := false
	err := store.WithTx(r.Context(), s.db, func(conn *sql.Conn) error {
		var grantID, clientID, clientName, resource, expires string
		var used sql.NullString
		err := conn.QueryRowContext(r.Context(), `SELECT grant_id,client_id,client_name,resource,expires_at,used_at FROM oauth_refresh_tokens WHERE hash=?`, oauthHash(p.Get("refresh_token"))).Scan(&grantID, &clientID, &clientName, &resource, &expires, &used)
		if err != nil {
			return err
		}
		revoke := func() error {
			replayed = true
			return service.RevokeOAuthGrantChain(r.Context(), conn, grantID)
		}
		if used.Valid {
			return revoke()
		}
		if expires <= now.Format(service.OAuthTime) || clientID != p.Get("client_id") || (p.Has("resource") && p.Get("resource") != resource) {
			return sql.ErrNoRows
		}
		var hash string
		if err := conn.QueryRowContext(r.Context(), `UPDATE oauth_refresh_tokens SET used_at=? WHERE hash=? AND used_at IS NULL RETURNING hash`, now.Format(service.OAuthTime), oauthHash(p.Get("refresh_token"))).Scan(&hash); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return revoke()
			}
			return err
		}
		return issueOAuthTokens(r, conn, grantID, clientID, clientName, resource, token, refresh, now)
	})
	// Return the protocol error only after committing the revocation.
	if err == nil && replayed {
		return sql.ErrNoRows
	}
	return err
}

func issueOAuthTokens(r *http.Request, conn *sql.Conn, grantID, clientID, clientName, resource, token, refresh string, now time.Time) error {
	if _, err := conn.ExecContext(r.Context(), `INSERT INTO oauth_tokens(hash,grant_id,client_id,client_name,resource,expires_at,created_at) VALUES (?,?,?,?,?,?,?)`, oauthHash(token), grantID, clientID, clientName, resource, now.Add(time.Hour).Format(service.OAuthTime), now.Format(service.OAuthTime)); err != nil {
		return err
	}
	_, err := conn.ExecContext(r.Context(), `INSERT INTO oauth_refresh_tokens(hash,grant_id,client_id,client_name,resource,expires_at,created_at) VALUES (?,?,?,?,?,?,?)`, oauthHash(refresh), grantID, clientID, clientName, resource, now.Add(30*24*time.Hour).Format(service.OAuthTime), now.Format(service.OAuthTime))
	return err
}

func (s *server) protectedResource(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, map[string]any{"resource": s.config.PublicOrigin + "/mcp", "authorization_servers": []string{s.config.PublicOrigin}})
}

func (s *server) authorizationMetadata(w http.ResponseWriter, r *http.Request) {
	origin := s.config.PublicOrigin
	jsonResponse(w, 200, map[string]any{"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "code_challenge_methods_supported": []string{"S256"}, "client_id_metadata_document_supported": true, "token_endpoint_auth_methods_supported": []string{"none"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "response_types_supported": []string{"code"}, "authorization_response_iss_parameter_supported": true})
}
