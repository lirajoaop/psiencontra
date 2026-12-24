package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseAIScores(t *testing.T) {
	valid := scoresJSON(t, approachOrder, 50, nil)
	with := func(score any) json.RawMessage {
		return scoresJSON(t, approachOrder, 50, map[string]any{"tcc": score})
	}

	tests := []struct {
		name     string
		approach json.RawMessage
		field    json.RawMessage // nil = valid
		wantTCC  float64
		wantErr  string
	}{
		{name: "integers", approach: valid, wantTCC: 50},
		{name: "fraction", approach: with(72.5), wantTCC: 72.5},
		{name: "limits", approach: with(100), wantTCC: 100},
		{name: "zero", approach: with(0), wantTCC: 0},
		{name: "number inside a string", approach: with("85"), wantTCC: 85},
		{name: "slightly above is clamped", approach: with(101), wantTCC: 100},
		{name: "slightly below is clamped", approach: with(-1), wantTCC: 0},
		{name: "far above", approach: with(850), wantErr: "invalid approach_scores: missing or invalid score for tcc"},
		{name: "far below", approach: with(-40), wantErr: "score for tcc"},
		{name: "overflow", approach: with(json.RawMessage(`1e999`)), wantErr: "score for tcc"},
		{name: "NaN in a string", approach: with("NaN"), wantErr: "score for tcc"},
		{name: "infinity in a string", approach: with("Inf"), wantErr: "score for tcc"},
		{name: "text", approach: with("alto"), wantErr: "score for tcc"},
		{name: "null score", approach: with(json.RawMessage(`null`)), wantErr: "score for tcc"},
		{name: "nested object", approach: with(map[string]int{"score": 80}), wantErr: "score for tcc"},
		{name: "missing key", approach: with(nil), wantErr: "score for tcc"},
		{name: "unknown key is ignored", approach: scoresJSON(t, approachOrder, 50, map[string]any{"astrologia": 900}), wantTCC: 50},
		{name: "no scores", approach: nil, wantErr: "invalid approach_scores: not an object"},
		{name: "null scores", approach: json.RawMessage(`null`), wantErr: "missing or invalid score"},
		{name: "array", approach: json.RawMessage(`[1,2]`), wantErr: "not an object"},
		{name: "invalid field", approach: valid, field: json.RawMessage(`{"clinica":80}`), wantErr: "invalid field_scores: missing or invalid score for organizacional"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field := tt.field
			if field == nil {
				field = scoresJSON(t, fieldOrder, 50, nil)
			}
			approaches, fields, err := parseAIScores(&AIResult{ApproachScores: tt.approach, FieldScores: field})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				if approaches != nil || fields != nil {
					t.Errorf("got %v / %v on error, want nil", approaches, fields)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if approaches["tcc"] != tt.wantTCC {
				t.Errorf("tcc = %v, want %v", approaches["tcc"], tt.wantTCC)
			}
			if len(approaches) != len(approachOrder) || len(fields) != len(fieldOrder) {
				t.Errorf("got %d approaches and %d fields, want %d and %d",
					len(approaches), len(fields), len(approachOrder), len(fieldOrder))
			}
		})
	}
}
