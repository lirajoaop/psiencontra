package service

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/internal/memrepo"
	"github.com/joaop/psiencontra/api/repository"
)

// Compile-time checks: both the GORM repositories and the in-memory fakes
// satisfy the interfaces SessionService depends on.
var (
	_ SessionRepository  = (*repository.SessionRepo)(nil)
	_ ResponseRepository = (*repository.ResponseRepo)(nil)
	_ ResultRepository   = (*repository.ResultRepo)(nil)
	_ UserRepository     = (*repository.UserRepo)(nil)
	_ SessionRepository  = (*memrepo.Sessions)(nil)
	_ ResponseRepository = (*memrepo.Responses)(nil)
	_ ResultRepository   = (*memrepo.Results)(nil)
	_ UserRepository     = (*memrepo.Users)(nil)
	_ Analyzer           = (*AIService)(nil)
)

// stubAnalyzer records the prompt it receives and returns a canned result.
type stubAnalyzer struct {
	result     *AIResult
	provider   string
	err        error
	lastPrompt string
	calls      int
}

func (a *stubAnalyzer) Analyze(prompt string, check ResultCheck) (*AIResult, string, error) {
	a.calls++
	a.lastPrompt = prompt
	if a.err != nil {
		return nil, "", a.err
	}
	if check != nil {
		if err := check(a.result); err != nil {
			return nil, "", err
		}
	}
	return a.result, a.provider, nil
}

// analyzerFunc adapts a function to Analyzer.
type analyzerFunc func() (*AIResult, string, error)

func (f analyzerFunc) Analyze(string, ResultCheck) (*AIResult, string, error) { return f() }

// validAnswers answers every question of a questionnaire with its first option
// or, for open-ended ones, a short text.
func validAnswers(qType string) []SubmitResponseInput {
	var inputs []SubmitResponseInput
	for _, q := range NewQuestionService().GetByType(qType) {
		value := "texto livre"
		if len(q.Options) > 0 {
			value = q.Options[0].Value
		}
		inputs = append(inputs, SubmitResponseInput{QuestionID: q.ID, AnswerValue: value})
	}
	return inputs
}

// scoresJSON builds a score object with the same score for every key, except
// the given ones. A nil override removes the key.
func scoresJSON(t *testing.T, keys []string, score any, overrides map[string]any) json.RawMessage {
	t.Helper()
	scores := map[string]any{}
	for _, k := range keys {
		scores[k] = score
	}
	maps.Copy(scores, overrides)
	maps.DeleteFunc(scores, func(_ string, v any) bool { return v == nil })
	b, err := json.Marshal(scores)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newSessionService(ai Analyzer) (*SessionService, *memrepo.Store) {
	store := memrepo.New()
	svc := NewSessionService(store.Sessions(), store.Responses(), store.Results(), NewQuestionService(), ai)
	return svc, store
}

func TestCreateSession(t *testing.T) {
	svc, _ := newSessionService(&stubAnalyzer{})
	uid := uuid.New()

	tests := []struct {
		name     string
		userID   *uuid.UUID
		qType    string
		wantType string
	}{
		{"anonymous defaults to simple", nil, "", "simple"},
		{"explicit simple", nil, "simple", "simple"},
		{"owned detailed", &uid, "detailed", "detailed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sess, err := svc.CreateSession(tt.userID, tt.qType)
			if err != nil {
				t.Fatal(err)
			}
			if sess.ID == uuid.Nil {
				t.Error("session ID was not generated")
			}
			if sess.QuestionnaireType != tt.wantType {
				t.Errorf("type = %q, want %q", sess.QuestionnaireType, tt.wantType)
			}
			stored, err := svc.GetSession(sess.ID)
			if err != nil {
				t.Fatalf("session not persisted: %v", err)
			}
			if (stored.UserID == nil) != (tt.userID == nil) {
				t.Errorf("owner mismatch: got %v, want %v", stored.UserID, tt.userID)
			}
		})
	}
}

func TestCreateSession_UnknownType(t *testing.T) {
	svc, _ := newSessionService(&stubAnalyzer{})
	for _, qType := range []string{"quick", "Detailed", " simple", strings.Repeat("x", 1000)} {
		if sess, err := svc.CreateSession(nil, qType); !errors.Is(err, ErrUnknownQuestionnaire) {
			t.Errorf("CreateSession(%.20q) = %v, %v; want ErrUnknownQuestionnaire", qType, sess, err)
		}
	}
}

