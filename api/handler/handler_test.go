package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/config"
	"github.com/joaop/psiencontra/api/internal/memrepo"
	"github.com/joaop/psiencontra/api/schemas"
	"github.com/joaop/psiencontra/api/service"
)

const testJWTSecret = "handler-test-secret"

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	config.Log = &config.Logger{
		Info:  newDiscardLogger(),
		Error: newDiscardLogger(),
	}
	os.Exit(m.Run())
}

// stubAnalyzer stands in for the Gemini/Groq client.
type stubAnalyzer struct {
	err error
}

func (a *stubAnalyzer) Analyze(_ string, check service.ResultCheck) (*service.AIResult, string, error) {
	if a.err != nil {
		return nil, "", a.err
	}
	result := &service.AIResult{
		ApproachScores: json.RawMessage(`{"psicanalise":80,"fenomenologia":70,"comportamental":60,"tcc":50,"junguiana":40,"gestalt":30,"socio_historica":20,"humanismo":10}`),
		FieldScores:    json.RawMessage(`{"clinica":90,"organizacional":80,"escolar":70,"social":60,"saude":50,"juridica":40,"esporte":30,"neuropsicologia":20,"psicometria":10}`),
		Summary:        "resumo",
	}
	if check != nil {
		if err := check(result); err != nil {
			return nil, "", err
		}
	}
	return result, "gemini", nil
}

type testEnv struct {
	store  *memrepo.Store
	ai     *stubAnalyzer
	engine *gin.Engine
}

// setup wires the package-level services to in-memory fakes and returns an
// engine exposing the handlers. The X-Test-User header simulates what the
// auth middleware (tested in the router package) puts in the context.
func setup(t *testing.T) *testEnv {
	t.Helper()
	store := memrepo.New()
	ai := &stubAnalyzer{}
	QuestionSvc = service.NewQuestionService()
	PDFSvc = service.NewPDFService()
	SessionSvc = service.NewSessionService(store.Sessions(), store.Responses(), store.Results(), QuestionSvc, ai)
	AuthSvc = service.NewAuthService(store.Users(), testJWTSecret)
	GoogleOAuthSvc = service.NewGoogleOAuthService("", "", "")

	r := gin.New()
	r.Use(func(c *gin.Context) {
		if h := c.GetHeader("X-Test-User"); h != "" {
			c.Set("user_id", uuid.MustParse(h))
		}
		c.Next()
	})
	r.GET("/health", HealthCheck)
	r.GET("/questions", GetQuestions)
	r.POST("/sessions", CreateSession)
	r.POST("/sessions/:id/responses", SubmitResponses)
	r.POST("/sessions/:id/claim", ClaimSession)
	r.GET("/sessions/:id/result", GetResult)
	r.GET("/sessions/:id/pdf", DownloadPDF)
	r.GET("/user/sessions", GetUserHistory)
	r.POST("/auth/register", Register)
	r.POST("/auth/login", Login)
	r.POST("/auth/logout", Logout)
	r.GET("/auth/me", Me)
	r.GET("/auth/google", GoogleStart)
	r.GET("/auth/google/callback", GoogleCallback)

	return &testEnv{store: store, ai: ai, engine: r}
}

type req struct {
	method  string
	path    string
	body    string
	user    *uuid.UUID
	headers map[string]string
	cookies []*http.Cookie
}

func (e *testEnv) do(t *testing.T, r req) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	httpReq := httptest.NewRequest(r.method, r.path, body)
	if r.body != "" {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if r.user != nil {
		httpReq.Header.Set("X-Test-User", r.user.String())
	}
	for k, v := range r.headers {
		httpReq.Header.Set(k, v)
	}
	for _, c := range r.cookies {
		httpReq.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, httpReq)
	return w
}

// newSession creates a session directly in the store.
func (e *testEnv) newSession(t *testing.T, owner *uuid.UUID, qType string) uuid.UUID {
	t.Helper()
	s := &schemas.Session{UserID: owner, QuestionnaireType: qType}
	if err := e.store.Sessions().Create(s); err != nil {
		t.Fatal(err)
	}
	return s.ID
}

// newResult stores a finished result for the given session.
func (e *testEnv) newResult(t *testing.T, sessionID uuid.UUID) {
	t.Helper()
	err := e.store.Results().Create(&schemas.Result{
		SessionID:      sessionID,
		ApproachScores: json.RawMessage(`{"psicanalise":95,"tcc":5}`),
		FieldScores:    json.RawMessage(`{"clinica":95}`),
		Explanation:    "resumo",
		AIProvider:     "groq",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, w.Body.String())
	}
	return out
}

func assertStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, want, w.Body.String())
	}
}

func TestHealthCheck(t *testing.T) {
	env := setup(t)
	w := env.do(t, req{method: http.MethodGet, path: "/health"})
	assertStatus(t, w, http.StatusOK)
	if decode(t, w)["status"] != "ok" {
		t.Errorf("body = %s", w.Body.String())
	}
}

