package auth

import (
	"testing"
	"time"
)

func TestGroupMapping(t *testing.T) {
	m := GroupMapping{AdminGroups: []string{"kubetide-admins"}, ReadOnlyGroups: []string{"kubetide-viewers"}}
	cases := []struct {
		groups []string
		want   string
	}{
		{[]string{"cn=kubetide-admins,ou=groups,dc=corp,dc=local"}, RoleAdmin}, // LDAP DN
		{[]string{"/platform/kubetide-admins"}, RoleAdmin},                     // Keycloak group path
		{[]string{"KUBETIDE-ADMINS"}, RoleAdmin},                               // case-insensitive
		{[]string{"kubetide-viewers", "dev"}, RoleReadOnly},
		{[]string{"dev"}, ""}, // in neither list: no access when read-only groups are set
		{nil, ""},
	}
	for _, c := range cases {
		if got := m.Role(c.groups); got != c.want {
			t.Errorf("%v: got %q want %q", c.groups, got, c.want)
		}
	}
	open := GroupMapping{AdminGroups: []string{"ops"}}
	if open.Role([]string{"anyone"}) != RoleReadOnly {
		t.Error("without read-only groups every authenticated user is read-only")
	}
}

func TestTokenCarriesRole(t *testing.T) {
	tok, err := GenerateToken(User{Username: "ayse", Role: RoleReadOnly, Source: SourceLDAP}, "secret")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ValidateToken(tok, "secret")
	if err != nil || c.Role != RoleReadOnly || c.Source != SourceLDAP || c.Username != "ayse" {
		t.Fatalf("claims %+v err %v", c, err)
	}
	if _, err := ValidateToken(tok, "other"); err == nil {
		t.Fatal("a token signed with another secret must be rejected")
	}
	if c.ExpiresAt == nil || time.Until(c.ExpiresAt.Time) > TokenTTL+time.Minute {
		t.Fatal("token must expire")
	}
}

func TestSplitList(t *testing.T) {
	if got := SplitList(" a, ,b ,c"); len(got) != 3 || got[1] != "b" {
		t.Fatalf("%v", got)
	}
}
