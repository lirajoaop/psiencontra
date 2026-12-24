package service

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/repository"
	"github.com/joaop/psiencontra/api/schemas"
)

// Sentinel errors let handlers pick a status and a public message without
// exposing the wrapped cause.
var (
	ErrSessionNotFound     = errors.New("session not found")
	ErrSessionNotClaimable = errors.New("session not found or already claimed")
	ErrInvalidResponses    = errors.New("invalid responses")
	ErrAIAnalysisFailed    = errors.New("AI analysis failed")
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
	CreateBatch([]schemas.Response) error
	FindBySessionID(uuid.UUID) ([]schemas.Response, error)
}

// ResultRepository is the subset of repository.ResultRepo that
// SessionService needs.
type ResultRepository interface {
	Create(*schemas.Result) error
	FindBySessionID(uuid.UUID) (*schemas.Result, error)
}

// Analyzer turns a prompt into an AIResult, returning the name of the
// provider that answered. Implemented by AIService.
type Analyzer interface {
	Analyze(prompt string) (*AIResult, string, error)
}

type SessionService struct {
	sessionRepo  SessionRepository
	responseRepo ResponseRepository
	resultRepo   ResultRepository
	questionSvc  *QuestionService
	aiSvc        Analyzer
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

func (s *SessionService) CreateSession(userID *uuid.UUID, questionnaireType string) (*schemas.Session, error) {
	if questionnaireType == "" {
		questionnaireType = "simple"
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

func (s *SessionService) SubmitResponses(sessionID uuid.UUID, inputs []SubmitResponseInput) (*schemas.Result, error) {
	session, err := s.sessionRepo.FindByID(sessionID)
	if repository.IsNotFound(err) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to fetch session: %w", err)
	}

	questions := s.questionSvc.GetByType(session.QuestionnaireType)
	questionMap := make(map[int]Question)
	for _, q := range questions {
		questionMap[q.ID] = q
	}

	var responses []schemas.Response
	for _, input := range inputs {
		q, ok := questionMap[input.QuestionID]
		if !ok {
			return nil, fmt.Errorf("%w: unknown question_id %d", ErrInvalidResponses, input.QuestionID)
		}

		responses = append(responses, schemas.Response{
			SessionID:    session.ID,
			QuestionID:   input.QuestionID,
			QuestionText: q.Text,
			AnswerType:   q.Type,
			AnswerValue:  input.AnswerValue,
		})
	}

	if err := s.responseRepo.CreateBatch(responses); err != nil {
		return nil, fmt.Errorf("failed to save responses: %w", err)
	}

	savedResponses, err := s.responseRepo.FindBySessionID(session.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch responses: %w", err)
	}

	var (
		prompt              string
		deterministicScores bool
		approachScores      map[string]float64
		fieldScores         map[string]float64
	)
	if session.QuestionnaireType == "detailed" {
		// Detailed questionnaire: scores are computed deterministically via
		// ipsative normalization. The AI is only asked to write descriptions
		// and the summary — it does NOT score the Likert items.
		approachScores, fieldScores = ComputeIpsativeScores(savedResponses, questions)
		prompt = BuildDetailedPrompt(approachScores, fieldScores)
		deterministicScores = true
	} else {
		prompt = BuildPrompt(savedResponses)
	}
	aiResult, provider, err := s.aiSvc.Analyze(prompt)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAIAnalysisFailed, err)
	}

	approachScoresJSON := aiResult.ApproachScores
	fieldScoresJSON := aiResult.FieldScores
	approachDetails, _ := json.Marshal(aiResult.ApproachDetails)
	fieldDetails, _ := json.Marshal(aiResult.FieldDetails)

	if deterministicScores {
		// Safety net: override whatever the AI returned with our canonical
		// deterministic scores. Also rewrite the "score" field inside
		// approach_details / field_details so the UI doesn't show a score
		// that disagrees with the ranking.
		if b, err := json.Marshal(approachScores); err == nil {
			approachScoresJSON = b
		}
		if b, err := json.Marshal(fieldScores); err == nil {
			fieldScoresJSON = b
		}
		approachDetails = overrideDetailScores(approachDetails, approachScores)
		fieldDetails = overrideDetailScores(fieldDetails, fieldScores)
	}

	result := &schemas.Result{
		SessionID:       session.ID,
		ApproachScores:  approachScoresJSON,
		FieldScores:     fieldScoresJSON,
		Explanation:     aiResult.Summary,
		ApproachDetails: approachDetails,
		FieldDetails:    fieldDetails,
		AIProvider:      provider,
	}

	if err := s.resultRepo.Create(result); err != nil {
		return nil, fmt.Errorf("failed to save result: %w", err)
	}

	return result, nil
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
