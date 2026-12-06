# Security

Kubetide stores credentials that can administer every cluster it manages and can change those
clusters. Protect it like the clusters themselves.

## Reporting a vulnerability

Please **do not open a public issue**. Use GitHub's
[private vulnerability reporting](https://docs.github.com/en/code-security/security-advisories/guidance-on-reporting-and-writing-information-about-vulnerabilities/privately-reporting-a-security-vulnerability)
on this repository. We aim to acknowledge reports within a few working days and to publish a
fix and advisory once users can upgrade.

## Hardening checklist

- [ ] Set a long random `JWT_SECRET` (the Helm chart generates one).
- [ ] Change the local admin password, or turn local accounts off once LDAP/OIDC works.
- [ ] Use LDAP over TLS (`ldaps://` or StartTLS) and keep `*_INSECURE_SKIP_VERIFY` off.
- [ ] Map roles from groups and give admin rights to a small group; everybody else read-only.
- [ ] Serve Kubetide over HTTPS only (ingress with TLS) and set `PUBLIC_URL` to the https URL.
- [ ] Restrict network access to the Kubetide UI/API; agents need only `/api/agent/connect`.
- [ ] Encrypt the database at rest and limit who can read it and its backups: it holds cluster
      tokens, proxy and notification credentials in the clear.
- [ ] Give the service accounts Kubetide uses only to Kubetide, and rotate their tokens.
- [ ] Review the audit log; forward it to your SIEM (CSV export or the database table).
- [ ] Keep Kubetide and its images up to date.

## Design notes

* Sessions are signed JWTs (HS256, 12 h). Role and login source are part of the token.
* Every change is authorised server-side; read-only users are refused with HTTP 403 whatever
  the UI shows, and the attempt is audited.
* Password logins are rate-limited per client IP and username.
* OIDC uses the authorization code flow with PKCE, state and nonce; the state cookie is
  HMAC-signed, `HttpOnly` and `SameSite=Lax`. Post-login redirects are restricted to local paths.
* The session token is handed to the browser in the URL fragment after SSO, which is never
  sent to servers or written to access logs.
* Agent tokens are stored as SHA-256 hashes and compared in constant time.
* Secrets are masked in API responses (settings, notification channels) and in audit details.
* Webhook notifications are signed with HMAC-SHA256.
* Containers run as non-root with a read-only root filesystem and no capabilities (Helm chart).
* Clusters are upgraded only after an explicit admin approval.