func TestGetQuestions(t *testing.T) {
	env := setup(t)
	tests := []struct {
		query string
		want  int
	}{
		{"", len(QuestionSvc.GetAll())},
		{"?type=simple", len(QuestionSvc.GetAll())},
		{"?type=detailed", 76},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			w := env.do(t, req{method: http.MethodGet, path: "/questions" + tt.query})
			assertStatus(t, w, http.StatusOK)
			data := decode(t, w)["data"].([]any)
			if len(data) != tt.want {
				t.Errorf("got %d questions, want %d", len(data), tt.want)
			}
		})
	}
}

func TestCreateSession(t *testing.T) {
	user := uuid.New()
	tests := []struct {
		name      string
		body      string
		user      *uuid.UUID
		repoErr   error
		status    int
		wantType  string
		wantOwner bool
	}{
		{name: "anonymous, no body", status: http.StatusOK, wantType: "simple"},
		{name: "detailed", body: `{"questionnaire_type":"detailed"}`, status: http.StatusOK, wantType: "detailed"},
		{name: "malformed body falls back to simple", body: `{oops`, status: http.StatusOK, wantType: "simple"},
		{name: "logged-in user owns the session", user: &user, status: http.StatusOK, wantType: "simple", wantOwner: true},
		{name: "unknown type", body: `{"questionnaire_type":"quick"}`, status: http.StatusBadRequest},
		{name: "repository failure", repoErr: errors.New("db down"), status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setup(t)
			env.store.CreateSessionErr = tt.repoErr
			w := env.do(t, req{method: http.MethodPost, path: "/sessions", body: tt.body, user: tt.user})
			assertStatus(t, w, tt.status)
			if tt.status != http.StatusOK {
				return
			}
			id := uuid.MustParse(decode(t, w)["data"].(map[string]any)["id"].(string))
			sess, err := SessionSvc.GetSession(id)
			if err != nil {
				t.Fatal(err)
			}
			if sess.QuestionnaireType != tt.wantType {
				t.Errorf("type = %q, want %q", sess.QuestionnaireType, tt.wantType)
			}
			if (sess.UserID != nil) != tt.wantOwner {
				t.Errorf("owner = %v, wantOwner %v", sess.UserID, tt.wantOwner)
			}
		})
	}
}

// captureErrorLog redirects the error log to a buffer for the current test.
func captureErrorLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := config.Log
	config.Log = &config.Logger{Info: newDiscardLogger(), Error: log.New(&buf, "", 0)}
	t.Cleanup(func() { config.Log = previous })
	return &buf
}