func TestCreateSession_RepoError(t *testing.T) {
	svc, store := newSessionService(&stubAnalyzer{})
	store.CreateSessionErr = errors.New("db down")
	if _, err := svc.CreateSession(nil, ""); err == nil {
		t.Fatal("expected error")
	}
}

// For the detailed questionnaire the numeric scores come from the ipsative
// engine, never from the LLM, even if the LLM returns different numbers.
func TestSubmitResponses_DetailedUsesDeterministicScores(t *testing.T) {
	ai := &stubAnalyzer{
		provider: "groq",
		result: &AIResult{
			ApproachScores:  json.RawMessage(`{"psicanalise":1,"tcc":99}`),
			FieldScores:     json.RawMessage(`{"clinica":1}`),
			ApproachDetails: json.RawMessage(`{"psicanalise":{"score":1,"description":"desc psicanalise"}}`),
			FieldDetails:    json.RawMessage(`{"clinica":{"score":1,"description":"desc clinica"}}`),
			Summary:         "summary",
		},
	}
	svc, _ := newSessionService(ai)
	sess, _ := svc.CreateSession(nil, "detailed")

	var inputs []SubmitResponseInput
	for _, r := range answerDetailed(t, map[string]int{"psicanalise": 5, "tcc": 1, "clinica": 5, "psicometria": 1}, 3) {
		inputs = append(inputs, SubmitResponseInput{QuestionID: r.QuestionID, AnswerValue: r.AnswerValue})
	}

	result, err := svc.SubmitResponses(sess.ID, inputs)
	if err != nil {
		t.Fatalf("SubmitResponses: %v", err)
	}

	var approach, field map[string]float64
	mustUnmarshal(t, result.ApproachScores, &approach)
	mustUnmarshal(t, result.FieldScores, &field)
	if approach["psicanalise"] != 95 || approach["tcc"] != 5 {
		t.Errorf("approach scores not deterministic: %v", approach)
	}
	if field["clinica"] != 95 || field["psicometria"] != 5 {
		t.Errorf("field scores not deterministic: %v", field)
	}

	var details map[string]detail
	mustUnmarshal(t, result.ApproachDetails, &details)
	if got := details["psicanalise"]; got.Score != 95 || got.Description != "desc psicanalise" {
		t.Errorf("approach detail = %+v, want score 95 with AI description", got)
	}
	if len(details) != len(approachOrder) {
		t.Errorf("approach details have %d keys, want %d", len(details), len(approachOrder))
	}

	if result.AIProvider != "groq" || result.Explanation != "summary" {
		t.Errorf("provider/summary not propagated: %q / %q", result.AIProvider, result.Explanation)
	}
	if !strings.Contains(ai.lastPrompt, "- psicanalise: 95") {
		t.Error("detailed prompt does not carry the precomputed scores")
	}

	stored, err := svc.GetResult(sess.ID)
	if err != nil || stored.SessionID != sess.ID {
		t.Fatalf("result not persisted: %v", err)
	}
}

