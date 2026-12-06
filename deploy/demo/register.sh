#!/bin/sh
# Registers the demo k3s clusters with Kubetide. Runs once in docker-compose.demo.yml
# (in the rancher/k3s image, which has kubectl, wget and busybox tools).
#
# For each cluster: wait for its kubeconfig and API, create a cluster-admin service
# account with a long-lived token, then add the cluster through the Kubetide API.
# Clusters that are already registered are skipped, so re-running is safe.
set -eu

KUBETIDE=${KUBETIDE_URL:-http://backend:8080}
USER=${ADMIN_USER:-admin}
PASS=${ADMIN_PASS:-admin}

log() { echo "[register] $*"; }

# login → JWT
api_token() {
  wget -qO- --header 'Content-Type: application/json' \
    --post-data "{\"username\":\"$USER\",\"password\":\"$PASS\"}" "$KUBETIDE/api/auth/login" |
    sed -n 's/.*"token":"\([^"]*\)".*/\1/p'
}

log "waiting for Kubetide at $KUBETIDE"
until wget -qO- "$KUBETIDE/api/health" >/dev/null 2>&1; do sleep 2; done
JWT=$(api_token)
[ -n "$JWT" ] || { log "login failed"; exit 1; }

# register <display name> <service host> <kubeconfig path>
register() {
  name=$1 host=$2 kubeconfig=$3
  existing=$(wget -qO- --header "Authorization: Bearer $JWT" "$KUBETIDE/api/clusters")
  if echo "$existing" | grep -q "\"name\":\"$name\""; then
    log "$name already registered"
    return
  fi

  log "$name: waiting for kubeconfig"
  until [ -s "$kubeconfig" ]; do sleep 2; done
  kc=/tmp/$name.kubeconfig
  sed "s#server: https://127.0.0.1:6443#server: https://$host:6443#" "$kubeconfig" >"$kc"
  k() { kubectl --kubeconfig "$kc" "$@"; }

  log "$name: waiting for the API server"
  until k get --raw /readyz >/dev/null 2>&1; do sleep 2; done

  k -n kube-system create serviceaccount kubetide 2>/dev/null || true
  k create clusterrolebinding kubetide --clusterrole cluster-admin \
    --serviceaccount kube-system:kubetide 2>/dev/null || true
  k apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Secret
metadata:
  name: kubetide-token
  namespace: kube-system
  annotations:
    kubernetes.io/service-account.name: kubetide
type: kubernetes.io/service-account-token
EOF
  token=""
  until [ -n "$token" ]; do
    token=$(k -n kube-system get secret kubetide-token -o jsonpath='{.data.token}' 2>/dev/null | base64 -d 2>/dev/null || true)
    [ -n "$token" ] || sleep 2
  done

  # CA as a JSON string: PEM with escaped newlines
  ca=$(sed -n 's/^ *certificate-authority-data: *//p' "$kc" | base64 -d | awk '{printf "%s\\n", $0}')

  body="{\"name\":\"$name\",\"api_endpoint\":\"https://$host:6443\",\"token\":\"$token\",\"ca_cert\":\"$ca\"}"
  log "$name: registering"
  # retried: the node may still be coming up when the API first answers
  for i in 1 2 3 4 5 6 7 8 9 10; do
    if wget -qO- --header 'Content-Type: application/json' --header "Authorization: Bearer $JWT" \
      --post-data "$body" "$KUBETIDE/api/clusters" >/dev/null 2>&1; then
      log "$name: registered"
      return
    fi
    sleep 5
  done
  log "$name: registration failed"
  exit 1
}

register demo-dev k3s-dev /kubeconfig/dev/kubeconfig.yaml
register demo-prod k3s-prod /kubeconfig/prod/kubeconfig.yaml
log "done — open Kubetide and log in as $USER"