// submission builds the request body the frontend sends for a questionnaire:
// every question, closed ones with the value of an option.
func submission(t *testing.T, qType string) string {
	t.Helper()
	var body SubmitResponsesRequest
	for _, q := range service.NewQuestionService().GetShuffledByType(qType) {
		answer := ResponseInput{QuestionID: q.ID, AnswerValue: "texto livre"}
		if len(q.Options) > 0 {
			answer.AnswerValue = q.Options[0].Value
		}
		body.Responses = append(body.Responses, answer)
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSubmitResponses(t *testing.T) {
	validBody := submission(t, "detailed")

	tests := []struct {
		name    string
		path    func(sessionID uuid.UUID) string
		body    string
		aiErr   error
		setup   func(*memrepo.Store)
		status  int
		wantErr string
		wantLog string
	}{
		{
			name:   "success",
			path:   func(id uuid.UUID) string { return "/sessions/" + id.String() + "/responses" },
			body:   validBody,
			status: http.StatusOK,
		},
		{
			name:    "invalid session id",
			path:    func(uuid.UUID) string { return "/sessions/not-a-uuid/responses" },
			body:    validBody,
			status:  http.StatusBadRequest,
			wantErr: "invalid session id",
		},
		{
			name:    "missing responses field",
			path:    func(id uuid.UUID) string { return "/sessions/" + id.String() + "/responses" },
			body:    `{}`,
			status:  http.StatusBadRequest,
			wantErr: "invalid request body",
		},
		{
			name:    "answer over 500 characters",
			path:    func(id uuid.UUID) string { return "/sessions/" + id.String() + "/responses" },
			body:    `{"responses":[{"question_id":1,"answer_value":"` + strings.Repeat("á", 501) + `"}]}`,
			status:  http.StatusBadRequest,
			wantErr: "answer exceeds 500 character limit",
		},
		{
			name:    "answers of the other questionnaire",
			path:    sessionPath("responses"),
			body:    submission(t, "simple"),
			status:  http.StatusBadRequest,
			wantErr: "invalid responses",
		},
		{
			name:    "incomplete answers",
			path:    sessionPath("responses"),
			body:    `{"responses":[{"question_id":101,"answer_value":"5"}]}`,
			status:  http.StatusBadRequest,
			wantErr: "invalid responses",
		},
		{
			name:    "AI providers down",
			path:    func(id uuid.UUID) string { return "/sessions/" + id.String() + "/responses" },
			body:    validBody,
			aiErr:   errors.New("all AI providers failed: gemini API error 503"),
			status:  http.StatusBadGateway,
			wantErr: "AI analysis failed",
			wantLog: "gemini API error 503",
		},
		{
			name:    "session lookup fails",
			path:    sessionPath("responses"),
			body:    validBody,
			setup:   func(s *memrepo.Store) { s.FindSessionErr = errors.New("dial tcp 10.0.0.1:5432") },
			status:  http.StatusInternalServerError,
			wantErr: "failed to process responses",
			wantLog: "dial tcp 10.0.0.1:5432",
		},
		{
			name:    "result cannot be saved",
			path:    sessionPath("responses"),
			body:    validBody,
			setup:   func(s *memrepo.Store) { s.CreateResultErr = errors.New("duplicate key value") },
			status:  http.StatusInternalServerError,
			wantErr: "failed to process responses",
			wantLog: "duplicate key value",
		},
		{
			name:    "unknown session",
			path:    func(uuid.UUID) string { return "/sessions/" + uuid.NewString() + "/responses" },
			body:    validBody,
			status:  http.StatusNotFound,
			wantErr: "session not found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setup(t)
			env.ai.err = tt.aiErr
			id := env.newSession(t, nil, "detailed")
			if tt.setup != nil {
				tt.setup(env.store)
			}
			logged := captureErrorLog(t)

			w := env.do(t, req{method: http.MethodPost, path: tt.path(id), body: tt.body})
			assertStatus(t, w, tt.status)
			if !strings.Contains(logged.String(), tt.wantLog) || (tt.wantLog == "") != (logged.Len() == 0) {
				t.Errorf("log = %q, want %q", logged, tt.wantLog)
			}
			if tt.wantErr != "" {
				if msg, _ := decode(t, w)["error"].(string); msg != tt.wantErr {
					t.Errorf("error = %q, want %q", msg, tt.wantErr)
				}
				return
			}
			data := decode(t, w)["data"].(map[string]any)
			if data["ai_provider"] != "gemini" {
				t.Errorf("ai_provider = %v", data["ai_provider"])
			}
		})
	}
}

// The session accepts a new submission after an AI failure and refuses it once
// there is a result.
func TestSubmitResponses_RetryThenConflict(t *testing.T) {
	for _, qType := range []string{"simple", "detailed"} {
		t.Run(qType, func(t *testing.T) {
			env := setup(t)
			id := env.newSession(t, nil, qType)
			submit := req{method: http.MethodPost, path: sessionPath("responses")(id), body: submission(t, qType)}

			env.ai.err = errors.New("all AI providers failed")
			assertStatus(t, env.do(t, submit), http.StatusBadGateway)
			env.ai.err = nil
			assertStatus(t, env.do(t, submit), http.StatusOK)

			w := env.do(t, submit)
			assertStatus(t, w, http.StatusConflict)
			if msg := decode(t, w)["error"]; msg != "session already has a result" {
				t.Errorf("error = %q", msg)
			}
		})
	}
}

func TestSendSubmitError_Conflicts(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{service.ErrResultExists, "session already has a result"},
		{service.ErrSubmissionInProgress, "submission already in progress"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			sendSubmitError(c, tt.err)
			assertStatus(t, w, http.StatusConflict)
			if msg := decode(t, w)["error"]; msg != tt.want {
				t.Errorf("error = %q, want %q", msg, tt.want)
			}
		})
	}
}

func TestClaimSession(t *testing.T) {
	alice, bob := uuid.New(), uuid.New()
	tests := []struct {
		name   string
		owner  *uuid.UUID
		path   func(uuid.UUID) string
		user   *uuid.UUID
		dbErr  error
		status int
		errMsg string
	}{
		{"claims anonymous session", nil, sessionPath("claim"), &alice, nil, http.StatusOK, ""},
		{"unauthenticated", nil, sessionPath("claim"), nil, nil, http.StatusUnauthorized, "unauthorized"},
		{"invalid id", nil, func(uuid.UUID) string { return "/sessions/x/claim" }, &alice, nil, http.StatusBadRequest, "invalid session id"},
		{"already owned", &bob, sessionPath("claim"), &alice, nil, http.StatusConflict, "session not found or already claimed"},
		{"unknown session", nil, func(uuid.UUID) string { return "/sessions/" + uuid.NewString() + "/claim" }, &alice, nil, http.StatusConflict, "session not found or already claimed"},
		{"repository failure", nil, sessionPath("claim"), &alice, errors.New("dial tcp 10.0.0.1:5432"), http.StatusInternalServerError, "failed to claim session"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setup(t)
			id := env.newSession(t, tt.owner, "simple")
			env.store.ClaimErr = tt.dbErr
			logged := captureErrorLog(t)
			w := env.do(t, req{method: http.MethodPost, path: tt.path(id), user: tt.user})
			assertStatus(t, w, tt.status)
			if msg, _ := decode(t, w)["error"].(string); msg != tt.errMsg {
				t.Errorf("error = %q, want %q", msg, tt.errMsg)
			}
			if tt.dbErr != nil && !strings.Contains(logged.String(), tt.dbErr.Error()) {
				t.Errorf("log = %q, want the cause %q", logged, tt.dbErr)
			}
			if tt.status == http.StatusOK {
				sess, _ := SessionSvc.GetSession(id)
				if sess.UserID == nil || *sess.UserID != *tt.user {
					t.Errorf("owner = %v, want %v", sess.UserID, *tt.user)
				}
			}
		})
	}
}

