# Frontend development with the demo stack

`docker-compose.demo.yml` runs Kubetide together with two small k3s clusters, so the UI shows
real nodes, versions and upgrade paths without any cluster of your own. You only need
**Docker** (Docker Desktop on Windows/macOS) and, for hot reload, **Node.js 20+**.

## 1. Start the demo

```bash
git clone https://github.com/kazmkorkmaz/kubetide.git
cd kubetide
docker compose -f docker-compose.demo.yml up -d --build
```

The first start builds the images and pulls k3s, which takes a few minutes. The `register`
service then adds the clusters to Kubetide and exits; follow it with
`docker compose -f docker-compose.demo.yml logs -f register`.

Open <http://localhost:8080> and sign in as `admin` / `admin`. You should see:

| Cluster | Version | |
|---|---|---|
| `demo-dev` | k3s v1.32.8 | one node |
| `demo-prod` | k3s v1.31.12 | one node, older — good for trying the upgrade screens |

Port 8080 taken? `DEMO_PORT=8090 docker compose -f docker-compose.demo.yml up -d --build`.

## 2. Work on the UI with hot reload

Keep the demo running; it serves the API. In another terminal:

```bash
cd web
npm install
npm run dev
```

Open <http://localhost:5173>. Vite reloads on every change under `web/src` and forwards `/api`
and `/ws` to the demo on port 8080. If the demo runs on another port, point Vite at it:

```bash
KUBETIDE_API=http://localhost:8090 npm run dev            # macOS / Linux / Git Bash
$env:KUBETIDE_API="http://localhost:8090"; npm run dev    # PowerShell
```

The UI is React + TypeScript + Tailwind CSS, with TanStack Query for server state and Zustand for
client state; pages are in `web/src/pages`.

## Upgrades in the demo

Upgrades really run: Kubetide installs system-upgrade-controller from GitHub and the k3s
container restarts on the new version. That needs internet access. Each cluster has a single
node, so it is briefly unavailable while it upgrades.

## Stop and reset

```bash
docker compose -f docker-compose.demo.yml down       # stop, keep clusters and data
docker compose -f docker-compose.demo.yml down -v    # stop and delete everything
```

After `down -v` the next `up` creates fresh clusters on the original versions.

## Troubleshooting

- **No clusters listed:** check `docker compose -f docker-compose.demo.yml logs register`.
  Running `docker compose -f docker-compose.demo.yml up register` again is safe; clusters that
  are already registered are skipped.
- **A cluster shows an error right after start:** k3s needs about a minute to become ready;
  the page refreshes on its own.
- **k3s containers exit immediately:** they run privileged. Docker Desktop allows this by
  default; rootless Docker or Podman may not.
