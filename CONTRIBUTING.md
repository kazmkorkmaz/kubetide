# Contributing

Thanks for helping! Bug reports, ideas, docs and code are all welcome.

## Issues

* **Bugs**: Kubetide version, how it is deployed (Compose/Helm, database, replicas), the
  distribution and version of the affected cluster, what you did, what you expected, what
  happened, and the relevant job log or backend log lines (remove secrets).
* **Security problems**: never in a public issue — see [SECURITY.md](SECURITY.md).

## Pull requests

1. Open an issue first for larger changes, so we can agree on the approach.
2. Keep changes focused; one topic per pull request.
3. Add or update tests for behaviour changes and docs for anything user-visible.
4. Run `make test` (and `make helm-lint` for chart changes) before pushing.
5. Describe *why* in the pull request, and how you tested it — especially for anything that
   touches upgrades of real clusters.

See [docs/development.md](docs/development.md) for setup and the project layout.

## Ground rules for upgrade code

Upgrades change production clusters. Changes to `internal/upgrade`, `internal/batch`,
`internal/preflight` and `internal/health` should:

* fail safe — when in doubt, stop and tell the operator;
* never act without an approved job;
* read the cluster live before deciding anything;
* explain themselves in the job log.

By contributing you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE).
