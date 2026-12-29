package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/muchblack/lite-linear/internal/auth"
	"github.com/muchblack/lite-linear/internal/config"
	"github.com/muchblack/lite-linear/internal/service"
	"golang.org/x/crypto/bcrypt"
	"io"
	"log/slog"
	"math"
	"modernc.org/sqlite"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type Options struct {
	// OAuthHTTPClient replaces the CIMD transport; URL, timeout and redirect checks still apply.
	OAuthHTTPClient *http.Client
	Config          config.Config
	Now             func() time.Time
	Logger          *slog.Logger
	LimiterCapacity int
	// Streams ends long-lived MCP subscriptions/listen streams when done, so
	// http.Server.Shutdown does not wait on them. Nil means never.
	Streams context.Context
}

const cookieName = "__Host-lite_linear_session"

func sessionCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge}
}
func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func failure(w http.ResponseWriter, status int, code string) {
	failureDetails(w, status, code, nil)
}
func failureDetails(w http.ResponseWriter, status int, code string, details any) {
	err := map[string]any{"code": code, "message": http.StatusText(status)}
	if details != nil {
		err["details"] = details
	}
	jsonResponse(w, status, map[string]any{"error": err})
}

type server struct {
	config      config.Config
	now         func() time.Time
	logger      *slog.Logger
	sessions    *auth.Sessions
	limiter     *auth.Limiter
	svc         *service.Service
	allowedHost string
	streams     context.Context
	oauthClient *http.Client
	db          *sql.DB
}

type identity struct {
	actor  string
	bearer bool
	guest  bool
}
type identityKey struct{}

func New(db *sql.DB, options Options) http.Handler {
	s := &server{db: db, config: options.Config, now: options.Now, logger: options.Logger,
		sessions: auth.NewSessions(), limiter: auth.NewLimiter(options.LimiterCapacity), streams: options.Streams}
	if s.streams == nil {
		s.streams = context.Background()
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	s.svc = service.New(db, s.logger)
	s.oauthClient = &http.Client{Timeout: 5 * time.Second}
	if options.OAuthHTTPClient != nil {
		*s.oauthClient = *options.OAuthHTTPClient
	}
	if s.oauthClient.Timeout <= 0 || s.oauthClient.Timeout > 5*time.Second {
		s.oauthClient.Timeout = 5 * time.Second
	}
	s.oauthClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if publicURL, _ := url.Parse(s.config.PublicOrigin); publicURL != nil {
		s.allowedHost = publicURL.Host
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.authorizationMetadata)
	mux.HandleFunc("GET /authorize", s.authorize)
	mux.HandleFunc("POST /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("GET /{$}", webPage)
	mux.HandleFunc("GET /login", webPage)
	mux.HandleFunc("GET /w/{rest...}", webPage)
	mux.HandleFunc("GET /assets/{path...}", webAsset)
	mux.HandleFunc("HEAD /assets/{path...}", webAsset)
	mcpHandler := s.mcpHandler()
	for _, method := range []string{"POST", "GET", "DELETE", "HEAD", "OPTIONS", "PUT", "PATCH"} {
		mux.Handle(method+" /mcp", mcpHandler)
	}
	mux.Handle("GET /healthz", healthHandler(db))
	mux.HandleFunc("POST /auth/login", s.login)
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("GET /api/workspaces", s.listWorkspaces)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/export", s.exportWorkspace)
	mux.HandleFunc("POST /api/workspaces", s.createWorkspace)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/projects", s.listProjects)
	mux.HandleFunc("POST /api/workspaces/{workspace_key}/projects", s.createProject)
	mux.HandleFunc("PATCH /api/workspaces/{workspace_key}/projects/{project_key}", s.updateProject)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/labels", s.listLabels)
	mux.HandleFunc("POST /api/workspaces/{workspace_key}/labels", s.createLabel)
	mux.HandleFunc("POST /api/workspaces/{workspace_key}/relations", s.changeRelation)
	mux.HandleFunc("DELETE /api/workspaces/{workspace_key}/relations", s.changeRelation)
	mux.HandleFunc("POST /api/workspaces/{workspace_key}/issues", s.createIssue)
	mux.HandleFunc("POST /api/workspaces/{workspace_key}/documents", s.createDocument)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/documents/{id}", s.getDocument)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/documents/{id}/revisions", s.listDocumentRevisions)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/documents/{id}/revisions/{version}", s.getDocumentRevision)
	mux.HandleFunc("PATCH /api/workspaces/{workspace_key}/documents/{id}", s.updateDocument)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/documents", s.listDocuments)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/issues/{ref}", s.getIssue)
	mux.HandleFunc("PATCH /api/workspaces/{workspace_key}/issues/{ref}", s.updateIssue)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/issues", s.listIssues)
	mux.HandleFunc("POST /api/workspaces/{workspace_key}/issues/{ref}/comments", s.createComment)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/issues/{ref}/comments", s.listComments)
	mux.HandleFunc("GET /api/workspaces/{workspace_key}/issues/{ref}/activity", s.listActivity)
	return s.checkHost(s.authenticate(mux, s.checkOrigin(exactRoutes(mux))))
}