// For the simple questionnaire the LLM scores are stored, limited to the known
// keys, and the details follow them.
func TestSubmitResponses_SimpleUsesAIScores(t *testing.T) {
	ai := &stubAnalyzer{
		provider: "gemini",
		result: &AIResult{
			ApproachScores: scoresJSON(t, approachOrder, 40, map[string]any{"psicanalise": 72, "tcc": 101, "astrologia": 99}),
			FieldScores:    scoresJSON(t, fieldOrder, 30, map[string]any{"clinica": "64"}),
			ApproachDetails: json.RawMessage(
				`{"psicanalise":{"score":10,"description":"forte"},"astrologia":{"score":99,"description":"x"}}`),
			Summary: "res\x00umo",
		},
	}
	svc, _ := newSessionService(ai)
	sess, _ := svc.CreateSession(nil, "simple")

	result, err := svc.SubmitResponses(sess.ID, validAnswers("simple"))
	if err != nil {
		t.Fatal(err)
	}

	var approach, field map[string]float64
	mustUnmarshal(t, result.ApproachScores, &approach)
	mustUnmarshal(t, result.FieldScores, &field)
	if len(approach) != len(approachOrder) || approach["psicanalise"] != 72 || approach["tcc"] != 100 {
		t.Errorf("approach scores = %v, want the known keys only, clamped", approach)
	}
	if len(field) != len(fieldOrder) || field["clinica"] != 64 {
		t.Errorf("field scores = %v, want the AI output", field)
	}

	var approachDetails, fieldDetails map[string]detail
	mustUnmarshal(t, result.ApproachDetails, &approachDetails)
	mustUnmarshal(t, result.FieldDetails, &fieldDetails)
	if len(approachDetails) != len(approachOrder) || approachDetails["psicanalise"] != (detail{72, "forte"}) {
		t.Errorf("approach details = %v, want known keys with the ranking scores", approachDetails)
	}
	if len(fieldDetails) != len(fieldOrder) || fieldDetails["clinica"] != (detail{64, ""}) {
		t.Errorf("field details = %v, want known keys with empty descriptions", fieldDetails)
	}
	if result.Explanation != "resumo" {
		t.Errorf("explanation = %q, want it without NUL", result.Explanation)
	}

	for _, q := range NewQuestionService().GetAll() {
		if !strings.Contains(ai.lastPrompt, q.Text) {
			t.Errorf("simple prompt does not include question %d", q.ID)
		}
	}
}

