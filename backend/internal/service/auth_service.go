package service

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alwaysking/akmdlibrary/internal/model"
	"github.com/alwaysking/akmdlibrary/internal/repository"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidPassword    = errors.New("password must be 10-72 bytes and cannot be blank")
	ErrInvalidCredentials = errors.New("invalid credentials")
)

const (
	minimumPasswordRunes = 10
	maximumPasswordBytes = 72
	accessTokenTTL       = time.Hour
	sessionTTL           = 24 * time.Hour
	rememberSessionTTL   = 30 * 24 * time.Hour
)

type AuthService struct {
	userRepo    *repository.UserRepository
	sessionRepo *repository.SessionRepository
	jwtSecret   string
}

func NewAuthService(
	userRepo *repository.UserRepository,
	sessionRepo *repository.SessionRepository,
	jwtSecret string,
) *AuthService {
	return &AuthService{
		userRepo:    userRepo,
		sessionRepo: sessionRepo,
		jwtSecret:   jwtSecret,
	}
}

func (s *AuthService) Login(username, password string, rememberMe bool) (*model.LoginResponse, string, time.Duration, error) {
	user, err := s.userRepo.GetByUsername(username)
	if err != nil {
		return nil, "", 0, ErrInvalidCredentials
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, "", 0, ErrInvalidCredentials
	}

	ttl := sessionTTL
	if rememberMe {
		ttl = rememberSessionTTL
	}
	sessionID := uuid.NewString()
	if err := s.sessionRepo.Create(sessionID, user.ID, time.Now().Add(ttl)); err != nil {
		return nil, "", 0, fmt.Errorf("create session: %w", err)
	}

	accessToken, err := s.generateToken(user.ID, sessionID, "access", accessTokenTTL)
	if err != nil {
		return nil, "", 0, fmt.Errorf("generate access token: %w", err)
	}
	refreshToken, err := s.generateToken(user.ID, sessionID, "refresh", ttl)
	if err != nil {
		return nil, "", 0, fmt.Errorf("generate refresh token: %w", err)
	}

	// Don't return password hash
	user.PasswordHash = ""
	return &model.LoginResponse{Token: accessToken, User: user}, refreshToken, ttl, nil
}

func (s *AuthService) Me(userID int) (*model.User, error) {
	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return nil, err
	}

	// Don't return password hash
	user.PasswordHash = ""
	return user, nil
}

func (s *AuthService) generateToken(userID int, sessionID, tokenType string, ttl time.Duration) (string, error) {
	claims := jwt.MapClaims{
		"user_id":    userID,
		"session_id": sessionID,
		"type":       tokenType,
		"exp":        time.Now().Add(ttl).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(s.jwtSecret))
}

func (s *AuthService) VerifyToken(tokenString string) (int, error) {
	userID, _, err := s.verifyToken(tokenString, "access")
	return userID, err
}

func (s *AuthService) VerifyRefreshToken(tokenString string) (int, error) {
	userID, _, err := s.verifyToken(tokenString, "refresh")
	return userID, err
}

func (s *AuthService) verifyToken(tokenString, expectedType string) (int, string, error) {
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(s.jwtSecret), nil
	})
	if err != nil {
		return 0, "", err
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return 0, "", errors.New("invalid token")
	}
	tokenType, _ := claims["type"].(string)
	if tokenType != expectedType {
		return 0, "", errors.New("invalid token type")
	}
	userID, err := userIDFromClaims(claims)
	if err != nil {
		return 0, "", err
	}
	sessionID, _ := claims["session_id"].(string)
	if sessionID == "" {
		return 0, "", errors.New("missing session_id")
	}
	active, err := s.sessionRepo.IsActive(sessionID, userID, time.Now())
	if err != nil {
		return 0, "", err
	}
	if !active {
		return 0, "", errors.New("session revoked")
	}
	return userID, sessionID, nil
}

func (s *AuthService) Refresh(refreshToken string) (*model.LoginResponse, error) {
	userID, sessionID, err := s.verifyToken(refreshToken, "refresh")
	if err != nil {
		return nil, err
	}

	user, err := s.Me(userID)
	if err != nil {
		return nil, err
	}
	token, err := s.generateToken(userID, sessionID, "access", accessTokenTTL)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}
	return &model.LoginResponse{Token: token, User: user}, nil
}

func (s *AuthService) RevokeAccessToken(token string) error {
	_, sessionID, err := s.verifyToken(token, "access")
	if err != nil {
		return err
	}
	return s.sessionRepo.Revoke(sessionID)
}

func (s *AuthService) RevokeRefreshToken(token string) error {
	_, sessionID, err := s.verifyToken(token, "refresh")
	if err != nil {
		return err
	}
	return s.sessionRepo.Revoke(sessionID)
}

func (s *AuthService) RevokeUserSessions(userID int) error {
	return s.sessionRepo.RevokeByUser(userID)
}

func userIDFromClaims(claims jwt.MapClaims) (int, error) {
	userIDValue, ok := claims["user_id"].(float64)
	if !ok {
		return 0, errors.New("missing user_id")
	}
	return int(userIDValue), nil
}

func ValidatePassword(password string) error {
	if strings.TrimSpace(password) == "" ||
		utf8.RuneCountInString(password) < minimumPasswordRunes ||
		len(password) > maximumPasswordBytes {
		return ErrInvalidPassword
	}
	return nil
}

func (s *AuthService) HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(bytes), err
}

func (s *AuthService) UpdateProfile(userID int, displayName, avatarURL *string) (*model.User, error) {
	return s.userRepo.Update(userID, &model.UpdateUserRequest{
		DisplayName: displayName,
		AvatarURL:   avatarURL,
	})
}

func (s *AuthService) ChangePassword(userID int, oldPassword, newPassword string) error {
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return errors.New("user not found")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(oldPassword)); err != nil {
		return errors.New("old password is incorrect")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}
	if err := s.userRepo.UpdatePassword(userID, string(hash)); err != nil {
		return err
	}
	return s.sessionRepo.RevokeByUser(userID)
}
