package router

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/handler"
	"github.com/joaop/psiencontra/api/schemas"
)

// unsizedReader hides the length of a body, as in a chunked request.
type unsizedReader struct{ io.Reader }

func TestLimitBody_EveryPostRoute(t *testing.T) {
	id := uuid.NewString()
	paths := []string{
		"/api/v1/auth/register",
		"/api/v1/auth/login",
		"/api/v1/auth/logout",
		"/api/v1/sessions",
		"/api/v1/sessions/" + id + "/responses",
		"/api/v1/sessions/" + id + "/claim",
	}
	bodies := []struct {
		name    string
		size    int
		chunked bool
		tooBig  bool
	}{
		{"at the limit", maxBodyBytes, false, false},
		{"over the limit", maxBodyBytes + 1, false, true},
		{"over the limit without a declared length", maxBodyBytes + 1, true, true},
	}

	r, _ := newTestRouter(t)
	for i, path := range paths {
		for j, tt := range bodies {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				var body io.Reader = strings.NewReader(strings.Repeat(" ", tt.size))
				if tt.chunked {
					body = unsizedReader{body}
				}
				req := httptest.NewRequest(http.MethodPost, path, body)
				// Distinct IPs keep the rate limiters out of the way.
				req.RemoteAddr = "198.51.100." + itoa(i*len(bodies)+j+1) + ":1000"
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				if got := w.Code == http.StatusRequestEntityTooLarge; got != tt.tooBig {
					t.Fatalf("status = %d, want 413: %v", w.Code, tt.tooBig)
				}
				if !tt.tooBig {
					return
				}
				var resp map[string]string
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp["error"] != "request body too large" {
					t.Errorf("413 body = %s, want a JSON error", w.Body)
				}
			})
		}
	}
}

// Every open-ended answer with 500 characters fits, even when each one takes 12
// bytes in the request.
func TestLimitBody_AcceptsLargestSubmission(t *testing.T) {
	r, store := newTestRouter(t)
	sess := &schemas.Session{QuestionnaireType: "simple"}
	if err := store.Sessions().Create(sess); err != nil {
		t.Fatal(err)
	}

	var answers []string
	for _, q := range handler.QuestionSvc.GetAll() {
		value := strings.Repeat(`\ud83d\ude42`, 500)
		if len(q.Options) > 0 {
			value = q.Options[0].Value
		}
		answers = append(answers, `{"question_id":`+itoa(q.ID)+`,"answer_value":"`+value+`"}`)
	}
	body := `{"responses":[` + strings.Join(answers, ",") + `]}`

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID.String()+"/responses", strings.NewReader(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d for a body of %d bytes: %s", w.Code, len(body), w.Body)
	}

	saved, _ := store.Responses().FindBySessionID(sess.ID)
	if len(saved) != len(answers) || saved[2].AnswerValue != strings.Repeat("🙂", 500) {
		t.Errorf("stored %d answers, want %d with the text intact", len(saved), len(answers))
	}
}