func TestGetResult(t *testing.T) {
	tests := []struct {
		name       string
		withResult bool
		path       func(uuid.UUID) string
		status     int
	}{
		{"found", true, sessionPath("result"), http.StatusOK},
		{"no result yet", false, sessionPath("result"), http.StatusNotFound},
		{"invalid id", false, func(uuid.UUID) string { return "/sessions/123/result" }, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setup(t)
			id := env.newSession(t, nil, "detailed")
			if tt.withResult {
				env.newResult(t, id)
			}
			w := env.do(t, req{method: http.MethodGet, path: tt.path(id)})
			assertStatus(t, w, tt.status)
			if tt.status != http.StatusOK {
				return
			}
			data := decode(t, w)["data"].(map[string]any)
			if data["questionnaire_type"] != "detailed" || data["session_id"] != id.String() {
				t.Errorf("unexpected payload: %v", data)
			}
		})
	}
}

func TestDownloadPDF(t *testing.T) {
	tests := []struct {
		name       string
		withResult bool
		path       func(uuid.UUID) string
		status     int
	}{
		{"generates pdf", true, sessionPath("pdf"), http.StatusOK},
		{"no result", false, sessionPath("pdf"), http.StatusNotFound},
		{"invalid id", false, func(uuid.UUID) string { return "/sessions/zzz/pdf" }, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setup(t)
			id := env.newSession(t, nil, "simple")
			if tt.withResult {
				env.newResult(t, id)
			}
			w := env.do(t, req{method: http.MethodGet, path: tt.path(id)})
			assertStatus(t, w, tt.status)
			if tt.status != http.StatusOK {
				return
			}
			if ct := w.Header().Get("Content-Type"); ct != "application/pdf" {
				t.Errorf("Content-Type = %q", ct)
			}
			wantName := "psiencontra-" + id.String()[:8] + ".pdf"
			if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, wantName) {
				t.Errorf("Content-Disposition = %q, want filename %s", cd, wantName)
			}
			if !strings.HasPrefix(w.Body.String(), "%PDF-") {
				t.Error("body is not a PDF")
			}
		})
	}
}

func TestGetUserHistory(t *testing.T) {
	env := setup(t)
	alice, bob := uuid.New(), uuid.New()
	done := env.newSession(t, &alice, "detailed")
	env.newResult(t, done)
	env.newSession(t, &alice, "detailed") // abandoned
	other := env.newSession(t, &bob, "simple")
	env.newResult(t, other)

	t.Run("unauthenticated", func(t *testing.T) {
		w := env.do(t, req{method: http.MethodGet, path: "/user/sessions"})
		assertStatus(t, w, http.StatusUnauthorized)
	})

	t.Run("lists only own completed sessions", func(t *testing.T) {
		w := env.do(t, req{method: http.MethodGet, path: "/user/sessions", user: &alice})
		assertStatus(t, w, http.StatusOK)
		data := decode(t, w)["data"].([]any)
		if len(data) != 1 {
			t.Fatalf("got %d sessions, want 1: %v", len(data), data)
		}
		item := data[0].(map[string]any)
		if item["id"] != done.String() {
			t.Errorf("id = %v, want %s", item["id"], done)
		}
		if _, leaked := item["explanation"]; leaked {
			t.Error("history DTO should not include the explanation")
		}
	})

	t.Run("repository failure", func(t *testing.T) {
		env.store.HistoryErr = errors.New("db down")
		defer func() { env.store.HistoryErr = nil }()
		w := env.do(t, req{method: http.MethodGet, path: "/user/sessions", user: &alice})
		assertStatus(t, w, http.StatusInternalServerError)
	})
}

func sessionPath(suffix string) func(uuid.UUID) string {
	return func(id uuid.UUID) string { return "/sessions/" + id.String() + "/" + suffix }
}
