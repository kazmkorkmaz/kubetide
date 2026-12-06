package handlers

import (
	"fmt"
	"strings"

	"github.com/kubetide/kubetide/internal/tunnel"
)

// AgentManifest returns the Kubernetes objects that run the Kubetide agent in a cluster.
//
// The agent gets cluster-admin: Kubetide manages upgrades (SUC plans, drains, node reads),
// which already needs broad rights — the same as the service-account token of a directly
// connected cluster. The token is in a Secret so it does not show in the Deployment.
func AgentManifest(image, serverURL, clusterID, token string) string {
	q := func(s string) string { return fmt.Sprintf("%q", s) }
	return strings.TrimLeft(fmt.Sprintf(`
apiVersion: v1
kind: Namespace
metadata:
  name: kubetide-agent
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: kubetide-agent
  namespace: kubetide-agent
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: kubetide-agent
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cluster-admin
subjects:
  - kind: ServiceAccount
    name: kubetide-agent
    namespace: kubetide-agent
---
apiVersion: v1
kind: Secret
metadata:
  name: kubetide-agent
  namespace: kubetide-agent
type: Opaque
stringData:
  server-url: %s
  cluster-id: %s
  token: %s
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: kubetide-agent
  namespace: kubetide-agent
  labels:
    app.kubernetes.io/name: kubetide-agent
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: kubetide-agent
  template:
    metadata:
      labels:
        app.kubernetes.io/name: kubetide-agent
      annotations:
        kubetide.io/token-hash: %s
    spec:
      serviceAccountName: kubetide-agent
      priorityClassName: system-cluster-critical
      # may run on control-plane nodes and on cordoned nodes (upgrades cordon them); not on
      # NotReady nodes, where it could not run
      tolerations:
        - key: node.kubernetes.io/unschedulable
          operator: Exists
        - key: node-role.kubernetes.io/control-plane
          operator: Exists
        - key: node-role.kubernetes.io/master
          operator: Exists
        - key: CriticalAddonsOnly
          operator: Exists
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: agent
          image: %s
          imagePullPolicy: IfNotPresent
          env:
            - name: KUBETIDE_URL
              valueFrom: {secretKeyRef: {name: kubetide-agent, key: server-url}}
            - name: KUBETIDE_CLUSTER_ID
              valueFrom: {secretKeyRef: {name: kubetide-agent, key: cluster-id}}
            - name: KUBETIDE_TOKEN
              valueFrom: {secretKeyRef: {name: kubetide-agent, key: token}}
          resources:
            requests: {cpu: 20m, memory: 32Mi}
            limits: {memory: 256Mi}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: ["ALL"]}
`, q(serverURL), q(clusterID), q(token), q(shortHash(token)), image), "\n")
}

// shortHash changes the pod template when the token is rotated, so the agent restarts with
// it. It is derived from the token's hash, never from the token itself.
func shortHash(token string) string {
	return tunnel.HashToken(token)[:12]
}
