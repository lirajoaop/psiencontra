package service

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/joaop/psiencontra/api/schemas"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// fakeUserRepo is an in-memory UserRepository used by AuthService tests.
// It mimics the behaviour of the real GORM-backed repo for the few cases
// AuthService cares about, including returning gorm.ErrRecordNotFound on
// misses so repository.IsNotFound keeps working.
type fakeUserRepo struct {
	byID    map[uuid.UUID]*schemas.User
	byEmail map[string]*schemas.User
}

func newFakeUserRepo() *fakeUserRepo {
	return &fakeUserRepo{
		byID:    make(map[uuid.UUID]*schemas.User),
		byEmail: make(map[string]*schemas.User),
	}
}

func (r *fakeUserRepo) Create(u *schemas.User) error {
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	if _, exists := r.byEmail[u.Email]; exists {
		return errors.New("duplicate email")
	}
	r.byID[u.ID] = u
	r.byEmail[u.Email] = u
	return nil
}

func (r *fakeUserRepo) FindByID(id uuid.UUID) (*schemas.User, error) {
	if u, ok := r.byID[id]; ok {
		return u, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeUserRepo) FindByEmail(email string) (*schemas.User, error) {
	if u, ok := r.byEmail[email]; ok {
		return u, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeUserRepo) FindByGoogleID(googleID string) (*schemas.User, error) {
	for _, u := range r.byID {
		if u.GoogleID == googleID && googleID != "" {
			return u, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeUserRepo) Update(u *schemas.User) error {
	if _, exists := r.byID[u.ID]; !exists {
		return gorm.ErrRecordNotFound
	}
	r.byID[u.ID] = u
	r.byEmail[u.Email] = u
	return nil
}

func newTestService() (*AuthService, *fakeUserRepo) {
	repo := newFakeUserRepo()
	svc := NewAuthService(repo, "test-secret-do-not-use-in-prod")
	return svc, repo
}

// --- JWT round-trip ---

func TestIssueAndParseToken_RoundTrip(t *testing.T) {
	svc, _ := newTestService()
	id := uuid.New()

	token, err := svc.IssueToken(&schemas.User{ID: id, TokenVersion: 3})
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if token == "" {
		t.Fatal("expected non-empty token")
	}

	claims, err := svc.ParseToken(token)
	if err != nil {
		t.Fatalf("ParseToken: %v", err)
	}
	if claims.UserID != id || claims.Version != 3 {
		t.Errorf("claims = %s v%d, want %s v3", claims.UserID, claims.Version, id)
	}
}

func TestParseToken_WrongSecret(t *testing.T) {
	svc, _ := newTestService()
	token, _ := svc.IssueToken(&schemas.User{ID: uuid.New()})

	other := NewAuthService(newFakeUserRepo(), "different-secret")
	if _, err := other.ParseToken(token); err == nil {
		t.Fatal("expected error for token signed with different secret")
	}
}

func TestParseToken_Garbage(t *testing.T) {
	svc, _ := newTestService()
	if _, err := svc.ParseToken("not-a-token"); err == nil {
		t.Fatal("expected error for garbage token")
	}
}

// --- Register ---

func TestRegister_Success(t *testing.T) {
	svc, repo := newTestService()
	user, token, err := svc.Register("Test@Example.com  ", "supersafe123", "  Joao  ")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if token == "" {
		t.Fatal("expected token")
	}
	if user.Email != "test@example.com" {
		t.Errorf("expected email to be normalized, got %q", user.Email)
	}
	if user.Name != "Joao" {
		t.Errorf("expected name to be trimmed, got %q", user.Name)
	}
	if user.PasswordHash == "" {
		t.Fatal("expected password hash to be set")
	}
	if user.PasswordHash == "supersafe123" {
		t.Fatal("password hash must not equal plaintext")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte("supersafe123")); err != nil {
		t.Errorf("password hash does not validate: %v", err)
	}

	stored, _ := repo.FindByEmail("test@example.com")
	if stored == nil || stored.ID != user.ID {
		t.Error("user not persisted in repo")
	}
}

func TestRegister_DuplicateEmail(t *testing.T) {
	svc, _ := newTestService()
	if _, _, err := svc.Register("dup@example.com", "supersafe123", ""); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	_, _, err := svc.Register("dup@example.com", "anothersafe1", "")
	if !errors.Is(err, ErrEmailAlreadyUsed) {
		t.Fatalf("expected ErrEmailAlreadyUsed, got %v", err)
	}
}

func TestRegister_ShortPassword(t *testing.T) {
	svc, _ := newTestService()
	_, _, err := svc.Register("short@example.com", "1234567", "")
	if !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("expected ErrPasswordTooShort, got %v", err)
	}
}

func TestRegister_EmptyEmail(t *testing.T) {
	svc, _ := newTestService()
	_, _, err := svc.Register("   ", "supersafe123", "")
	if !errors.Is(err, ErrEmailRequired) {
		t.Fatalf("expected ErrEmailRequired, got %v", err)
	}
}

// --- Login ---

func TestLogin_Success(t *testing.T) {
	svc, _ := newTestService()
	if _, _, err := svc.Register("login@example.com", "supersafe123", "Joao"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	user, token, err := svc.Login("LOGIN@example.com", "supersafe123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if token == "" {
		t.Fatal("expected token")
	}
	if user.Email != "login@example.com" {
		t.Errorf("got email %q", user.Email)
	}
}

func TestLogin_WrongPassword(t *testing.T) {
	svc, _ := newTestService()
	_, _, _ = svc.Register("wrong@example.com", "supersafe123", "")
	_, _, err := svc.Login("wrong@example.com", "incorrect")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestLogin_NonexistentUser(t *testing.T) {
	svc, _ := newTestService()
	_, _, err := svc.Login("ghost@example.com", "whatever")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials (no leak), got %v", err)
	}
}

func TestLogin_GoogleOnlyUser(t *testing.T) {
	svc, repo := newTestService()
	// Simulate a user that signed up via Google: no PasswordHash.
	googleUser := &schemas.User{
		Email:    "google@example.com",
		GoogleID: "google-sub-123",
		Name:     "Google User",
	}
	if err := repo.Create(googleUser); err != nil {
		t.Fatalf("seed: %v", err)
	}
	_, _, err := svc.Login("google@example.com", "anything")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for google-only user, got %v", err)
	}
}

// --- UpsertGoogleUser ---

func TestUpsertGoogleUser_NewUser(t *testing.T) {
	svc, repo := newTestService()
	user, token, err := svc.UpsertGoogleUser("sub-1", "new@example.com", "New User", "https://avatar")
	if err != nil {
		t.Fatalf("UpsertGoogleUser: %v", err)
	}
	if token == "" {
		t.Fatal("expected token")
	}
	if user.GoogleID != "sub-1" {
		t.Errorf("google id not set: %q", user.GoogleID)
	}
	if user.AvatarURL != "https://avatar" {
		t.Errorf("avatar not set: %q", user.AvatarURL)
	}
	if _, err := repo.FindByEmail("new@example.com"); err != nil {
		t.Errorf("user not persisted: %v", err)
	}
}

func TestUpsertGoogleUser_ExistingByGoogleID(t *testing.T) {
	svc, _ := newTestService()
	// First call creates.
	first, _, err := svc.UpsertGoogleUser("sub-2", "again@example.com", "First", "")
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	// Second call with same google id returns the same user (no duplicate).
	second, _, err := svc.UpsertGoogleUser("sub-2", "different@example.com", "Other", "")
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if first.ID != second.ID {
		t.Errorf("expected same user ID, got %s vs %s", first.ID, second.ID)
	}
}

func TestUpsertGoogleUser_LinksExistingEmail(t *testing.T) {
	svc, repo := newTestService()
	// User exists from email/password registration.
	if _, _, err := svc.Register("link@example.com", "supersafe123", "Original"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	// Then they sign in with Google using the same email.
	user, _, err := svc.UpsertGoogleUser("sub-3", "link@example.com", "Google Name", "https://pic")
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if user.GoogleID != "sub-3" {
		t.Errorf("expected google id to be linked, got %q", user.GoogleID)
	}
	// Existing name should be preserved (it was non-empty).
	if user.Name != "Original" {
		t.Errorf("expected existing name to be preserved, got %q", user.Name)
	}
	// Avatar was empty before, should now be filled.
	if user.AvatarURL != "https://pic" {
		t.Errorf("expected avatar to be filled, got %q", user.AvatarURL)
	}
	// And the user in the repo should be the same record (not a duplicate).
	stored, _ := repo.FindByEmail("link@example.com")
	if stored.ID != user.ID {
		t.Error("upsert created a duplicate instead of linking")
	}
}

// Someone registers with another person's email. Once the owner signs in with
// Google, neither the old password nor the old session works.
func TestUpsertGoogleUser_LinkingRevokesEarlierAccess(t *testing.T) {
	svc, _ := newTestService()
	_, earlier, err := svc.Register("owner@example.com", "supersafe123", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(earlier); err != nil {
		t.Fatalf("token rejected before linking: %v", err)
	}

	user, token, err := svc.UpsertGoogleUser("sub-owner", "owner@example.com", "Owner", "")
	if err != nil {
		t.Fatal(err)
	}
	if user.PasswordHash != "" {
		t.Error("password kept after linking")
	}
	if _, _, err := svc.Login("owner@example.com", "supersafe123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if _, err := svc.Authenticate(earlier); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("earlier token error = %v, want ErrInvalidToken", err)
	}
	if got, err := svc.Authenticate(token); err != nil || got.ID != user.ID {
		t.Errorf("Google token: user %v, error %v", got, err)
	}
}

// Accounts linked before linking dropped the password still have one.
func TestLinkedAccountWithPassword(t *testing.T) {
	svc, repo := newTestService()
	user, earlier, err := svc.Register("old@example.com", "supersafe123", "")
	if err != nil {
		t.Fatal(err)
	}
	user.GoogleID = "sub-old"
	if err := repo.Update(user); err != nil {
		t.Fatal(err)
	}

	if _, _, err := svc.Login("old@example.com", "supersafe123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("Login error = %v, want ErrInvalidCredentials", err)
	}
	if _, _, err := svc.UpsertGoogleUser("sub-old", "old@example.com", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(earlier); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("earlier token error = %v, want ErrInvalidToken", err)
	}

	// Later sign-ins keep other sessions open.
	_, first, _ := svc.UpsertGoogleUser("sub-old", "old@example.com", "", "")
	if _, _, err := svc.UpsertGoogleUser("sub-old", "old@example.com", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(first); err != nil {
		t.Errorf("session closed by a later sign-in: %v", err)
	}
}

func TestUpsertGoogleUser_EmailLinkedToAnotherGoogleAccount(t *testing.T) {
	svc, repo := newTestService()
	if _, _, err := svc.UpsertGoogleUser("sub-a", "shared@example.com", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpsertGoogleUser("sub-b", "shared@example.com", "", ""); !errors.Is(err, ErrGoogleMismatch) {
		t.Fatalf("error = %v, want ErrGoogleMismatch", err)
	}
	if u, _ := repo.FindByEmail("shared@example.com"); u.GoogleID != "sub-a" {
		t.Errorf("google id = %q, want sub-a", u.GoogleID)
	}
}

func TestParseGoogleUserInfo(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr error
		ok      bool
	}{
		{"verified", `{"sub":"1","email":"a@example.com","email_verified":true,"name":"Ana"}`, nil, true},
		{"verified as string", `{"sub":"1","email":"a@example.com","email_verified":"true"}`, nil, true},
		{"not verified", `{"sub":"1","email":"a@example.com","email_verified":false}`, ErrGoogleEmailNotVerified, false},
		{"claim missing", `{"sub":"1","email":"a@example.com"}`, ErrGoogleEmailNotVerified, false},
		{"no email", `{"sub":"1","email_verified":true}`, nil, false},
		{"not JSON", `oops`, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := parseGoogleUserInfo([]byte(tt.body))
			if (err == nil) != tt.ok || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Fatalf("error = %v, want ok=%v %v", err, tt.ok, tt.wantErr)
			}
			if tt.ok && (info.Sub != "1" || info.Email != "a@example.com") {
				t.Errorf("info = %+v", info)
			}
		})
	}
}
