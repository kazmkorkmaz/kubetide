package auth

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// LDAPConfig connects Kubetide to an LDAP directory or Active Directory.
type LDAPConfig struct {
	Enabled            bool
	Label              string // shown on the login page
	URL                string // ldap://host:389 or ldaps://host:636
	StartTLS           bool
	InsecureSkipVerify bool
	CAFile             string

	BindDN       string // service account used to search; empty = anonymous search
	BindPassword string

	UserBaseDN string
	// UserFilter finds the user; {username} is replaced (escaped).
	UserFilter      string
	UsernameAttr    string
	DisplayNameAttr string
	EmailAttr       string

	GroupBaseDN string // empty: only the user's memberOf attribute is used
	// GroupFilter finds the user's groups; {dn} and {username} are replaced (escaped).
	GroupFilter   string
	GroupNameAttr string

	Groups GroupMapping
}

func (c *LDAPConfig) defaults() {
	if c.Label == "" {
		c.Label = "LDAP"
	}
	if c.UserFilter == "" {
		c.UserFilter = "(|(uid={username})(sAMAccountName={username})(userPrincipalName={username}))"
	}
	if c.UsernameAttr == "" {
		c.UsernameAttr = "uid"
	}
	if c.DisplayNameAttr == "" {
		c.DisplayNameAttr = "cn"
	}
	if c.EmailAttr == "" {
		c.EmailAttr = "mail"
	}
	if c.GroupFilter == "" {
		c.GroupFilter = "(|(member={dn})(uniqueMember={dn})(memberUid={username}))"
	}
	if c.GroupNameAttr == "" {
		c.GroupNameAttr = "cn"
	}
}

// ErrInvalidCredentials is returned for unknown users and wrong passwords alike, so the
// response does not reveal which accounts exist.
var ErrInvalidCredentials = errors.New("invalid credentials")

// ErrNoRole: authenticated, but in none of the groups allowed to use Kubetide.
var ErrNoRole = errors.New("your account is not in a group allowed to use Kubetide")

type LDAP struct {
	cfg LDAPConfig
	tls *tls.Config
}

func NewLDAP(cfg LDAPConfig) (*LDAP, error) {
	cfg.defaults()
	if cfg.URL == "" || cfg.UserBaseDN == "" {
		return nil, fmt.Errorf("LDAP needs LDAP_URL and LDAP_USER_BASE_DN")
	}
	tc := &tls.Config{InsecureSkipVerify: cfg.InsecureSkipVerify, MinVersion: tls.VersionTLS12} //nolint:gosec // opt-in for test directories
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("LDAP CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("LDAP CA file: no certificates found")
		}
		tc.RootCAs = pool
	}
	return &LDAP{cfg: cfg, tls: tc}, nil
}

func (l *LDAP) Label() string { return l.cfg.Label }

func (l *LDAP) dial() (*ldap.Conn, error) {
	conn, err := ldap.DialURL(l.cfg.URL, ldap.DialWithTLSConfig(l.tls))
	if err != nil {
		return nil, fmt.Errorf("LDAP connect: %w", err)
	}
	conn.SetTimeout(10 * time.Second)
	if l.cfg.StartTLS {
		if err := conn.StartTLS(l.tls); err != nil {
			conn.Close()
			return nil, fmt.Errorf("LDAP StartTLS: %w", err)
		}
	}
	return conn, nil
}

func (l *LDAP) serviceBind(conn *ldap.Conn) error {
	if l.cfg.BindDN == "" {
		return nil
	}
	if err := conn.Bind(l.cfg.BindDN, l.cfg.BindPassword); err != nil {
		return fmt.Errorf("LDAP service bind: %w", err)
	}
	return nil
}

// Authenticate checks the password by binding as the user and returns the user with the
// role their groups give them.
func (l *LDAP) Authenticate(username, password string) (*User, error) {
	username = strings.TrimSpace(username)
	// An empty password would be an "unauthenticated bind", which many servers accept.
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	conn, err := l.dial()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := l.serviceBind(conn); err != nil {
		return nil, err
	}

	filter := strings.ReplaceAll(l.cfg.UserFilter, "{username}", ldap.EscapeFilter(username))
	attrs := []string{"dn", l.cfg.UsernameAttr, l.cfg.DisplayNameAttr, l.cfg.EmailAttr, "memberOf"}
	res, err := conn.Search(ldap.NewSearchRequest(l.cfg.UserBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		2, 10, false, filter, attrs, nil))
	if err != nil {
		return nil, fmt.Errorf("LDAP user search: %w", err)
	}
	if len(res.Entries) != 1 {
		return nil, ErrInvalidCredentials // none, or ambiguous
	}
	entry := res.Entries[0]

	if err := conn.Bind(entry.DN, password); err != nil {
		var le *ldap.Error
		if errors.As(err, &le) && le.ResultCode == ldap.LDAPResultInvalidCredentials {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("LDAP user bind: %w", err)
	}

	groups := entry.GetAttributeValues("memberOf")
	if l.cfg.GroupBaseDN != "" {
		if err := l.serviceBind(conn); err != nil {
			return nil, err
		}
		gf := strings.NewReplacer("{dn}", ldap.EscapeFilter(entry.DN), "{username}", ldap.EscapeFilter(username)).Replace(l.cfg.GroupFilter)
		gres, err := conn.Search(ldap.NewSearchRequest(l.cfg.GroupBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
			0, 10, false, gf, []string{l.cfg.GroupNameAttr}, nil))
		if err != nil {
			return nil, fmt.Errorf("LDAP group search: %w", err)
		}
		for _, g := range gres.Entries {
			if n := g.GetAttributeValue(l.cfg.GroupNameAttr); n != "" {
				groups = append(groups, n)
			}
		}
	}

	u := &User{
		Username: firstNonEmpty(entry.GetAttributeValue(l.cfg.UsernameAttr), username),
		Name:     entry.GetAttributeValue(l.cfg.DisplayNameAttr),
		Email:    entry.GetAttributeValue(l.cfg.EmailAttr),
		Source:   SourceLDAP,
		Groups:   groups,
	}
	if u.Role = l.cfg.Groups.Role(groups); u.Role == "" {
		return u, ErrNoRole
	}
	return u, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
