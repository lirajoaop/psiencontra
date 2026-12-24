package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/repository"
	"github.com/joaop/psiencontra/api/schemas"
)

// Sentinel errors let handlers pick a status and a public message without
// exposing the wrapped cause.
var (
	ErrUnknownQuestionnaire = errors.New("unknown questionnaire type")
	ErrSessionNotFound      = errors.New("session not found")
	ErrSessionNotClaimable  = errors.New("session not found or already claimed")
	ErrInvalidResponses     = errors.New("invalid responses")
	ErrResultExists         = errors.New("session already has a result")
	ErrSubmissionInProgress = errors.New("submission already in progress")
	ErrAIAnalysisFailed     = errors.New("AI analysis failed")
)

// SessionRepository is the subset of repository.SessionRepo that
// SessionService needs. Interfaces let tests use in-memory fakes.
type SessionRepository interface {
	Create(*schemas.Session) error
	FindByID(uuid.UUID) (*schemas.Session, error)
	ClaimAnonymous(sessionID, userID uuid.UUID) (int64, error)
	FindCompletedByUserID(uuid.UUID) ([]schemas.Session, error)
}

// ResponseRepository is the subset of repository.ResponseRepo that
// SessionService needs.
type ResponseRepository interface {
	ReplaceForSession(sessionID uuid.UUID, responses []schemas.Response) error
	FindBySessionID(uuid.UUID) ([]schemas.Response, error)
}

// ResultRepository is the subset of repository.ResultRepo that
// SessionService needs.
type ResultRepository interface {
	Create(*schemas.Result) error
	FindBySessionID(uuid.UUID) (*schemas.Result, error)
	ExistsForSession(uuid.UUID) (bool, error)
}

// Analyzer turns a prompt into an AIResult accepted by check, returning the
// name of the provider that answered. Implemented by AIService.
type Analyzer interface {
	Analyze(prompt string, check ResultCheck) (*AIResult, string, error)
}

type SessionService struct {
	sessionRepo  SessionRepository
	responseRepo ResponseRepository
	resultRepo   ResultRepository
	questionSvc  *QuestionService
	aiSvc        Analyzer

	// inFlight holds the IDs of the sessions being submitted. It only covers
	// this process: more than one API instance would need a shared lock.
	inFlight sync.Map
}

func NewSessionService(
	sessionRepo SessionRepository,
	responseRepo ResponseRepository,
	resultRepo ResultRepository,
	questionSvc *QuestionService,
	aiSvc Analyzer,
) *SessionService {
	return &SessionService{
		sessionRepo:  sessionRepo,
		responseRepo: responseRepo,
		resultRepo:   resultRepo,
		questionSvc:  questionSvc,
		aiSvc:        aiSvc,
	}
}

// CreateSession starts a session. An empty type means the simple
// questionnaire; an unknown one returns ErrUnknownQuestionnaire.
func (s *SessionService) CreateSession(userID *uuid.UUID, questionnaireType string) (*schemas.Session, error) {
	switch questionnaireType {
	case "":
		questionnaireType = QuestionnaireSimple
	case QuestionnaireSimple, QuestionnaireDetailed:
	default:
		return nil, ErrUnknownQuestionnaire
	}
	session := &schemas.Session{UserID: userID, QuestionnaireType: questionnaireType}
	if err := s.sessionRepo.Create(session); err != nil {
		return nil, err
	}
	return session, nil
}

type SubmitResponseInput struct {
	QuestionID  int    `json:"question_id"`
	AnswerValue string `json:"answer_value"`
}