// Invalid scores from the first provider are treated as its failure.
func TestSubmitResponses_InvalidScoresFallBack(t *testing.T) {
	invalid := &AIResult{ApproachScores: json.RawMessage(`{"psicanalise":80}`), FieldScores: scoresJSON(t, fieldOrder, 50, nil)}
	valid := &AIResult{ApproachScores: scoresJSON(t, approachOrder, 60, nil), FieldScores: scoresJSON(t, fieldOrder, 50, nil)}

	tests := []struct {
		name         string
		qType        string
		groq         *AIResult
		wantProvider string // "" = submission fails
	}{
		{"fallback has valid scores", "simple", valid, "groq"},
		{"every provider is invalid", "simple", invalid, ""},
		{"detailed ignores the scores of the AI", "detailed", valid, "gemini"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, store := newSessionService(NewAIServiceWithProviders(
				&fakeProvider{name: "gemini", result: invalid},
				&fakeProvider{name: "groq", result: tt.groq},
			))
			sess, _ := svc.CreateSession(nil, tt.qType)

			result, err := svc.SubmitResponses(sess.ID, validAnswers(tt.qType))
			if tt.wantProvider == "" {
				if !errors.Is(err, ErrAIAnalysisFailed) {
					t.Fatalf("err = %v, want ErrAIAnalysisFailed", err)
				}
				if exists, _ := store.Results().ExistsForSession(sess.ID); exists {
					t.Error("invalid result was stored")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if result.AIProvider != tt.wantProvider {
				t.Errorf("provider = %q, want %q", result.AIProvider, tt.wantProvider)
			}
		})
	}
}

func TestSubmitResponses_ValidatesAnswers(t *testing.T) {
	const (
		closedID = 1 // multiple choice
		openID   = 3
		likertID = 101
	)
	set := func(id int, value string) func([]SubmitResponseInput) []SubmitResponseInput {
		return func(in []SubmitResponseInput) []SubmitResponseInput {
			for i := range in {
				if in[i].QuestionID == id {
					in[i].AnswerValue = value
				}
			}
			return in
		}
	}

	tests := []struct {
		name   string
		qType  string
		mutate func([]SubmitResponseInput) []SubmitResponseInput
		valid  bool
	}{
		{"complete simple", "simple", nil, true},
		{"complete detailed", "detailed", nil, true},
		{"any order", "detailed", func(in []SubmitResponseInput) []SubmitResponseInput { slices.Reverse(in); return in }, true},
		{"open-ended with accents, emoji and line breaks", "simple", set(openID, "É viver\nbem 🙂"), true},
		{"empty open-ended", "simple", set(openID, ""), true},
		{"open-ended with NUL", "simple", set(openID, "a\x00b"), false},
		{"no answers", "simple", func([]SubmitResponseInput) []SubmitResponseInput { return nil }, false},
		{"missing question", "simple", func(in []SubmitResponseInput) []SubmitResponseInput { return in[1:] }, false},
		{"repeated question", "simple", func(in []SubmitResponseInput) []SubmitResponseInput { return append(in, in[0]) }, false},
		{"repeated in place of another", "simple", func(in []SubmitResponseInput) []SubmitResponseInput { in[1] = in[0]; return in }, false},
		{"extra unknown question", "simple", func(in []SubmitResponseInput) []SubmitResponseInput {
			return append(in, SubmitResponseInput{QuestionID: 999, AnswerValue: "x"})
		}, false},
		{"answers of the other questionnaire", "simple", func([]SubmitResponseInput) []SubmitResponseInput { return validAnswers("detailed") }, false},
		{"unknown option", "simple", set(closedID, "nenhuma"), false},
		{"option label instead of value", "simple", set(closedID, questions[0].Options[0].Label), false},
		{"option of another question", "simple", set(closedID, questions[1].Options[0].Value), false},
		{"empty multiple choice", "simple", set(closedID, ""), false},
		{"likert 1", "detailed", set(likertID, "1"), true},
		{"likert 5", "detailed", set(likertID, "5"), true},
		{"likert 0", "detailed", set(likertID, "0"), false},
		{"likert 6", "detailed", set(likertID, "6"), false},
		{"likert fraction", "detailed", set(likertID, "4.5"), false},
		{"likert NaN", "detailed", set(likertID, "NaN"), false},
		{"empty likert", "detailed", set(likertID, ""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ai := &stubAnalyzer{provider: "gemini", result: &AIResult{
				ApproachScores: scoresJSON(t, approachOrder, 50, nil),
				FieldScores:    scoresJSON(t, fieldOrder, 50, nil),
			}}
			svc, store := newSessionService(ai)
			sess, _ := svc.CreateSession(nil, tt.qType)
			inputs := validAnswers(tt.qType)
			if tt.mutate != nil {
				inputs = tt.mutate(inputs)
			}

			_, err := svc.SubmitResponses(sess.ID, inputs)
			if tt.valid {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidResponses) {
				t.Fatalf("err = %v, want ErrInvalidResponses", err)
			}
			if saved, _ := store.Responses().FindBySessionID(sess.ID); len(saved) != 0 || ai.calls != 0 {
				t.Errorf("invalid submission stored %d answers and called the AI %d times", len(saved), ai.calls)
			}
		})
	}
}

// A finished session is refused before the AI is called, whatever is sent.
func TestSubmitResponses_ResultExists(t *testing.T) {
	ai := &stubAnalyzer{result: &AIResult{}, provider: "gemini"}
	svc, _ := newSessionService(ai)
	sess, _ := svc.CreateSession(nil, "detailed")
	if _, err := svc.SubmitResponses(sess.ID, validAnswers("detailed")); err != nil {
		t.Fatal(err)
	}

	for _, inputs := range [][]SubmitResponseInput{validAnswers("detailed"), nil} {
		if _, err := svc.SubmitResponses(sess.ID, inputs); !errors.Is(err, ErrResultExists) {
			t.Errorf("err = %v, want ErrResultExists", err)
		}
	}
	if ai.calls != 1 {
		t.Errorf("AI called %d times, want 1", ai.calls)
	}
}

// After an AI failure the session can be submitted again, and the new answers
// replace the previous ones.
func TestSubmitResponses_RetryReplacesAnswers(t *testing.T) {
	ai := &stubAnalyzer{err: errors.New("all AI providers failed")}
	svc, store := newSessionService(ai)
	sess, _ := svc.CreateSession(nil, "detailed")
	other, _ := svc.CreateSession(nil, "detailed")
	if _, err := svc.SubmitResponses(other.ID, validAnswers("detailed")); !errors.Is(err, ErrAIAnalysisFailed) {
		t.Fatalf("err = %v, want ErrAIAnalysisFailed", err)
	}
	if _, err := svc.SubmitResponses(sess.ID, validAnswers("detailed")); !errors.Is(err, ErrAIAnalysisFailed) {
		t.Fatalf("err = %v, want ErrAIAnalysisFailed", err)
	}

	ai.err, ai.result = nil, &AIResult{}
	retry := validAnswers("detailed")
	retry[0].AnswerValue = "5"
	if _, err := svc.SubmitResponses(sess.ID, retry); err != nil {
		t.Fatalf("retry: %v", err)
	}

	saved, _ := store.Responses().FindBySessionID(sess.ID)
	if len(saved) != len(retry) {
		t.Errorf("got %d stored answers, want %d", len(saved), len(retry))
	}
	if saved[0].QuestionID != retry[0].QuestionID || saved[0].AnswerValue != "5" {
		t.Errorf("first answer = %+v, want the one from the retry", saved[0])
	}
	if untouched, _ := store.Responses().FindBySessionID(other.ID); len(untouched) != len(retry) {
		t.Errorf("another session was left with %d answers, want %d", len(untouched), len(retry))
	}
}

// While one submission waits for the AI, others for the same session are
// refused and other sessions go through.
func TestSubmitResponses_OneSubmissionAtATime(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	svc, _ := newSessionService(analyzerFunc(func() (*AIResult, string, error) {
		// Only the two expected calls wait, so an extra one fails the test
		// instead of hanging it.
		if calls.Add(1) <= 2 {
			entered <- struct{}{}
			<-release
		}
		return &AIResult{}, "gemini", nil
	}))
	first, _ := svc.CreateSession(nil, "detailed")
	second, _ := svc.CreateSession(nil, "detailed")

	errs := make(chan error, 2)
	for _, id := range []uuid.UUID{first.ID, second.ID} {
		go func() {
			_, err := svc.SubmitResponses(id, validAnswers("detailed"))
			errs <- err
		}()
	}
	<-entered
	<-entered

	if _, err := svc.SubmitResponses(first.ID, validAnswers("detailed")); !errors.Is(err, ErrSubmissionInProgress) {
		t.Errorf("err = %v, want ErrSubmissionInProgress", err)
	}

	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("submission failed: %v", err)
		}
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("AI called %d times for two sessions, want 2", got)
	}
	if _, err := svc.SubmitResponses(first.ID, validAnswers("detailed")); !errors.Is(err, ErrResultExists) {
		t.Errorf("err after completion = %v, want ErrResultExists", err)
	}
}

