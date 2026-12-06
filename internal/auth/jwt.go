package auth

import (
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Roles. Admins can change anything; read-only users can look at everything but change
// nothing.
const (
	RoleAdmin    = "admin"
	RoleReadOnly = "readonly"
)

// Login sources.
const (
	SourceLocal = "local"
	SourceLDAP  = "ldap"
	SourceOIDC  = "oidc"
)

// User is an authenticated person.
type User struct {
	Username string   `json:"username"`
	Name     string   `json:"name,omitempty"`
	Email    string   `json:"email,omitempty"`
	Role     string   `json:"role"`
	Source   string   `json:"source"`
	Groups   []string `json:"groups,omitempty"`
}

func (u *User) IsAdmin() bool { return u != nil && u.Role == RoleAdmin }

type Claims struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	Role     string `json:"role"`
	Source   string `json:"source"`
	jwt.RegisteredClaims
}

// TokenTTL is how long a session lasts. The role is fixed for the session: a change in the
// directory applies at the next login.
const TokenTTL = 12 * time.Hour

func GenerateToken(u User, secret string) (string, error) {
	claims := Claims{
		Username: u.Username, Name: u.Name, Email: u.Email, Role: u.Role, Source: u.Source,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   u.Source + ":" + u.Username,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(TokenTTL)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "kubetide",
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func ValidateToken(tokenStr, secret string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token")
	}
	if claims.Role == "" {
		claims.Role = RoleAdmin // tokens issued before roles existed belonged to the local admin
	}
	if claims.Source == "" {
		claims.Source = SourceLocal
	}
	return claims, nil
}

// GroupMapping turns directory groups into a role.
type GroupMapping struct {
	AdminGroups    []string // members are admins
	ReadOnlyGroups []string // members are read-only; empty = every other authenticated user
}

// Role returns the user's role, or "" when the user may not log in at all.
func (m GroupMapping) Role(groups []string) string {
	if intersects(groups, m.AdminGroups) {
		return RoleAdmin
	}
	if len(m.ReadOnlyGroups) == 0 || intersects(groups, m.ReadOnlyGroups) {
		return RoleReadOnly
	}
	return ""
}

func intersects(have, want []string) bool {
	for _, w := range want {
		for _, h := range have {
			if strings.EqualFold(strings.TrimSpace(w), strings.TrimSpace(h)) || strings.EqualFold(strings.TrimSpace(w), groupCN(h)) {
				return true
			}
		}
	}
	return false
}

// groupCN extracts "admins" from "cn=admins,ou=groups,dc=example,dc=org" and from "/admins"
// (Keycloak full group paths).
func groupCN(g string) string {
	g = strings.TrimSpace(g)
	if strings.HasPrefix(strings.ToLower(g), "cn=") {
		g = g[3:]
		if i := strings.IndexByte(g, ','); i >= 0 {
			g = g[:i]
		}
		return g
	}
	if i := strings.LastIndexByte(g, '/'); i >= 0 {
		return g[i+1:]
	}
	return g
}

// SplitList parses a comma separated setting.
func SplitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
