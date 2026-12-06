# Agent mode

Some clusters cannot be reached from Kubetide: behind NAT, in another network zone, at the
edge. In **agent mode** a small agent runs inside the cluster and opens an outbound
WebSocket to Kubetide; Kubetide sends its Kubernetes API requests through that tunnel.

```
Kubetide ◄──── wss://kubetide/api/agent/connect ──── agent (in the cluster) ──► kube-apiserver
```

Only the agent needs network access — outbound HTTPS to Kubetide. Nothing listens inside the
cluster.

## Adding a cluster

1. **Clusters → Add cluster → Agent**, give it a name. If agents reach Kubetide under another
   address than `PUBLIC_URL`, enter it.
2. Kubetide shows a manifest. Apply it in the cluster:

   ```bash
   kubectl apply -f kubetide-agent.yaml
   ```

3. Within seconds the cluster shows as connected. From then on everything works as for a
   directly connected cluster: inventory, pre-flight, upgrades, intelligence.

The manifest creates, in namespace `kubetide-agent`: a ServiceAccount bound to
`cluster-admin` (Kubetide installs system-upgrade-controller, creates plans, reads nodes and
workloads), a Secret with the cluster ID and token, and a one-replica Deployment. The agent
tolerates cordoned and control-plane nodes, so it keeps running while nodes are drained.

## Tokens

* The token is shown **once**, inside the manifest. Kubetide stores only its hash.
* **Rotate** on the cluster's Settings tab: the old token stops working at once, and a new
  manifest is shown — apply it.
* Deleting the cluster in Kubetide disconnects the agent; remove the namespace afterwards.

## Network and proxies

* The agent honours `HTTPS_PROXY` / `NO_PROXY`; add them to its Deployment if it must go
  through a proxy.
* Ingresses in front of Kubetide must allow long-lived WebSockets on `/api/agent/` (see
  [helm.md](helm.md#ingress)).
* With several Kubetide replicas, an agent is connected to one of them; the others forward
  their requests to it. The agent reconnects with backoff if the connection drops.

## Agent image

Built from `Dockerfile.agent` (distroless, non-root). Set `AGENT_IMAGE` (or
`image.agent` in the Helm chart) to where you publish it; air-gapped clusters need it in
their registry mirror.

```bash
docker build -f Dockerfile.agent -t registry.corp.local/kubetide/kubetide-agent:0.1.0 .
```
