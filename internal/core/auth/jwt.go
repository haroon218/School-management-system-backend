package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// Claims are the access-token claims.
type Claims struct {
	jwt.RegisteredClaims
	TenantID     string   `json:"tid,omitempty"`
	MembershipID string   `json:"mid,omitempty"`
	UserType     string   `json:"typ,omitempty"`
	Perms        string   `json:"perm,omitempty"` // base64 bitset, see rbac.Set
	BranchIDs    []string `json:"br,omitempty"`
	ReadOnly     bool     `json:"ro,omitempty"`
	// Impersonation (D086): the session row and the platform admin's name.
	Imp     string `json:"imp,omitempty"`
	ImpName string `json:"impn,omitempty"`
}

// TokenManager issues and verifies EdDSA access tokens.
type TokenManager struct {
	issuer string
	ttl    time.Duration
	priv   ed25519.PrivateKey
	pub    ed25519.PublicKey
}

// NewTokenManager builds a manager from a base64 Ed25519 seed. An empty seed generates an ephemeral dev key.
func NewTokenManager(issuer string, ttl time.Duration, seedB64 string) (*TokenManager, error) {
	var priv ed25519.PrivateKey
	if seedB64 == "" {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		priv = k
	} else {
		seed, err := base64.StdEncoding.DecodeString(seedB64)
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, errors.New("JWT_PRIVATE_KEY_B64 must be a base64 32-byte Ed25519 seed")
		}
		priv = ed25519.NewKeyFromSeed(seed)
	}
	return &TokenManager{issuer: issuer, ttl: ttl, priv: priv, pub: priv.Public().(ed25519.PublicKey)}, nil
}

// Issue signs an access token for p.
func (m *TokenManager) Issue(p *Principal, now time.Time) (string, time.Time, error) {
	return m.IssueUntil(p, now, now.Add(m.ttl))
}

// IssueUntil signs an access token for p that expires at exp (impersonation sessions, D086).
func (m *TokenManager) IssueUntil(p *Principal, now, exp time.Time) (string, time.Time, error) {
	c := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    m.issuer,
			Subject:   p.UserID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
			ID:        uuid.Must(uuid.NewV7()).String(),
		},
		UserType: p.UserType,
		Perms:    p.Perms.Encode(),
		ReadOnly: p.ReadOnly,
	}
	if p.TenantID != uuid.Nil {
		c.TenantID = p.TenantID.String()
		c.MembershipID = p.MembershipID.String()
	}
	for _, b := range p.BranchIDs {
		c.BranchIDs = append(c.BranchIDs, b.String())
	}
	if p.Impersonator != nil {
		c.Imp, c.ImpName, c.ReadOnly = p.Impersonator.SessionID.String(), p.Impersonator.Name, true
	}
	s, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c).SignedString(m.priv)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign token: %w", err)
	}
	return s, exp, nil
}

// Verify parses and validates a token, returning the principal.
func (m *TokenManager) Verify(token string) (*Principal, error) {
	var c Claims
	_, err := jwt.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) { return m.pub, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(m.issuer),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30*time.Second),
	)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, apperr.Unauthenticated("token_expired", "Access token has expired.")
		}
		return nil, apperr.Unauthenticated("invalid_token", "Access token is invalid.")
	}
	return c.principal()
}

func (c Claims) principal() (*Principal, error) {
	bad := apperr.Unauthenticated("invalid_token", "Access token is invalid.")
	uid, err := uuid.Parse(c.Subject)
	if err != nil {
		return nil, bad
	}
	p := &Principal{UserID: uid, UserType: c.UserType, ReadOnly: c.ReadOnly}
	if c.TenantID != "" {
		if p.TenantID, err = uuid.Parse(c.TenantID); err != nil {
			return nil, bad
		}
		if p.MembershipID, err = uuid.Parse(c.MembershipID); err != nil {
			return nil, bad
		}
	}
	for _, s := range c.BranchIDs {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, bad
		}
		p.BranchIDs = append(p.BranchIDs, id)
	}
	if p.Perms, err = rbac.Decode(c.Perms); err != nil {
		return nil, bad
	}
	if c.Imp != "" {
		id, err := uuid.Parse(c.Imp)
		if err != nil || c.ExpiresAt == nil {
			return nil, bad
		}
		p.Impersonator = &Impersonator{SessionID: id, Name: c.ImpName, Until: c.ExpiresAt.Time}
		p.ReadOnly = true
	}
	return p, nil
}

// Authenticate is middleware that requires a valid Bearer token and stores the Principal in the context.
func (m *TokenManager) Authenticate(onErr func(http.ResponseWriter, *http.Request, error)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			token, ok := strings.CutPrefix(h, "Bearer ")
			if !ok || token == "" {
				onErr(w, r, apperr.Unauthenticated("unauthenticated", "Authentication required."))
				return
			}
			p, err := m.Verify(token)
			if err != nil {
				onErr(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
		})
	}
}
