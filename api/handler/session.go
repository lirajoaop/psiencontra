package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/config"
	"github.com/joaop/psiencontra/api/service"
)

func CreateSession(c *gin.Context) {
	var userID *uuid.UUID
	if id, ok := UserIDFromContext(c); ok {
		userID = &id
	}

	var req struct {
		QuestionnaireType string `json:"questionnaire_type"`
	}
	// Body is optional — default to "simple" if missing or unparseable.
	_ = c.ShouldBindJSON(&req)

	session, err := SessionSvc.CreateSession(userID, req.QuestionnaireType)
	if errors.Is(err, service.ErrUnknownQuestionnaire) {
		sendError(c, http.StatusBadRequest, "unknown questionnaire type")
		return
	}
	if err != nil {
		config.Log.Error.Printf("create session failed: %v", err)
		sendError(c, http.StatusInternalServerError, "failed to create session")
		return
	}
	sendSuccess(c, gin.H{"id": session.ID})
}

func SubmitResponses(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		sendError(c, http.StatusBadRequest, "invalid session id")
		return
	}

	var req SubmitResponsesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		sendError(c, http.StatusBadRequest, "invalid request body")
		return
	}

	const maxAnswerLen = 500
	var inputs []service.SubmitResponseInput
	for _, r := range req.Responses {
		if len([]rune(r.AnswerValue)) > maxAnswerLen {
			sendError(c, http.StatusBadRequest, "answer exceeds 500 character limit")
			return
		}
		inputs = append(inputs, service.SubmitResponseInput{
			QuestionID:  r.QuestionID,
			AnswerValue: r.AnswerValue,
		})
	}

	result, err := SessionSvc.SubmitResponses(id, inputs)
	if err != nil {
		sendSubmitError(c, err)
		return
	}

	sendSuccess(c, result)
}

// sendSubmitError maps a submission failure to a stable public message. Server
// side failures are logged with their cause.
func sendSubmitError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrSessionNotFound):
		sendError(c, http.StatusNotFound, "session not found")
	case errors.Is(err, service.ErrInvalidResponses):
		sendError(c, http.StatusBadRequest, "invalid responses")
	case errors.Is(err, service.ErrResultExists):
		sendError(c, http.StatusConflict, "session already has a result")
	case errors.Is(err, service.ErrSubmissionInProgress):
		sendError(c, http.StatusConflict, "submission already in progress")
	case errors.Is(err, service.ErrAIAnalysisFailed):
		config.Log.Error.Printf("submit responses failed: %v", err)
		sendError(c, http.StatusBadGateway, "AI analysis failed")
	default:
		config.Log.Error.Printf("submit responses failed: %v", err)
		sendError(c, http.StatusInternalServerError, "failed to process responses")
	}
}

func GetUserHistory(c *gin.Context) {
	userID, ok := UserIDFromContext(c)
	if !ok {
		sendError(c, http.StatusUnauthorized, "unauthorized")
		return
	}

	sessions, err := SessionSvc.GetUserHistory(userID)
	if err != nil {
		sendError(c, http.StatusInternalServerError, "failed to fetch history")
		return
	}

	// Slim DTO: preview cards only need the top-ranking approach/field, which
	// the frontend derives from the score maps. Skipping explanation + details
	// keeps the payload light even for users with many sessions.
	out := make([]gin.H, 0, len(sessions))
	for _, s := range sessions {
		if s.Result == nil {
			continue
		}
		out = append(out, gin.H{
			"id":                 s.ID,
			"created_at":         s.CreatedAt,
			"questionnaire_type": s.QuestionnaireType,
			"approach_scores":    s.Result.ApproachScores,
			"field_scores":       s.Result.FieldScores,
		})
	}

	sendSuccess(c, out)
}

func ClaimSession(c *gin.Context) {
	sessionID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		sendError(c, http.StatusBadRequest, "invalid session id")
		return
	}

	userID, ok := UserIDFromContext(c)
	if !ok {
		sendError(c, http.StatusUnauthorized, "unauthorized")
		return
	}

	if err := SessionSvc.ClaimSession(sessionID, userID); err != nil {
		if errors.Is(err, service.ErrSessionNotClaimable) {
			sendError(c, http.StatusConflict, "session not found or already claimed")
			return
		}
		config.Log.Error.Printf("claim session failed: %v", err)
		sendError(c, http.StatusInternalServerError, "failed to claim session")
		return
	}

	sendSuccess(c, gin.H{"claimed": true})
}

func GetResult(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		sendError(c, http.StatusBadRequest, "invalid session id")
		return
	}

	result, err := SessionSvc.GetResult(id)
	if err != nil {
		sendError(c, http.StatusNotFound, "result not found")
		return
	}

	questionnaireType := "simple"
	if session, err := SessionSvc.GetSession(id); err == nil && session != nil {
		questionnaireType = session.QuestionnaireType
	}

	sendSuccess(c, gin.H{
		"id":                 result.ID,
		"session_id":         result.SessionID,
		"approach_scores":    result.ApproachScores,
		"field_scores":       result.FieldScores,
		"explanation":        result.Explanation,
		"approach_details":   result.ApproachDetails,
		"field_details":      result.FieldDetails,
		"ai_provider":        result.AIProvider,
		"questionnaire_type": questionnaireType,
	})
}