func TestSubmitResponses_ParallelBurstCallsAIOnce(t *testing.T) {
	var calls atomic.Int32
	svc, store := newSessionService(analyzerFunc(func() (*AIResult, string, error) {
		calls.Add(1)
		return &AIResult{}, "gemini", nil
	}))
	sess, _ := svc.CreateSession(nil, "detailed")

	const parallel = 50
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		start     = make(chan struct{})
	)
	for range parallel {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.SubmitResponses(sess.ID, validAnswers("detailed"))
			switch {
			case err == nil:
				succeeded.Add(1)
			case !errors.Is(err, ErrSubmissionInProgress) && !errors.Is(err, ErrResultExists):
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if calls.Load() != 1 || succeeded.Load() != 1 {
		t.Errorf("AI calls = %d, successes = %d, want 1 and 1", calls.Load(), succeeded.Load())
	}
	if saved, _ := store.Responses().FindBySessionID(sess.ID); len(saved) != len(detailedQuestions) {
		t.Errorf("got %d stored answers, want %d", len(saved), len(detailedQuestions))
	}
}

func TestSubmitResponses_Errors(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*SessionService, *memrepo.Store, *stubAnalyzer) uuid.UUID
		inputs  []SubmitResponseInput
		wantErr string
		wantIs  error // nil = none of the sentinels
	}{
		{
			name:    "unknown session",
			setup:   func(*SessionService, *memrepo.Store, *stubAnalyzer) uuid.UUID { return uuid.New() },
			wantErr: "session not found",
			wantIs:  ErrSessionNotFound,
		},
		{
			name: "session lookup fails",
			setup: func(_ *SessionService, store *memrepo.Store, _ *stubAnalyzer) uuid.UUID {
				store.FindSessionErr = errors.New("db down")
				return uuid.New()
			},
			wantErr: "failed to fetch session: db down",
		},
		{
			name: "question from another questionnaire",
			setup: func(svc *SessionService, _ *memrepo.Store, _ *stubAnalyzer) uuid.UUID {
				s, _ := svc.CreateSession(nil, "simple")
				return s.ID
			},
			inputs:  []SubmitResponseInput{{QuestionID: detailedQuestions[0].ID, AnswerValue: "5"}},
			wantErr: "unknown or repeated question_id",
			wantIs:  ErrInvalidResponses,
		},
		{
			name: "result lookup fails",
			setup: func(svc *SessionService, store *memrepo.Store, _ *stubAnalyzer) uuid.UUID {
				store.ResultExistsErr = errors.New("db down")
				s, _ := svc.CreateSession(nil, "detailed")
				return s.ID
			},
			inputs:  validAnswers("detailed"),
			wantErr: "failed to look up result: db down",
		},
		{
			name: "answers cannot be saved",
			setup: func(svc *SessionService, store *memrepo.Store, _ *stubAnalyzer) uuid.UUID {
				store.ReplaceResponsesErr = errors.New("db down")
				s, _ := svc.CreateSession(nil, "detailed")
				return s.ID
			},
			inputs:  validAnswers("detailed"),
			wantErr: "failed to save responses: db down",
		},
		{
			name: "AI failure",
			setup: func(svc *SessionService, _ *memrepo.Store, ai *stubAnalyzer) uuid.UUID {
				ai.err = errors.New("all AI providers failed")
				s, _ := svc.CreateSession(nil, "detailed")
				return s.ID
			},
			inputs:  validAnswers("detailed"),
			wantErr: "AI analysis failed",
			wantIs:  ErrAIAnalysisFailed,
		},
		{
			name: "result cannot be saved",
			setup: func(svc *SessionService, store *memrepo.Store, ai *stubAnalyzer) uuid.UUID {
				ai.result = &AIResult{}
				store.CreateResultErr = errors.New("db down")
				s, _ := svc.CreateSession(nil, "detailed")
				return s.ID
			},
			inputs:  validAnswers("detailed"),
			wantErr: "failed to save result",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ai := &stubAnalyzer{}
			svc, store := newSessionService(ai)
			id := tt.setup(svc, store, ai)
			_, err := svc.SubmitResponses(id, tt.inputs)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
			for _, sentinel := range []error{ErrSessionNotFound, ErrInvalidResponses, ErrAIAnalysisFailed} {
				if got, want := errors.Is(err, sentinel), sentinel == tt.wantIs; got != want {
					t.Errorf("errors.Is(%v, %q) = %v, want %v", err, sentinel, got, want)
				}
			}
		})
	}
}

