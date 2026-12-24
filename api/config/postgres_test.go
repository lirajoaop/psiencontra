package config

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/schemas"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// brokenPool is a connection pool where every statement fails.
type brokenPool struct{}

var errBrokenPool = errors.New("connection refused")

func (brokenPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errBrokenPool
}

func (brokenPool) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, errBrokenPool
}

func (brokenPool) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errBrokenPool
}

func (brokenPool) QueryRowContext(context.Context, string, ...any) *sql.Row { return nil }

// A failed insert is logged with its SQL and cause, but without the answer.
func TestGormLogger_OmitsBoundValues(t *testing.T) {
	var buf bytes.Buffer
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: brokenPool{}}), &gorm.Config{
		Logger:               newGormLogger(log.New(&buf, "", 0)),
		DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	err = db.Create(&schemas.Response{SessionID: uuid.New(), AnswerValue: "secret-answer"}).Error
	if !errors.Is(err, errBrokenPool) {
		t.Fatalf("err = %v, want %v", err, errBrokenPool)
	}

	logged := buf.String()
	for _, want := range []string{"INSERT INTO", errBrokenPool.Error()} {
		if !strings.Contains(logged, want) {
			t.Errorf("log = %q, want containing %q", logged, want)
		}
	}
	if strings.Contains(logged, "secret-answer") {
		t.Errorf("log leaks the answer: %s", logged)
	}
}
