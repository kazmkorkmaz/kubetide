#!/usr/bin/env bash
# Creates two non-k3s dev clusters for testing multi-distro support:
#   - k0s-edge    : k0s v1.31 in a single privileged container (API on :6553)
#   - k8s-vanilla : upstream kubeadm Kubernetes v1.32 via minikube (docker driver)
# Then creates a cluster-admin service account in each and registers it in Kubetide.
set -euo pipefail
cd "$(dirname "$0")"
API=${KUBETIDE_URL:-http://localhost:8080}
export MSYS_NO_PATHCONV=1

# ── k0s ──────────────────────────────────────────────────────────────────────
if ! docker inspect k0s-edge >/dev/null 2>&1; then
  docker run -d --name k0s-edge --hostname k0s-edge --privileged --cgroupns=host \
    --restart unless-stopped -v k0s-edge-data:/var/lib/k0s \
    -v "$(pwd -W 2>/dev/null || pwd)/k0s.yaml:/etc/k0s/k0s.yaml:ro" \
    -p 6553:6443 docker.io/k0sproject/k0s:v1.31.12-k0s.0 \
    k0s controller --enable-worker --no-taints --config=/etc/k0s/k0s.yaml
fi
echo "waiting for k0s API..."
until docker exec k0s-edge k0s kubeconfig admin >/dev/null 2>&1; do sleep 3; done
docker exec k0s-edge k0s kubeconfig admin | sed 's#server: https://.*:6443#server: https://127.0.0.1:6553#' > k0s-edge.kubeconfig
until kubectl --kubeconfig k0s-edge.kubeconfig get nodes 2>/dev/null | grep -q " Ready"; do sleep 3; done

# ── minikube (vanilla k8s) ───────────────────────────────────────────────────
minikube status -p k8s-vanilla >/dev/null 2>&1 || \
  minikube start -p k8s-vanilla --driver=docker --kubernetes-version=v1.32.0 \
    --memory=2000 --cpus=2 --apiserver-names=host.docker.internal --addons=metrics-server
minikube update-context -p k8s-vanilla >/dev/null

register() { # name kubeconfig-args... ; prints endpoint port via $PORT
  local name=$1; shift
  local K="kubectl $*"
  $K -n kube-system create serviceaccount kubetide --dry-run=client -o yaml | $K apply -f - >/dev/null
  $K create clusterrolebinding kubetide-admin --clusterrole=cluster-admin \
     --serviceaccount=kube-system:kubetide --dry-run=client -o yaml | $K apply -f - >/dev/null
  cat <<YAML | $K apply -f - >/dev/null
apiVersion: v1
kind: Secret
metadata: { name: kubetide-token, namespace: kube-system, annotations: { kubernetes.io/service-account.name: kubetide } }
type: kubernetes.io/service-account-token
YAML
  local tok=""
  until [ -n "$tok" ]; do sleep 1; tok=$($K -n kube-system get secret kubetide-token -o jsonpath='{.data.token}' | base64 -d); done
  local ca; ca=$($K -n kube-system get secret kubetide-token -o jsonpath='{.data.ca\.crt}' | base64 -d)
  local jwt; jwt=$(curl -s -X POST "$API/api/auth/login" -H 'Content-Type: application/json' \
     -d "{\"username\":\"${ADMIN_USER:-admin}\",\"password\":\"${ADMIN_PASS:-admin}\"}" | sed -E 's/.*"token":"([^"]+)".*/\1/')
  if curl -s "$API/api/clusters" -H "Authorization: Bearer $jwt" | grep -q "\"name\":\"$name\""; then
    echo "$name already registered"; return
  fi
  python -c 'import json,sys; print(json.dumps({"name":sys.argv[1],"api_endpoint":sys.argv[2],"ca_cert":sys.argv[3],"token":sys.argv[4]}))' \
     "$name" "https://host.docker.internal:$PORT" "$ca" "$tok" > .register.json
  curl -s -X POST "$API/api/clusters" -H "Authorization: Bearer $jwt" -H 'Content-Type: application/json' \
     --data-binary @.register.json | head -c 300; echo
  rm -f .register.json
}

PORT=6553 register k0s-edge --kubeconfig k0s-edge.kubeconfig
PORT=$(docker port k8s-vanilla 8443/tcp | head -1 | sed 's/.*://') register k8s-vanilla --context k8s-vanilla
echo DONE
