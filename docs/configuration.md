# Configuration

The backend is configured with environment variables. Every secret can also be read from a
file: set `NAME_FILE=/path` instead of `NAME` (Docker/Kubernetes secrets).

Settings that admins change at run time — the outbound proxy, release checks and audit
retention — live in the database and are edited under **Settings** (see
[operations.md](operations.md)).

## Core

| Variable | Default | |
|---|---|---|
| `PORT` | `8080` | HTTP port |
| `PUBLIC_URL` | — | Address users reach Kubetide under (`https://kubetide.example.com`). Used for links in notifications, the OIDC callback and agent manifests. |
| `JWT_SECRET` | `change-me-in-production` | Signs sessions (12 h). **Set a long random value.** |
| `INTERNAL_SECRET` | `JWT_SECRET` | Authenticates replica-to-replica requests. |

## Database and cache

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | `kubecase.db` | `postgres://user:pass@host:5432/db?sslmode=require` or a SQLite file path. SQLite allows one replica only. |
| `DB_PATH` | — | Older name of `DATABASE_URL` for a SQLite file. |
| `MIGRATE_FROM_SQLITE` | — | Path of a SQLite database to copy into an *empty* PostgreSQL database on first start. |
| `SEED_DEMO_DATA` | `true` | Fill an *empty* database with example clusters and upgrade history. The example clusters are not reachable. |
| `CACHE_URL` | — | `redis://[:password@]host:6379/0` — Dragonfly, Redis or Valkey shared by the replicas. Empty: in-memory cache per replica. |

## Inventory and upgrades

| Variable | Default | |
|---|---|---|
| `INVENTORY_INTERVAL` | `30s` | How often nodes and versions of each cluster are read. |
| `INVENTORY_STATS_INTERVAL` | `5m` | How often pods, workloads, events and risks are read. |
| `INVENTORY_WORKERS` | `32` | Concurrent cluster reads per replica. |
| `MAX_CONCURRENT_UPGRADES` | `20` | Upgrades one replica runs at the same time. |
| `AGENT_IMAGE` | `kubetide-agent:latest` | Image written into agent manifests. |
| `GITHUB_TOKEN` | — | Raises GitHub's API limit for release checks. Can also be set under Settings → Releases. |
| `KUBETIDE_EXPERIMENTAL_NODEJOB` | `false` | Experimental per-node upgrades for kubeadm/k0s. Not supported. |

## Replicas

Usually set by the Helm chart; defaults work for Docker Compose.

| Variable | Default | |
|---|---|---|
| `REPLICA_ID` | hostname | Identity of this replica (must be unique). |
| `POD_IP` | first private IP | Address other replicas reach this one under (`http://POD_IP:PORT`). |
| `REPLICA_ADDR` | derived | Overrides the address entirely. |

## Local accounts

| Variable | Default | |
|---|---|---|
| `LOCAL_AUTH_ENABLED` | `true` | Built-in accounts. Turn off once LDAP or OIDC works. |
| `ADMIN_USER` / `ADMIN_PASS` | `admin` / `admin` | Built-in admin. **Change the password.** |
| `READONLY_USER` / `READONLY_PASS` | — | Optional built-in read-only account. |

## LDAP / Active Directory

| Variable | Default | |
|---|---|---|
| `LDAP_ENABLED` | `false` | |
| `LDAP_LABEL` | `LDAP` | Name shown on the login page. |
| `LDAP_URL` | — | `ldaps://ldap.corp:636` or `ldap://ldap.corp:389` |
| `LDAP_START_TLS` | `false` | Upgrade `ldap://` with StartTLS. |
| `LDAP_CA_FILE` | — | PEM of the directory's CA. |
| `LDAP_INSECURE_SKIP_VERIFY` | `false` | Testing only. |
| `LDAP_BIND_DN` / `LDAP_BIND_PASSWORD` | — | Service account that searches users and groups. |
| `LDAP_USER_BASE_DN` | — | Where users are searched. |
| `LDAP_USER_FILTER` | `(\|(uid={username})(sAMAccountName={username})(userPrincipalName={username}))` | `{username}` is escaped. |
| `LDAP_USERNAME_ATTR` / `LDAP_DISPLAY_NAME_ATTR` / `LDAP_EMAIL_ATTR` | `uid` / `cn` / `mail` | |
| `LDAP_GROUP_BASE_DN` | — | Optional group search, in addition to `memberOf`. |
| `LDAP_GROUP_FILTER` | `(\|(member={dn})(uniqueMember={dn})(memberUid={username}))` | |
| `LDAP_GROUP_NAME_ATTR` | `cn` | |
| `LDAP_ADMIN_GROUPS` | — | Comma-separated groups whose members are admins. |
| `LDAP_READONLY_GROUPS` | — | Groups whose members are read-only. Empty: every other directory user is read-only. |

## OpenID Connect

| Variable | Default | |
|---|---|---|
| `OIDC_ENABLED` | `false` | |
| `OIDC_LABEL` | `Single sign-on` | Button text: “Sign in with …”. |
| `OIDC_ISSUER` | — | Issuer URL as browsers see it. |
| `OIDC_DISCOVERY_URL` | issuer | Where the backend fetches discovery, if it reaches the provider under another address (containers, split DNS). |
| `OIDC_CLIENT_ID` / `OIDC_CLIENT_SECRET` | — | Confidential client. |
| `OIDC_REDIRECT_URL` | `PUBLIC_URL/api/auth/oidc/callback` | Register this at the provider. |
| `OIDC_SCOPES` | `openid,profile,email` | Add `groups` if your provider needs a scope for the groups claim. |
| `OIDC_USERNAME_CLAIM` | `preferred_username` | Falls back to `email`, then `sub`. |
| `OIDC_GROUPS_CLAIM` | `groups` | Keycloak realm and client roles are added automatically. |
| `OIDC_CA_FILE` / `OIDC_INSECURE_SKIP_VERIFY` | — / `false` | Private CAs / testing. |
| `OIDC_ADMIN_GROUPS` / `OIDC_READONLY_GROUPS` | — | As for LDAP. |

See [authentication.md](authentication.md) for provider-specific setup.

## Agent (`cmd/agent`)

Written into the agent manifest by Kubetide; listed for completeness.

| Variable | |
|---|---|
| `KUBETIDE_URL` | Kubetide address the agent connects to |
| `KUBETIDE_CLUSTER_ID` | Cluster the agent serves |
| `KUBETIDE_TOKEN` | Agent token (stored hashed in Kubetide; rotate in the UI) |

Proxy variables (`HTTPS_PROXY`, `NO_PROXY`) apply to the agent's outbound connection.