func authRoute(r *http.Request) bool {
	return r.URL.Path == "/auth/login" || r.URL.Path == "/auth/logout"
}
func healthRoute(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == "/healthz" }

func oauthRoute(r *http.Request) bool {
	return r.Method == "POST" && r.URL.Path == "/token" ||
		(r.Method == "GET" || r.Method == "POST") && r.URL.Path == "/authorize" ||
		r.Method == "GET" && (r.URL.Path == "/.well-known/oauth-protected-resource" || r.URL.Path == "/.well-known/oauth-authorization-server")
}

func publicRoute(r *http.Request) bool {
	return healthRoute(r) || authRoute(r) || oauthRoute(r) || r.Method == "GET" && webPath(r.URL.Path) ||
		r.Method == "HEAD" && strings.HasPrefix(r.URL.Path, "/assets/")
}

func (s *server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthRoute(r) && !sameHost(r.Host, s.allowedHost) {
			// Host 檢查在認證之前；訪客遭拒的 API 回應也不可被快取。
			if strings.HasPrefix(r.URL.Path, "/api/") {
				id, _, _ := s.identify(r)
				guestHeaders(w, r, id)
			}
			failure(w, 403, "ORIGIN_REJECTED")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) authenticate(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicRoute(r) {
			next.ServeHTTP(w, r)
			return
		}
		id, valid, err := s.identify(r)
		guestHeaders(w, r, id)
		if err != nil {
			serverError(w, s.logger, err)
			return
		}
		_, pattern := mux.Handler(r)
		if !valid || id.guest && !guestRoute(r, pattern) || r.URL.Path == "/mcp" && !id.bearer {
			if r.URL.Path == "/mcp" {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.config.PublicOrigin+`/.well-known/oauth-protected-resource"`)
			}
			failure(w, 401, "UNAUTHENTICATED")
			return
		}
		ctx := context.WithValue(r.Context(), identityKey{}, id)
		// 範圍由認證層注入，handler 不需自行選擇，避免漏套訪客條件。
		if id.guest {
			ctx = service.GuestContext(ctx)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) identify(r *http.Request) (identity, bool, error) {
	if headers, present := r.Header["Authorization"]; present {
		if len(headers) != 1 {
			return identity{}, false, nil
		}
		actor, valid := auth.Bearer(headers[0], s.config.APITokens)
		if valid {
			return identity{actor: actor, bearer: true}, true, nil
		}
		if r.URL.Path != "/mcp" {
			return identity{}, false, nil
		}
		parts := strings.Fields(headers[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return identity{}, false, nil
		}
		var name string
		var grantID sql.NullString
		now := s.now().UTC()
		err := s.db.QueryRowContext(r.Context(), `SELECT client_name,grant_id FROM oauth_tokens WHERE hash=? AND expires_at>? AND resource=?`, oauthHash(parts[1]), now.Format(service.OAuthTime), s.config.PublicOrigin+"/mcp").Scan(&name, &grantID)
		if errors.Is(err, sql.ErrNoRows) {
			return identity{}, false, nil
		}
		if err == nil && grantID.Valid {
			_, err = s.db.ExecContext(r.Context(), `UPDATE oauth_grants SET last_used_at=? WHERE grant_id=? AND (last_used_at IS NULL OR last_used_at<=?)`, now.Format(service.OAuthTime), grantID.String, now.Add(-time.Minute).Format(service.OAuthTime))
		}
		return identity{actor: "mcp:oauth:" + name, bearer: true}, err == nil, err
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil || !s.sessions.Valid(cookie.Value, s.now()) {
		return identity{guest: true}, true, nil
	}
	return identity{actor: "user"}, true, nil
}

func (s *server) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/token" {
			next.ServeHTTP(w, r)
			return
		}
		unsafe := r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS"
		id, _ := r.Context().Value(identityKey{}).(identity)
		if (unsafe || r.URL.Path == "/mcp") && !validOrigin(r, s.config.PublicOrigin, authRoute(r) || !id.bearer) {
			failure(w, 403, "ORIGIN_REJECTED")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func exactRoutes(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		// Keep JSON 404s for unknown paths and methods, including ServeMux's implicit HEAD routes.
		if path.Clean(r.URL.Path) != r.URL.Path || !strings.HasPrefix(pattern, r.Method+" ") {
			failure(w, 404, "NOT_FOUND")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password *string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Password == nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	valid, retry := s.limiter.Attempt(auth.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For")), s.now(), func() bool {
		return bcrypt.CompareHashAndPassword([]byte(s.config.PasswordHash), []byte(*body.Password)) == nil
	})
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(retry.Seconds())))))
		failure(w, 429, "RATE_LIMITED")
		return
	}
	if !valid {
		failure(w, 401, "UNAUTHENTICATED")
		return
	}
	token, err := s.sessions.Create(s.now())
	if err != nil {
		failure(w, 500, "INTERNAL_ERROR")
		return
	}
	http.SetCookie(w, sessionCookie(token, 86400))
	w.WriteHeader(204)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(cookieName); err == nil {
		s.sessions.Delete(cookie.Value)
	}
	http.SetCookie(w, sessionCookie("", -1))
	w.WriteHeader(204)
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	id := r.Context().Value(identityKey{}).(identity)
	jsonResponse(w, 200, map[string]any{"data": map[string]string{"actor": id.actor}})
}