// SubmitResponses stores the answers of a session and generates its result. A
// session gets a single result and a single submission at a time; after a
// failure it can be submitted again, replacing the previous answers.
func (s *SessionService) SubmitResponses(sessionID uuid.UUID, inputs []SubmitResponseInput) (*schemas.Result, error) {
	session, err := s.sessionRepo.FindByID(sessionID)
	if repository.IsNotFound(err) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to fetch session: %w", err)
	}

	if _, busy := s.inFlight.LoadOrStore(session.ID, struct{}{}); busy {
		return nil, ErrSubmissionInProgress
	}
	defer s.inFlight.Delete(session.ID)

	exists, err := s.resultRepo.ExistsForSession(session.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to look up result: %w", err)
	}
	if exists {
		return nil, ErrResultExists
	}

	questions := s.questionSvc.GetByType(session.QuestionnaireType)
	responses, err := buildResponses(session.ID, questions, inputs)
	if err != nil {
		return nil, err
	}

	if err := s.responseRepo.ReplaceForSession(session.ID, responses); err != nil {
		return nil, fmt.Errorf("failed to save responses: %w", err)
	}

	savedResponses, err := s.responseRepo.FindBySessionID(session.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch responses: %w", err)
	}

	var (
		prompt         string
		check          ResultCheck
		approachScores map[string]float64
		fieldScores    map[string]float64
	)
	if session.QuestionnaireType == QuestionnaireDetailed {
		// Detailed questionnaire: scores are computed deterministically via
		// ipsative normalization. The AI is only asked to write descriptions
		// and the summary — it does NOT score the Likert items.
		approachScores, fieldScores = ComputeIpsativeScores(savedResponses, questions)
		prompt = BuildDetailedPrompt(approachScores, fieldScores)
	} else {
		// Simple questionnaire: the AI scores the answers, so a provider only
		// succeeds when every score is valid.
		prompt = BuildPrompt(savedResponses)
		check = func(r *AIResult) (err error) {
			approachScores, fieldScores, err = parseAIScores(r)
			return err
		}
	}
	aiResult, provider, err := s.aiSvc.Analyze(prompt, check)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAIAnalysisFailed, err)
	}

	// Only the canonical scores (computed or validated above) are stored. The
	// details are rebuilt from them, so they carry no other key and no score
	// that disagrees with the ranking.
	approachScoresJSON, err := json.Marshal(approachScores)
	if err != nil {
		return nil, fmt.Errorf("failed to encode approach scores: %w", err)
	}
	fieldScoresJSON, err := json.Marshal(fieldScores)
	if err != nil {
		return nil, fmt.Errorf("failed to encode field scores: %w", err)
	}
	approachDetails, _ := json.Marshal(aiResult.ApproachDetails)
	fieldDetails, _ := json.Marshal(aiResult.FieldDetails)
	approachDetails = overrideDetailScores(approachDetails, approachScores)
	fieldDetails = overrideDetailScores(fieldDetails, fieldScores)

	result := &schemas.Result{
		SessionID:       session.ID,
		ApproachScores:  approachScoresJSON,
		FieldScores:     fieldScoresJSON,
		Explanation:     removeNUL(aiResult.Summary),
		ApproachDetails: approachDetails,
		FieldDetails:    fieldDetails,
		AIProvider:      provider,
	}

	if err := s.resultRepo.Create(result); err != nil {
		return nil, fmt.Errorf("failed to save result: %w", err)
	}

	return result, nil
}

// buildResponses turns the submitted answers into rows. It requires exactly one
// answer per question, and closed questions only take the value of one of their
// options. Open-ended answers may be empty.
func buildResponses(sessionID uuid.UUID, questions []Question, inputs []SubmitResponseInput) ([]schemas.Response, error) {
	pending := make(map[int]Question, len(questions))
	for _, q := range questions {
		pending[q.ID] = q
	}

	responses := make([]schemas.Response, 0, len(questions))
	for _, input := range inputs {
		q, ok := pending[input.QuestionID]
		if !ok {
			return nil, fmt.Errorf("%w: unknown or repeated question_id %d", ErrInvalidResponses, input.QuestionID)
		}
		delete(pending, q.ID)

		if !q.accepts(input.AnswerValue) {
			return nil, fmt.Errorf("%w: answer not allowed for question_id %d", ErrInvalidResponses, q.ID)
		}
		responses = append(responses, schemas.Response{
			SessionID:    sessionID,
			QuestionID:   q.ID,
			QuestionText: q.Text,
			AnswerType:   q.Type,
			AnswerValue:  input.AnswerValue,
		})
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("%w: %d questions without an answer", ErrInvalidResponses, len(pending))
	}
	return responses, nil
}

func (s *SessionService) GetResult(sessionID uuid.UUID) (*schemas.Result, error) {
	return s.resultRepo.FindBySessionID(sessionID)
}

func (s *SessionService) GetSession(sessionID uuid.UUID) (*schemas.Session, error) {
	return s.sessionRepo.FindByID(sessionID)
}

// ClaimSession associates an anonymous session with the given user.
// Returns ErrSessionNotClaimable when the session does not exist or already
// has an owner.
func (s *SessionService) ClaimSession(sessionID, userID uuid.UUID) error {
	n, err := s.sessionRepo.ClaimAnonymous(sessionID, userID)
	if err != nil {
		return fmt.Errorf("failed to claim session: %w", err)
	}
	if n == 0 {
		return ErrSessionNotClaimable
	}
	return nil
}

func (s *SessionService) GetUserHistory(userID uuid.UUID) ([]schemas.Session, error) {
	return s.sessionRepo.FindCompletedByUserID(userID)
}
