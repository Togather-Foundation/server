package auth

import (
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// DeveloperClaims represents JWT claims for developer authentication.
// These claims are separate from admin claims to prevent privilege escalation.
type DeveloperClaims struct {
	DeveloperID    uuid.UUID `json:"developer_id"`
	Email          string    `json:"email"`
	Name           string    `json:"name"`
	SessionVersion int64     `json:"session_version"`
	Type           string    `json:"type"` // Always "developer"
	jwt.RegisteredClaims
}

var (
	ErrInvalidClaimsType = errors.New("invalid claims type")
	ErrWrongTokenType    = errors.New("token type mismatch: expected developer token")
)

// GenerateDeveloperToken creates a JWT token for a developer with specified expiry.
// The token includes developer-specific claims and is signed with the provided secret key.
// developerID, email, and name should come from the developer domain object.
// jwtSecretKey should be derived using DeriveDeveloperJWTKey for proper domain separation.
func GenerateDeveloperToken(developerID uuid.UUID, email, name string, jwtSecretKey []byte, expiryHours int, issuer string, sessionVersion int64) (string, time.Time, error) {
	if developerID == uuid.Nil {
		return "", time.Time{}, errors.New("developer ID cannot be nil")
	}
	if email == "" {
		return "", time.Time{}, errors.New("email cannot be empty")
	}
	if len(jwtSecretKey) == 0 {
		return "", time.Time{}, errors.New("jwt secret key cannot be empty")
	}

	if sessionVersion <= 0 {
		return "", time.Time{}, errors.New("invalid developer session version")
	}

	now := time.Now()
	expiresAt := now.Add(time.Duration(expiryHours) * time.Hour)

	claims := &DeveloperClaims{
		DeveloperID:    developerID,
		Email:          email,
		Name:           name,
		Type:           "developer",
		SessionVersion: sessionVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "developer",
			Issuer:    issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(jwtSecretKey)
	if err != nil {
		return "", time.Time{}, err
	}

	return tokenString, expiresAt, nil
}

// ValidateDeveloperToken validates a JWT token and returns developer claims.
// Returns an error if the token is invalid, expired, or not a developer token.
// jwtSecretKey should be derived using DeriveDeveloperJWTKey for proper domain separation.
func ValidateDeveloperToken(tokenString string, jwtSecretKey []byte) (*DeveloperClaims, error) {
	if strings.TrimSpace(tokenString) == "" {
		return nil, ErrMissingToken
	}
	if len(jwtSecretKey) == 0 {
		return nil, errors.New("jwt secret key cannot be empty")
	}

	// Parse and validate token
	parsed, err := jwt.ParseWithClaims(tokenString, &DeveloperClaims{}, func(token *jwt.Token) (interface{}, error) {
		// Verify signing method
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, ErrInvalidToken
		}
		return jwtSecretKey, nil
	})
	if err != nil {
		return nil, ErrInvalidToken
	}

	// Extract claims
	claims, ok := parsed.Claims.(*DeveloperClaims)
	if !ok || !parsed.Valid {
		return nil, ErrInvalidToken
	}

	// Explicitly verify this is a developer token to prevent privilege escalation
	if claims.Type != "developer" {
		return nil, ErrWrongTokenType
	}

	// Verify subject matches expected value
	if claims.Subject != "developer" || claims.DeveloperID == uuid.Nil || claims.SessionVersion <= 0 {
		return nil, ErrInvalidToken
	}

	return claims, nil
}