func (s *server) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	workspaces, err := s.svc.ListWorkspaces(r.Context())
	if err != nil {
		serverError(w, s.logger, err)
		return
	}
	readOnly := r.Context().Value(identityKey{}).(identity).guest
	if readOnly && len(workspaces) == 0 {
		failure(w, 401, "UNAUTHENTICATED")
		return
	}
	data := make([]workspaceJSON, 0, len(workspaces))
	for _, workspace := range workspaces {
		data = append(data, workspaceData(workspace))
	}
	jsonResponse(w, 200, struct {
		Data       []workspaceJSON `json:"data"`
		NextCursor any             `json:"next_cursor"`
		ReadOnly   bool            `json:"read_only"`
	}{Data: data, ReadOnly: readOnly})
}

func (s *server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key  *string `json:"key"`
		Name *string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Key == nil || body.Name == nil {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	id := r.Context().Value(identityKey{}).(identity)
	workspace, err := s.svc.CreateWorkspace(r.Context(), id.actor, *body.Key, *body.Name)
	if errors.Is(err, service.ErrInvalidArgument) {
		failure(w, 400, "INVALID_ARGUMENT")
		return
	}
	if errors.Is(err, service.ErrKeyExists) {
		failure(w, 409, "KEY_EXISTS")
		return
	}
	if err != nil {
		serverError(w, s.logger, err)
		return
	}
	jsonResponse(w, 201, map[string]any{"data": workspaceData(workspace)})
}

type workspaceJSON struct {
	ID        int64  `json:"id,string"`
	Key       string `json:"key"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

func workspaceData(w service.Workspace) workspaceJSON {
	return workspaceJSON{w.ID, w.Key, w.Name, createdAt(w.CreatedAt)}
}

func createdAt(value string) string {
	return strings.Replace(value, " ", "T", 1) + "Z"
}

func serverError(w http.ResponseWriter, logger *slog.Logger, err error) {
	logger.Error("資料庫操作失敗", "error", err)
	status, code := databaseError(err)
	failure(w, status, code)
}

func databaseError(err error) (int, string) {
	var sqliteError *sqlite.Error
	if errors.As(err, &sqliteError) && (sqliteError.Code()&255 == 5 || sqliteError.Code()&255 == 6) {
		return 503, "DATABASE_BUSY"
	}
	return 500, "INTERNAL_ERROR"
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			failure(w, 413, "PAYLOAD_TOO_LARGE")
		} else {
			failure(w, 400, "INVALID_ARGUMENT")
		}
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		failure(w, 400, "INVALID_ARGUMENT")
		return false
	}
	return true
}

func sameHost(actual, allowed string) bool {
	parse := func(value string) (string, string, bool) {
		u, err := url.Parse("https://" + value)
		if err != nil || u.Host != value || u.Hostname() == "" || u.User != nil {
			return "", "", false
		}
		port := u.Port()
		if port == "" {
			if strings.HasSuffix(value, ":") {
				return "", "", false
			}
			port = "443"
		}
		if strings.Contains(u.Hostname(), ":") && net.ParseIP(u.Hostname()) == nil {
			return "", "", false
		}
		return u.Hostname(), port, true
	}
	a, ap, ok := parse(actual)
	b, bp, bok := parse(allowed)
	return ok && bok && strings.EqualFold(a, b) && ap == bp
}
func validOrigin(r *http.Request, origin string, required bool) bool {
	values, present := r.Header["Origin"]
	if !present {
		return !required
	}
	return len(values) == 1 && values[0] == origin
}
