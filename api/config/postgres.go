package config

import (
	"log"
	"os"
	"time"

	"github.com/joaop/psiencontra/api/schemas"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newGormLogger logs slow and failed queries without their bound values, which
// include answers and e-mails.
func newGormLogger(w logger.Writer) logger.Interface {
	return logger.New(w, logger.Config{
		SlowThreshold:        200 * time.Millisecond,
		LogLevel:             logger.Warn,
		ParameterizedQueries: true,
		Colorful:             true,
	})
}

func NewDB(dsn string) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: newGormLogger(log.New(os.Stdout, "\r\n", log.LstdFlags)),
	})
	if err != nil {
		return nil, err
	}

	if err := db.AutoMigrate(
		&schemas.User{},
		&schemas.Session{},
		&schemas.Response{},
		&schemas.Result{},
	); err != nil {
		return nil, err
	}

	return db, nil
}
