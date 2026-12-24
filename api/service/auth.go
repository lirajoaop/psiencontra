package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/repository"
	"github.com/joaop/psiencontra/api/schemas"
	"golang.org/x/crypto/bcrypt"
)

const (
	tokenLifetime = 7 * 24 * time.Hour
	bcryptCost    = 12
)

var (
	ErrEmailAlreadyUsed   = errors.New("email already in use")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrPasswordRequired   = errors.New("password required")
	ErrPasswordTooShort   = errors.New("password must be at least 8 characters")
	ErrEmailRequired      = errors.New("email required")
	ErrInvalidToken       = errors.New("invalid token")
	ErrGoogleMismatch     = errors.New("email linked to another google account")
)

// UserRepository is the subset of repository.UserRepo that AuthService needs.
// Defined as an interface so tests can substitute an in-memory fake without
// touching a real database.
type UserRepository interface {
	Create(*schemas.User) error
	FindByID(uuid.UUID) (*schemas.User, error)
	FindByEmail(string) (*schemas.User, error)
	FindByGoogleID(string) (*schemas.User, error)
	Update(*schemas.User) error
}

type AuthService struct {
	userRepo  UserRepository
	jwtSecret []byte
}

func NewAuthService(userRepo UserRepository, jwtSecret string) *AuthService {
	return &AuthService{
		userRepo:  userRepo,
		jwtSecret: []byte(jwtSecret),
	}
}

type Claims struct {
	UserID  uuid.UUID `json:"uid"`
	Version int       `json:"ver"`
	jwt.RegisteredClaims
}

// Register creates a new email/password user.
func (s *AuthService) Register(email, password, name string) (*schemas.User, string, error) {
	email = normalizeEmail(email)
	if email == "" {
		return nil, "", ErrEmailRequired
	}
	if len(password) < 8 {
		return nil, "", ErrPasswordTooShort
	}

	if existing, err := s.userRepo.FindByEmail(email); err == nil && existing != nil {
		return nil, "", ErrEmailAlreadyUsed
	} else if err != nil && !repository.IsNotFound(err) {
		return nil, "", err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return nil, "", fmt.Errorf("failed to hash password: %w", err)
	}

	user := &schemas.User{
		Email:        email,
		Name:         strings.TrimSpace(name),
		PasswordHash: string(hash),
	}
	if err := s.userRepo.Create(user); err != nil {
		return nil, "", err
	}

	token, err := s.IssueToken(user)
	if err != nil {
		return nil, "", err
	}
	return user, token, nil
}

// Login validates email/password and returns a JWT. Accounts linked to Google
// sign in through Google only.
func (s *AuthService) Login(email, password string) (*schemas.User, string, error) {
	email = normalizeEmail(email)
	user, err := s.userRepo.FindByEmail(email)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, "", ErrInvalidCredentials
		}
		return nil, "", err
	}
	if user.PasswordHash == "" || user.GoogleID != "" {
		return nil, "", ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, "", ErrInvalidCredentials
	}
	token, err := s.IssueToken(user)
	if err != nil {
		return nil, "", err
	}
	return user, token, nil
}

// UpsertGoogleUser links a Google profile to an existing user (by email or
// google_id) or creates a new one. The email must already be verified by Google.
//
// Registration does not confirm email ownership, so linking drops the password
// and signs out every earlier session of the account.
func (s *AuthService) UpsertGoogleUser(googleID, email, name, avatarURL string) (*schemas.User, string, error) {
	email = normalizeEmail(email)

	if existing, err := s.userRepo.FindByGoogleID(googleID); err == nil && existing != nil {
		if existing.PasswordHash != "" {
			dropPassword(existing)
			if err := s.userRepo.Update(existing); err != nil {
				return nil, "", err
			}
		}
		token, err := s.IssueToken(existing)
		return existing, token, err
	} else if err != nil && !repository.IsNotFound(err) {
		return nil, "", err
	}

	if existing, err := s.userRepo.FindByEmail(email); err == nil && existing != nil {
		if existing.GoogleID != "" {
			return nil, "", ErrGoogleMismatch
		}
		existing.GoogleID = googleID
		dropPassword(existing)
		if existing.Name == "" {
			existing.Name = name
		}
		if existing.AvatarURL == "" {
			existing.AvatarURL = avatarURL
		}
		if err := s.userRepo.Update(existing); err != nil {
			return nil, "", err
		}
		token, err := s.IssueToken(existing)
		return existing, token, err
	} else if err != nil && !repository.IsNotFound(err) {
		return nil, "", err
	}

	user := &schemas.User{
		Email:     email,
		Name:      name,
		GoogleID:  googleID,
		AvatarURL: avatarURL,
	}
	if err := s.userRepo.Create(user); err != nil {
		return nil, "", err
	}
	token, err := s.IssueToken(user)
	return user, token, err
}

// dropPassword removes the password and invalidates the tokens already issued.
func dropPassword(u *schemas.User) {
	u.PasswordHash = ""
	u.TokenVersion++
}

func (s *AuthService) IssueToken(user *schemas.User) (string, error) {
	claims := Claims{
		UserID:  user.ID,
		Version: user.TokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(tokenLifetime)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "psiencontra",
			Subject:   user.ID.String(),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.jwtSecret)
}

func (s *AuthService) ParseToken(tokenString string) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return s.jwtSecret, nil
	})
	if err != nil || !token.Valid {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

// Authenticate returns the user a token belongs to. It answers ErrInvalidToken
// when the token is malformed, expired or revoked, or the user no longer exists.
func (s *AuthService) Authenticate(tokenString string) (*schemas.User, error) {
	claims, err := s.ParseToken(tokenString)
	if err != nil {
		return nil, err
	}
	user, err := s.userRepo.FindByID(claims.UserID)
	if repository.IsNotFound(err) {
		return nil, ErrInvalidToken
	}
	if err != nil {
		return nil, fmt.Errorf("failed to fetch user: %w", err)
	}
	if user.TokenVersion != claims.Version {
		return nil, ErrInvalidToken
	}
	return user, nil
}

func (s *AuthService) TokenLifetime() time.Duration {
	return tokenLifetime
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
