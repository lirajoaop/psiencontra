package repository

import (
	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/schemas"
	"gorm.io/gorm"
)

type ResponseRepo struct {
	DB *gorm.DB
}

func NewResponseRepo(db *gorm.DB) *ResponseRepo {
	return &ResponseRepo{DB: db}
}

// ReplaceForSession swaps every stored answer of a session for the given ones
// in a single transaction. The previous answers are deleted for good.
func (r *ResponseRepo) ReplaceForSession(sessionID uuid.UUID, responses []schemas.Response) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().Where("session_id = ?", sessionID).Delete(&schemas.Response{}).Error; err != nil {
			return err
		}
		return tx.Create(&responses).Error
	})
}

func (r *ResponseRepo) FindBySessionID(sessionID uuid.UUID) ([]schemas.Response, error) {
	var responses []schemas.Response
	err := r.DB.Where("session_id = ?", sessionID).Order("question_id").Find(&responses).Error
	return responses, err
}
