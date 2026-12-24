package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/schemas"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// recorder is a database/sql driver that records the statements it receives
// instead of running them. Statements starting with failOn return an error.
type recorder struct {
	log    []string
	failOn string
}

var errRecorder = errors.New("statement failed")

func (r *recorder) record(query string) error {
	r.log = append(r.log, query)
	if r.failOn != "" && strings.HasPrefix(query, r.failOn) {
		return errRecorder
	}
	return nil
}

func (r *recorder) Connect(context.Context) (driver.Conn, error) { return r, nil }
func (r *recorder) Driver() driver.Driver                        { return nil }
func (r *recorder) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("not supported") }
func (r *recorder) Close() error                                 { return nil }
func (r *recorder) Begin() (driver.Tx, error)                    { return r, r.record("BEGIN") }
func (r *recorder) Commit() error                                { return r.record("COMMIT") }
func (r *recorder) Rollback() error                              { return r.record("ROLLBACK") }

func (r *recorder) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), r.record(query)
}

func (r *recorder) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return noRows{}, r.record(query)
}

type noRows struct{}

func (noRows) Columns() []string         { return []string{"id"} }
func (noRows) Close() error              { return nil }
func (noRows) Next([]driver.Value) error { return io.EOF }

func newRecordedDB(t *testing.T, rec *recorder) *gorm.DB {
	t.Helper()
	conn := sql.OpenDB(rec)
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// The old answers are deleted, not just marked as deleted, in the same
// transaction that inserts the new ones.
func TestReplaceForSession(t *testing.T) {
	const (
		del    = `DELETE FROM "responses" WHERE session_id = $1`
		insert = `INSERT INTO "responses"`
	)
	tests := []struct {
		name   string
		failOn string
		want   []string // prefixes of the statements, in order
	}{
		{"success", "", []string{"BEGIN", del, insert, "COMMIT"}},
		{"delete fails", "DELETE", []string{"BEGIN", del, "ROLLBACK"}},
		{"insert fails", "INSERT", []string{"BEGIN", del, insert, "ROLLBACK"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recorder{failOn: tt.failOn}
			repo := NewResponseRepo(newRecordedDB(t, rec))
			id := uuid.New()

			err := repo.ReplaceForSession(id, []schemas.Response{{SessionID: id, QuestionID: 1}, {SessionID: id, QuestionID: 2}})
			if errors.Is(err, errRecorder) != (tt.failOn != "") {
				t.Errorf("err = %v, failOn %q", err, tt.failOn)
			}
			if !slices.EqualFunc(rec.log, tt.want, strings.HasPrefix) {
				t.Errorf("statements = %q, want %q", rec.log, tt.want)
			}
		})
	}
}
