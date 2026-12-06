# Authentication and roles

Kubetide supports three login methods. Any combination can be on at once; the login page
shows what is enabled.

| Method | Turn on with | Typical use |
|---|---|---|
| Local accounts | `LOCAL_AUTH_ENABLED=true` (default) | First setup, break-glass access |
| LDAP / Active Directory | `LDAP_ENABLED=true` | Username + password against the corporate directory |
| OpenID Connect | `OIDC_ENABLED=true` | Single sign-on: Keycloak, Microsoft Entra ID, Okta, Dex, Authentik, Google… |

All environment variables are listed in [configuration.md](configuration.md); the Helm chart
exposes the same settings under `auth.*`.

## Roles

| Role | Can |
|---|---|
| `admin` | Everything: add/edit clusters, request/approve/cancel/roll back upgrades and batches, settings, notification channels, audit log. |
| `readonly` | See every cluster, upgrade, batch, log and intelligence report. Every change is refused (HTTP 403) and recorded in the audit log. Settings, audit log and notification channels are hidden. |

### Group mapping

LDAP and OIDC users get their role from group membership:

```
*_ADMIN_GROUPS=kubetide-admins             # members → admin
*_READONLY_GROUPS=kubetide-viewers         # members → readonly
```

* A user in an admin group is an admin, whatever else they are in.
* If `*_READONLY_GROUPS` is **set**, users in none of the listed groups **cannot sign in**.
* If it is **empty**, every other authenticated user gets read-only access.
* Group names match case-insensitively, and match LDAP DNs by their CN
  (`cn=kubetide-admins,ou=groups,dc=corp` matches `kubetide-admins`) and Keycloak group paths
  by their last part (`/platform/kubetide-admins`).

The role is fixed in the session when the user signs in; a change in the directory applies at
the next sign-in (sessions last 12 hours).

## LDAP / Active Directory

Kubetide binds with a service account, searches for exactly one user matching the filter,
binds as that user with the given password, then reads groups from `memberOf` and (if
`LDAP_GROUP_BASE_DN` is set) from a group search.

**OpenLDAP**

```bash
LDAP_ENABLED=true
LDAP_URL=ldaps://ldap.corp.local:636
LDAP_BIND_DN=cn=kubetide,ou=services,dc=corp,dc=local
LDAP_BIND_PASSWORD=...
LDAP_USER_BASE_DN=ou=people,dc=corp,dc=local
LDAP_GROUP_BASE_DN=ou=groups,dc=corp,dc=local
LDAP_ADMIN_GROUPS=kubetide-admins
LDAP_READONLY_GROUPS=kubetide-viewers
```

**Active Directory**

```bash
LDAP_ENABLED=true
LDAP_LABEL=Active Directory
LDAP_URL=ldaps://dc01.corp.local:636
LDAP_BIND_DN=CN=svc-kubetide,OU=Service Accounts,DC=corp,DC=local
LDAP_BIND_PASSWORD=...
LDAP_USER_BASE_DN=DC=corp,DC=local
LDAP_USERNAME_ATTR=sAMAccountName
LDAP_DISPLAY_NAME_ATTR=displayName
LDAP_ADMIN_GROUPS=GG-Kubetide-Admins
LDAP_READONLY_GROUPS=GG-Kubetide-Viewers
```

Users can sign in with `jdoe`, `jdoe@corp.local` (UPN) — the default filter tries `uid`,
`sAMAccountName` and `userPrincipalName`. Nested AD groups are not expanded; use
`LDAP_GROUP_FILTER=(member:1.2.840.113556.1.4.1941:={dn})` with `LDAP_GROUP_BASE_DN` to
include them.

Use `ldaps://` or `LDAP_START_TLS=true`; with a private CA set `LDAP_CA_FILE`.

## OpenID Connect

Kubetide uses the authorization code flow with PKCE, state and nonce, as a confidential
client. Register:

* **Redirect URI**: `https://<kubetide>/api/auth/oidc/callback`
* **Scopes**: `openid profile email` (+ whatever your provider needs for groups)
* A **groups claim** in the ID token or userinfo.

After the provider sends the user back, Kubetide issues its own session; provider tokens are
not kept.

### Keycloak

1. Create a client `kubetide`: *Client authentication* on, *Standard flow* on, valid redirect
   URI as above.
2. Client scopes → `kubetide-dedicated` → *Add mapper → By configuration → Group Membership*:
   token claim name `groups`, *Full group path* off.
3. Create groups `kubetide-admins` and `kubetide-viewers` and add users.

```bash
OIDC_ENABLED=true
OIDC_LABEL=Keycloak
OIDC_ISSUER=https://sso.corp.local/realms/ops
OIDC_CLIENT_ID=kubetide
OIDC_CLIENT_SECRET=...
OIDC_ADMIN_GROUPS=kubetide-admins
OIDC_READONLY_GROUPS=kubetide-viewers
```

Keycloak **realm roles** and **client roles** of the `kubetide` client are also treated as
groups, so `OIDC_ADMIN_GROUPS=kubetide-admin` works with a role too.

### Microsoft Entra ID (Azure AD)

1. App registrations → New registration; redirect URI (Web) as above.
2. Certificates & secrets → new client secret.
3. Token configuration → *Add groups claim* → *Security groups* (emits group **object IDs**).

```bash
OIDC_ISSUER=https://login.microsoftonline.com/<tenant-id>/v2.0
OIDC_CLIENT_ID=<application-id>
OIDC_CLIENT_SECRET=...
OIDC_USERNAME_CLAIM=preferred_username
OIDC_ADMIN_GROUPS=<object-id-of-admin-group>
OIDC_READONLY_GROUPS=<object-id-of-viewer-group>
```

Users in more than 200 groups get no `groups` claim from Entra ID (group overage); assign the
groups to the application or use app roles (`OIDC_GROUPS_CLAIM=roles`).

### Okta

Create an OIDC *Web* application, add a **groups claim** to the authorization server (filter
e.g. `Starts with: kubetide-`), then:

```bash
OIDC_ISSUER=https://<org>.okta.com/oauth2/default
OIDC_SCOPES=openid,profile,email,groups
```

### Provider reachable under another address

When the backend reaches the provider under a different URL than browsers do (containers,
split-horizon DNS), set `OIDC_ISSUER` to the public URL and `OIDC_DISCOVERY_URL` to the
internal one. The development setup in `deploy/dev/sso` does exactly this.

## Protection

* Password logins are rate-limited: 10 failures per client IP and username lock that pair
  for 5 minutes.
* Every sign-in, successful or not, is in the audit log with source, IP and reason.
* Sessions are JWTs signed with `JWT_SECRET`; changing it signs everybody out.
* Turn off local accounts (`LOCAL_AUTH_ENABLED=false`) once directory or SSO logins work —
  or keep a strong admin password for break-glass access.

## Trying it locally

```bash
make sso-up
```

starts Kubetide with Keycloak (<http://localhost:8081>) and OpenLDAP, preconfigured:

| Login | User / password | Role |
|---|---|---|
| Keycloak | `alice` / `alice` | admin |
| Keycloak | `bob` / `bob` | readonly |
| Keycloak | `mallory` / `mallory` | refused (no group) |
| LDAP | `carol` / `carol` | admin |
| LDAP | `dave` / `dave` | readonly |
| LDAP | `erin` / `erin` | refused (no group) |