func TestClaimSession(t *testing.T) {
	svc, store := newSessionService(&stubAnalyzer{})
	alice, bob := uuid.New(), uuid.New()

	anon, _ := svc.CreateSession(nil, "simple")
	owned, _ := svc.CreateSession(&alice, "simple")

	tests := []struct {
		name    string
		session uuid.UUID
		user    uuid.UUID
		wantErr bool
	}{
		{"anonymous session is claimed", anon.ID, bob, false},
		{"second claim is rejected", anon.ID, alice, true},
		{"owned session cannot be claimed", owned.ID, bob, true},
		{"unknown session", uuid.New(), bob, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := svc.ClaimSession(tt.session, tt.user)
			if errors.Is(err, ErrSessionNotClaimable) != tt.wantErr || (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want ErrSessionNotClaimable: %v", err, tt.wantErr)
			}
		})
	}

	store.ClaimErr = errors.New("db down")
	if err := svc.ClaimSession(anon.ID, alice); err == nil || errors.Is(err, ErrSessionNotClaimable) {
		t.Errorf("repository failure: err = %v, want an error other than ErrSessionNotClaimable", err)
	}

	got, _ := svc.GetSession(anon.ID)
	if got.UserID == nil || *got.UserID != bob {
		t.Errorf("anonymous session owner = %v, want %v", got.UserID, bob)
	}
}

func TestGetUserHistory_OnlyCompletedOwnSessions(t *testing.T) {
	ai := &stubAnalyzer{result: &AIResult{}, provider: "gemini"}
	svc, _ := newSessionService(ai)
	alice, bob := uuid.New(), uuid.New()
	answer := validAnswers("detailed")

	done, _ := svc.CreateSession(&alice, "detailed")
	if _, err := svc.SubmitResponses(done.ID, answer); err != nil {
		t.Fatal(err)
	}
	_, _ = svc.CreateSession(&alice, "detailed") // abandoned, no result
	other, _ := svc.CreateSession(&bob, "detailed")
	if _, err := svc.SubmitResponses(other.ID, answer); err != nil {
		t.Fatal(err)
	}

	history, err := svc.GetUserHistory(alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].ID != done.ID {
		t.Fatalf("history = %+v, want only session %s", history, done.ID)
	}
}

func mustUnmarshal(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
}
