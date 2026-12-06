# Helm chart

The chart in [`charts/kubetide`](../charts/kubetide) installs the frontend, the backend and —
optionally — PostgreSQL and Dragonfly. Every optional part is a switch in
[`values.yaml`](../charts/kubetide/values.yaml).

```bash
helm install kubetide ./charts/kubetide -n kubetide --create-namespace -f my-values.yaml
```

Requirements: Kubernetes 1.25+, a default StorageClass (for PostgreSQL or SQLite), and an
ingress controller if you expose Kubetide through an Ingress.

## Feature switches

| Switch | Default | Off means |
|---|---|---|
| `postgresql.enabled` | `true` | Use `externalDatabase.url`, or SQLite on a PVC when that is empty too (single replica). |
| `dragonfly.enabled` | `true` | Use `externalCache.url`, or an in-memory cache per replica when that is empty too. |
| `auth.local.enabled` | `true` | No built-in accounts — LDAP or OIDC must be on. |
| `auth.ldap.enabled` | `false` | |
| `auth.oidc.enabled` | `false` | |
| `ingress.enabled` | `false` | Reach the `kubetide` Service yourself (port-forward, LoadBalancer…). |
| `backend.podDisruptionBudget.enabled` | `true` | Only rendered with more than one backend replica. |

The chart refuses to render when every login method is off, or when OIDC is on but Kubetide
does not know its own address (`publicURL`, the first ingress host or `auth.oidc.redirectURL`).

## Topologies

**Highly available (default)** — bundled PostgreSQL, Dragonfly, 2 backend and 2 frontend
replicas.

**Your own PostgreSQL and Redis**

```yaml
postgresql: { enabled: false }
dragonfly: { enabled: false }
externalDatabase:
  existingSecret: kubetide-db          # key "database-url": postgres://…?sslmode=require
externalCache:
  url: redis://redis.platform.svc:6379/0
backend: { replicas: 3 }
```

**Minimal** — one replica, SQLite on a PVC, no cache service:

```yaml
postgresql: { enabled: false }
dragonfly: { enabled: false }
frontend: { replicas: 1 }
```

`backend.replicas` is forced to 1 with SQLite and the Deployment uses the `Recreate`
strategy. The PVC is kept when the release is uninstalled.

## Secrets

By default the chart creates `<release>-secrets` and generates what you did not set:
`jwt-secret`, `admin-password` and `postgres-password`. Generated values are kept across
`helm upgrade`. Read the admin password with:

```bash
kubectl -n kubetide get secret kubetide-secrets -o jsonpath='{.data.admin-password}' | base64 -d
```

To manage secrets yourself (External Secrets, Sealed Secrets, Vault…), create a Secret and set
`auth.existingSecret`. Keys:

| Key | Needed when |
|---|---|
| `jwt-secret` | always |
| `admin-password` | `auth.local.enabled` |
| `readonly-password` | `auth.local.readOnlyUser` is set |
| `ldap-bind-password` | LDAP with a bind account |
| `oidc-client-secret` | OIDC |
| `postgres-password` | bundled PostgreSQL |
| `database-url` | external PostgreSQL (unless `externalDatabase.existingSecret` is used) |

## Login methods

```yaml
publicURL: https://kubetide.corp.local
auth:
  local:
    enabled: false
  ldap:
    enabled: true
    label: Active Directory
    url: ldaps://dc01.corp.local:636
    bindDN: CN=svc-kubetide,OU=Service Accounts,DC=corp,DC=local
    bindPassword: "..."                  # or ldap-bind-password in auth.existingSecret
    userBaseDN: DC=corp,DC=local
    usernameAttr: sAMAccountName
    adminGroups: [GG-Kubetide-Admins]
    readOnlyGroups: [GG-Kubetide-Viewers]
    caCert: |
      -----BEGIN CERTIFICATE-----
      ...
  oidc:
    enabled: true
    label: Keycloak
    issuer: https://sso.corp.local/realms/ops
    clientID: kubetide
    clientSecret: "..."                  # or oidc-client-secret in auth.existingSecret
    adminGroups: [kubetide-admins]
    readOnlyGroups: [kubetide-viewers]
```

The OIDC redirect URI to register is printed after install:
`<publicURL>/api/auth/oidc/callback`. Details per provider: [authentication.md](authentication.md).

## Ingress

Agents keep a WebSocket open to `/api/agent/connect` and logs stream over `/ws/…`; raise the
proxy timeouts of your ingress controller. For ingress-nginx:

```yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  hosts:
    - host: kubetide.corp.local
  tls:
    - secretName: kubetide-tls
      hosts: [kubetide.corp.local]
```

## Proxies and air-gapped clusters

Outbound proxy and release checks are run-time settings (Settings page). To give the backend a
proxy from the start, or a GitHub token:

```yaml
backend:
  extraEnv:
    - { name: HTTPS_PROXY, value: http://proxy.corp.local:3128 }
    - { name: NO_PROXY, value: .corp.local,10.0.0.0/8,.svc,.cluster.local }
```

Mirror the images (`image.registry`) and see [operations.md](operations.md#air-gapped-installs).

## Security defaults

Pods run as non-root with a read-only root filesystem, all capabilities dropped and the
`RuntimeDefault` seccomp profile. The ServiceAccount token is not mounted: Kubetide manages
clusters with their own credentials and needs no rights in the cluster it runs in.

## Upgrading the chart

```bash
helm upgrade kubetide ./charts/kubetide -n kubetide -f my-values.yaml
```

Database migrations run automatically; replicas starting together take turns.
