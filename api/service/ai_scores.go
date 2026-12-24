package service

import (
	"encoding/json"
	"errors"
	"fmt"
)

// scoreTolerance is how far outside 0-100 an AI score can be and still be
// clamped instead of rejected.
const scoreTolerance = 5

// parseAIScores reads the scores the AI gave for the simple questionnaire.
// Every known approach and field must have one; unknown keys are ignored.
func parseAIScores(r *AIResult) (approaches, fields map[string]float64, err error) {
	if approaches, err = parseScores(r.ApproachScores, approachOrder); err != nil {
		return nil, nil, fmt.Errorf("invalid approach_scores: %w", err)
	}
	if fields, err = parseScores(r.FieldScores, fieldOrder); err != nil {
		return nil, nil, fmt.Errorf("invalid field_scores: %w", err)
	}
	return approaches, fields, nil
}

func parseScores(raw json.RawMessage, keys []string) (map[string]float64, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, errors.New("not an object")
	}
	scores := make(map[string]float64, len(keys))
	for _, key := range keys {
		score, ok := parseScore(values[key])
		if !ok {
			return nil, fmt.Errorf("missing or invalid score for %s", key)
		}
		scores[key] = score
	}
	return scores, nil
}

// parseScore accepts a JSON number, or a string holding one, and clamps slight
// overshoots to 0-100.
func parseScore(raw json.RawMessage) (float64, bool) {
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, false
	}
	score, err := number.Float64()
	if err != nil || score < -scoreTolerance || score > 100+scoreTolerance {
		return 0, false
	}
	return min(max(score, 0), 100), true
}
