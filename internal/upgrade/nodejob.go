package upgrade

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Node-job upgrades: for distros that system-upgrade-controller can't handle (kubeadm, k0s),
// Kubetide runs one privileged, host-PID pod per node that nsenters into the host and performs
// the distro's own upgrade procedure. The engine drives ordering, cordon/drain and verification.

const nodeJobNamespace = "kubetide-system"
const doneMarker = "KTIDE_DONE"

func nodeJobImage() string {
	if img := os.Getenv("KUBETIDE_NODE_IMAGE"); img != "" {
		return img
	}
	return "busybox:1.36"
}

// NodeProgress is persisted on the job so the UI can render per-node state.
type NodeProgress struct {
	Name       string     `json:"name"`
	Role       string     `json:"role"` // control-plane | worker
	From       string     `json:"from"`
	To         string     `json:"to"`
	Current    string     `json:"current"`
	Phase      string     `json:"phase"` // pending | draining | upgrading | verifying | done | failed | skipped
	Message    string     `json:"message,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type progressTracker struct {
	mu    sync.Mutex
	nodes []NodeProgress
	save  func(string)
}

func (p *progressTracker) set(name string, fn func(*NodeProgress)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.nodes {
		if p.nodes[i].Name == name {
			fn(&p.nodes[i])
		}
	}
	b, _ := json.Marshal(p.nodes)
	p.save(string(b))
}

func (e *Engine) newTracker(jobID string, nodes []corev1.Node, from, to string) *progressTracker {
	t := &progressTracker{save: func(s string) { _ = e.store.UpdateNodeProgress(jobID, s) }}
	for _, n := range nodes {
		role := "worker"
		if isControlPlane(n) {
			role = "control-plane"
		}
		t.nodes = append(t.nodes, NodeProgress{
			Name: n.Name, Role: role, From: n.Status.NodeInfo.KubeletVersion, To: to,
			Current: n.Status.NodeInfo.KubeletVersion, Phase: "pending",
		})
	}
	t.set("", func(*NodeProgress) {}) // persist initial state
	return t
}

func isControlPlane(n corev1.Node) bool {
	_, cp := n.Labels["node-role.kubernetes.io/control-plane"]
	_, m := n.Labels["node-role.kubernetes.io/master"]
	return cp || m
}

// sameVersion compares the Kubernetes core version (v1.32.3) ignoring distro build metadata,
// because kubelets report e.g. "v1.32.3+k0s" for target "v1.32.3+k0s.0".
func sameVersion(kubelet, target string) bool {
	core := func(v string) string { return strings.SplitN(strings.SplitN(v, "+", 2)[0], "-", 2)[0] }
	return core(kubelet) == core(target)
}

// runNodeJobUpgrade upgrades every node with the given method (kubeadm or k0s).
func (e *Engine) runNodeJobUpgrade(ctx context.Context, jobID string, client *k8s.ClusterClient, method, target string, opts Options) error {
	nodeList, err := client.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	nodes := nodeList.Items
	sort.SliceStable(nodes, func(i, j int) bool {
		ci, cj := isControlPlane(nodes[i]), isControlPlane(nodes[j])
		if ci != cj {
			return ci
		}
		return nodes[i].Name < nodes[j].Name
	})
	tracker := e.newTracker(jobID, nodes, "", target)
	multiNode := len(nodes) > 1

	if err := ensureNamespace(ctx, client, nodeJobNamespace); err != nil {
		return fmt.Errorf("ensure namespace: %w", err)
	}

	e.log(jobID, "info", "engine", fmt.Sprintf("Upgrade method: %s · node image %s · %d node(s) · workers %d at a time · cordon=%t drain(cp)=%t drain(workers)=%t",
		method, opts.NodeImage, len(nodes), opts.AgentConcurrency, opts.Cordon, opts.DrainServers, opts.DrainAgents))

	var cps, workers []corev1.Node
	for _, n := range nodes {
		if isControlPlane(n) {
			cps = append(cps, n)
		} else {
			workers = append(workers, n)
		}
	}

	// Control plane: strictly one at a time. The first one runs `kubeadm upgrade apply`.
	for i, n := range cps {
		mode := "node"
		if i == 0 {
			mode = "apply"
		}
		if err := e.upgradeOneNode(ctx, jobID, client, tracker, n, method, mode, target, opts, multiNode && opts.Cordon, multiNode && opts.DrainServers); err != nil {
			return err
		}
	}

	// Workers: agent_concurrency at a time.
	batch := opts.AgentConcurrency
	if batch < 1 {
		batch = 1
	}
	for i := 0; i < len(workers); i += batch {
		end := i + batch
		if end > len(workers) {
			end = len(workers)
		}
		var wg sync.WaitGroup
		errs := make([]error, end-i)
		for j, n := range workers[i:end] {
			wg.Add(1)
			go func(j int, n corev1.Node) {
				defer wg.Done()
				errs[j] = e.upgradeOneNode(ctx, jobID, client, tracker, n, method, "node", target, opts, multiNode && opts.Cordon, multiNode && opts.DrainAgents)
			}(j, n)
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) upgradeOneNode(ctx context.Context, jobID string, client *k8s.ClusterClient, t *progressTracker,
	node corev1.Node, method, mode, target string, opts Options, cordon, drain bool) error {

	name := node.Name
	src := "node/" + name
	now := time.Now()
	if sameVersion(node.Status.NodeInfo.KubeletVersion, target) {
		e.log(jobID, "info", src, "already at "+node.Status.NodeInfo.KubeletVersion+", skipping")
		t.set(name, func(p *NodeProgress) { p.Phase = "skipped"; p.FinishedAt = &now })
		return nil
	}
	t.set(name, func(p *NodeProgress) { p.Phase = "draining"; p.StartedAt = &now })

	podName := podNameFor(jobID, name)
	fail := func(err error) error {
		// leave the node schedulable and remove the pod; its output is already in the job log
		if cordon {
			_ = setUnschedulable(context.Background(), client, name, false)
		}
		_ = client.Clientset.CoreV1().Pods(nodeJobNamespace).Delete(context.Background(), podName, metav1.DeleteOptions{})
		fin := time.Now()
		t.set(name, func(p *NodeProgress) { p.Phase = "failed"; p.Message = err.Error(); p.FinishedAt = &fin })
		return fmt.Errorf("node %s: %w", name, err)
	}

	// 1. cordon + drain (never on single-node clusters: nowhere to move pods)
	if cordon {
		e.log(jobID, "info", src, "cordoning")
		if err := setUnschedulable(ctx, client, name, true); err != nil {
			return fail(fmt.Errorf("cordon: %w", err))
		}
	}
	if drain {
		e.log(jobID, "info", src, fmt.Sprintf("draining (timeout %ds, %s)", opts.Drain.TimeoutSeconds, map[bool]string{true: "delete", false: "evict"}[opts.Drain.DisableEviction]))
		if n, err := drainNode(ctx, client, name, opts.Drain); err != nil {
			if !opts.Drain.Force {
				return fail(fmt.Errorf("drain: %w (enable drain.force to continue anyway)", err))
			}
			e.log(jobID, "warn", src, fmt.Sprintf("drain incomplete after removing %d pods: %v — continuing (force)", n, err))
		} else {
			e.log(jobID, "info", src, fmt.Sprintf("drained %d pod(s)", n))
		}
	}
	if !cordon && !drain {
		e.log(jobID, "info", src, "cordon/drain disabled (or single-node cluster): workloads will see a brief disruption")
	}

	// 2. run the upgrade pod
	t.set(name, func(p *NodeProgress) { p.Phase = "upgrading" })
	script, err := nodeScript(method, mode, target)
	if err != nil {
		return fail(err)
	}
	_ = client.Clientset.CoreV1().Pods(nodeJobNamespace).Delete(ctx, podName, metav1.DeleteOptions{})
	waitGone(ctx, client, podName)
	if _, err := client.Clientset.CoreV1().Pods(nodeJobNamespace).Create(ctx, UpgradePod(podName, name, jobID, script, opts.NodeImage), metav1.CreateOptions{}); err != nil {
		return fail(fmt.Errorf("create upgrade pod: %w", err))
	}
	step := "k0s binary swap"
	if method == k8s.MethodKubeadm {
		step = "kubeadm upgrade " + mode
	}
	e.log(jobID, "info", src, fmt.Sprintf("started upgrade pod %s/%s (%s)", nodeJobNamespace, podName, step))

	sawDone := make(chan struct{}, 1)
	logCtx, stopLogs := context.WithCancel(ctx)
	defer stopLogs()
	go e.followPodLogs(logCtx, jobID, client, podName, src, sawDone)

	// 3. wait: pod Succeeded (kubeadm) or done-marker / version match (k0s restarts the node agent,
	// which can take the API server and the pod with it).
	limit := time.Duration(opts.AgentTimeoutMinutes) * time.Minute
	if isControlPlane(node) {
		limit = time.Duration(opts.ServerTimeoutMinutes) * time.Minute
	}
	deadline := time.Now().Add(limit)
	done := false
	apiDown := false
	for !done {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-sawDone:
			if method == k8s.MethodK0s {
				done = true
			}
		case <-time.After(5 * time.Second):
		}
		if time.Now().After(deadline) {
			return fail(fmt.Errorf("timed out waiting for upgrade pod"))
		}
		pod, err := client.Clientset.CoreV1().Pods(nodeJobNamespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			if !apiDown && !apierrors.IsNotFound(err) {
				apiDown = true
				e.log(jobID, "warn", src, "API server unreachable (expected while the control plane restarts) — waiting")
			}
			if method == k8s.MethodK0s && apiDown {
				done = true // node agent is restarting with the new binary
			}
			continue
		}
		if apiDown {
			apiDown = false
			e.log(jobID, "info", src, "API server reachable again")
		}
		switch pod.Status.Phase {
		case corev1.PodSucceeded:
			done = true
		case corev1.PodFailed:
			return fail(fmt.Errorf("upgrade pod failed: %s", e.podFailureReason(ctx, jobID, client, podName, src)))
		case corev1.PodPending:
			for _, cs := range pod.Status.ContainerStatuses {
				if w := cs.State.Waiting; w != nil && (w.Reason == "ErrImagePull" || w.Reason == "ImagePullBackOff") {
					e.log(jobID, "warn", src, fmt.Sprintf("cannot pull %s yet (%s), retrying", opts.NodeImage, w.Reason))
				}
			}
		}
	}

	// 4. verify kubelet reports the new version and the node is Ready
	t.set(name, func(p *NodeProgress) { p.Phase = "verifying" })
	e.log(jobID, "info", src, "waiting for kubelet to report "+target)
	verifyDeadline := time.Now().Add(10 * time.Minute)
	for {
		if time.Now().After(verifyDeadline) {
			return fail(fmt.Errorf("node did not report %s within 10m", target))
		}
		n, err := client.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			v := n.Status.NodeInfo.KubeletVersion
			t.set(name, func(p *NodeProgress) { p.Current = v })
			if sameVersion(v, target) && nodeReady(*n) {
				e.log(jobID, "info", src, "kubelet "+v+" Ready")
				break
			}
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}

	// 5. uncordon + clean up
	if cordon {
		if err := setUnschedulable(ctx, client, name, false); err != nil {
			e.log(jobID, "warn", src, "uncordon failed: "+err.Error())
		} else {
			e.log(jobID, "info", src, "uncordoned")
		}
	}
	_ = client.Clientset.CoreV1().Pods(nodeJobNamespace).Delete(context.Background(), podName, metav1.DeleteOptions{})
	fin := time.Now()
	t.set(name, func(p *NodeProgress) { p.Phase = "done"; p.FinishedAt = &fin; p.Message = "" })
	e.log(jobID, "info", src, "node upgraded ✓")
	return nil
}

// followPodLogs streams the upgrade pod's output into the job log. The API server may go away
// mid-upgrade, so the stream is re-opened and already-seen lines are skipped.
func (e *Engine) followPodLogs(ctx context.Context, jobID string, client *k8s.ClusterClient, podName, src string, sawDone chan<- struct{}) {
	seen := 0
	for ctx.Err() == nil {
		req := client.Clientset.CoreV1().Pods(nodeJobNamespace).GetLogs(podName, &corev1.PodLogOptions{Follow: true})
		stream, err := req.Stream(ctx)
		if err != nil {
			time.Sleep(3 * time.Second)
			continue
		}
		sc := bufio.NewScanner(stream)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		i := 0
		for sc.Scan() {
			i++
			if i <= seen {
				continue
			}
			seen = i
			line := strings.TrimRight(sc.Text(), "\r")
			if line == "" {
				continue
			}
			if strings.Contains(line, doneMarker) {
				select {
				case sawDone <- struct{}{}:
				default:
				}
				continue
			}
			level := "info"
			l := strings.ToLower(line)
			if strings.HasPrefix(l, "error") || strings.Contains(l, "[error") || strings.Contains(l, "fatal") ||
				strings.Contains(l, "permission denied") || strings.Contains(l, "not found") {
				level = "error"
			} else if strings.Contains(l, "warn") {
				level = "warn"
			}
			e.log(jobID, level, src, line)
		}
		stream.Close()
		// Stream ended: either the container exited or the connection dropped.
		pod, err := client.Clientset.CoreV1().Pods(nodeJobNamespace).Get(ctx, podName, metav1.GetOptions{})
		if err == nil && (pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed) {
			return
		}
		time.Sleep(3 * time.Second)
	}
}

// UpgradePod is the privileged per-node pod used by the kubeadm and k0s methods.
func UpgradePod(name, node, jobID, script, image string) *corev1.Pod {
	privileged := true
	grace := int64(5)
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: nodeJobNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "kubetide",
				"kubetide.io/job":              jobID[:8],
			},
		},
		Spec: corev1.PodSpec{
			NodeName:                      node,
			HostPID:                       true,
			HostNetwork:                   true,
			RestartPolicy:                 corev1.RestartPolicyNever,
			PriorityClassName:             "system-node-critical",
			TerminationGracePeriodSeconds: &grace,
			Tolerations:                   []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
			Containers: []corev1.Container{{
				Name:            "upgrade",
				Image:           image,
				ImagePullPolicy: corev1.PullIfNotPresent,
				SecurityContext: &corev1.SecurityContext{Privileged: &privileged},
				Command:         []string{"nsenter", "-t", "1", "-m", "-u", "-i", "-n", "-p", "--", "sh", "-c", script},
			}},
		},
	}
}

func podNameFor(jobID, node string) string {
	h := sha1.Sum([]byte(node))
	return fmt.Sprintf("ktide-upgrade-%s-%s", jobID[:8], hex.EncodeToString(h[:])[:6])
}

func waitGone(ctx context.Context, client *k8s.ClusterClient, podName string) {
	for i := 0; i < 20; i++ {
		_, err := client.Clientset.CoreV1().Pods(nodeJobNamespace).Get(ctx, podName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return
		}
		time.Sleep(time.Second)
	}
}

func nodeReady(n corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func ensureNamespace(ctx context.Context, c *k8s.ClusterClient, name string) error {
	_, err := c.Clientset.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = c.Clientset.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
				"pod-security.kubernetes.io/enforce": "privileged",
			}},
		}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return nil
		}
	}
	return err
}

func setUnschedulable(ctx context.Context, c *k8s.ClusterClient, node string, v bool) error {
	patch := fmt.Sprintf(`{"spec":{"unschedulable":%t}}`, v)
	_, err := c.Clientset.CoreV1().Nodes().Patch(ctx, node, types.StrategicMergePatchType, []byte(patch), metav1.PatchOptions{})
	return err
}

// drainNode evicts every pod on the node except DaemonSet pods, static/mirror pods and
// Kubetide's own upgrade pods, then waits for them to go away.
func drainNode(ctx context.Context, c *k8s.ClusterClient, node string, d DrainOptions) (int, error) {
	timeout := time.Duration(d.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 24 * time.Hour
	}
	only := parseSelector(d.PodSelector)
	pods, err := c.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + node})
	if err != nil {
		return 0, err
	}
	var targets []corev1.Pod
	for _, p := range pods.Items {
		if p.Namespace == nodeJobNamespace || p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			continue
		}
		if _, mirror := p.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
			continue
		}
		ds := false
		for _, o := range p.OwnerReferences {
			if o.Kind == "DaemonSet" {
				ds = true
			}
		}
		if ds && d.IgnoreDaemonSets {
			continue
		}
		matches := true
		for k, v := range only {
			if p.Labels[k] != v {
				matches = false
			}
		}
		if !matches {
			continue
		}
		if !d.DeleteEmptydirData {
			for _, v := range p.Spec.Volumes {
				if v.EmptyDir != nil {
					return 0, fmt.Errorf("pod %s/%s uses emptyDir (local data would be lost); enable drain.delete_emptydir_data", p.Namespace, p.Name)
				}
			}
		}
		targets = append(targets, p)
	}

	deadline := time.Now().Add(timeout)
	remaining := targets
	for len(remaining) > 0 {
		var next []corev1.Pod
		for _, p := range remaining {
			var err error
			var grace *int64
			if d.GracePeriodSeconds >= 0 {
				g := int64(d.GracePeriodSeconds)
				grace = &g
			}
			if d.DisableEviction {
				err = c.Clientset.CoreV1().Pods(p.Namespace).Delete(ctx, p.Name, metav1.DeleteOptions{GracePeriodSeconds: grace})
			} else {
				ev := &policyv1.Eviction{ObjectMeta: metav1.ObjectMeta{Name: p.Name, Namespace: p.Namespace},
					DeleteOptions: &metav1.DeleteOptions{GracePeriodSeconds: grace}}
				err = c.Clientset.PolicyV1().Evictions(p.Namespace).Evict(ctx, ev)
			}
			if err != nil && !apierrors.IsNotFound(err) {
				next = append(next, p) // PDB blocked (429) or transient error — retry
			}
		}
		remaining = next
		if len(remaining) == 0 {
			break
		}
		if time.Now().After(deadline) {
			return len(targets) - len(remaining), fmt.Errorf("%d pod(s) could not be evicted (PodDisruptionBudget?)", len(remaining))
		}
		time.Sleep(5 * time.Second)
	}
	return len(targets), nil
}

// ── node scripts ─────────────────────────────────────────────────────────────

const scriptPrelude = `set -eu
ARCH=$(uname -m); case "$ARCH" in x86_64) ARCH=amd64;; aarch64|arm64) ARCH=arm64;; esac
# dl URL DEST — aborts a stalled transfer (<10 KB/s for 30s) and retries, instead of hanging forever
dl() {
  i=1
  while [ $i -le 5 ]; do
    if command -v curl >/dev/null 2>&1; then
      curl -fsSL --connect-timeout 20 --speed-limit 10240 --speed-time 30 --max-time 900 -o "$2" "$1" && { echo "  downloaded $(basename "$2") ($(du -h "$2" | cut -f1))"; return 0; }
    else
      wget -q -T 30 -O "$2" "$1" && { echo "  downloaded $(basename "$2") ($(du -h "$2" | cut -f1))"; return 0; }
    fi
    echo "  download of $1 stalled or failed (attempt $i/5), retrying in $((i * 5))s"
    sleep $((i * 5)); i=$((i + 1))
  done
  echo "ERROR: could not download $1 — check the node's internet access / DNS"
  return 1
}
`

const kubeadmScript = scriptPrelude + `V="__VERSION__"; MODE="__MODE__"
# /tmp is often mounted noexec — stage binaries under /var/lib instead.
mkdir -p /var/lib/kubetide && TMP=$(mktemp -d /var/lib/kubetide/run.XXXXXX)
trap 'rm -rf "$TMP"' EXIT
echo "[1/5] downloading kubeadm $V ($ARCH)"
dl "https://dl.k8s.io/release/$V/bin/linux/$ARCH/kubeadm" "$TMP/kubeadm"; chmod +x "$TMP/kubeadm"
KV=$("$TMP/kubeadm" version -o short) || { echo "ERROR: downloaded kubeadm does not run"; exit 1; }
echo "kubeadm $KV"
if [ "$MODE" = apply ]; then
  echo "[2/5] kubeadm upgrade plan"
  "$TMP/kubeadm" upgrade plan "$V" --ignore-preflight-errors=all 2>&1 | grep -E "^(kube|etcd|coredns|Upgrade to|COMPONENT|\[)" | head -n 30 || true
  echo "[3/5] kubeadm upgrade apply $V (control-plane static pods will restart)"
  "$TMP/kubeadm" upgrade apply "$V" -y --ignore-preflight-errors=all 2>&1
else
  echo "[2/5] (secondary node) skipping plan"
  echo "[3/5] kubeadm upgrade node"
  "$TMP/kubeadm" upgrade node --ignore-preflight-errors=all 2>&1
fi
echo "[4/5] replacing kubelet / kubectl / kubeadm binaries"
KUBELET=$(systemctl show -p ExecStart kubelet 2>/dev/null | sed -n 's/.*path=\([^ ;]*\).*/\1/p' | head -n1)
[ -n "$KUBELET" ] || KUBELET=$(command -v kubelet)
DIR=$(dirname "$KUBELET")
dl "https://dl.k8s.io/release/$V/bin/linux/$ARCH/kubelet" "$TMP/kubelet"
for b in kubelet kubeadm kubectl; do
  DEST="$DIR/$b"; [ "$b" = kubelet ] && DEST="$KUBELET"
  [ -e "$DEST" ] || { [ "$b" = kubelet ] || continue; }
  [ -f "$TMP/$b" ] || dl "https://dl.k8s.io/release/$V/bin/linux/$ARCH/$b" "$TMP/$b"
  chmod 0755 "$TMP/$b"; cp "$TMP/$b" "$DEST.ktide-new"; mv -f "$DEST.ktide-new" "$DEST"
  echo "  installed $b -> $DEST"
done
echo "[5/5] restarting kubelet"
systemctl daemon-reload
systemctl restart kubelet
sleep 3
echo "kubelet $(systemctl is-active kubelet)"
echo ` + doneMarker + `
`

const k0sScript = scriptPrelude + `V="__VERSION__"
BIN=$(command -v k0s || echo /usr/local/bin/k0s)
URLV=$(echo "$V" | sed 's/+/%2B/g')
echo "[1/4] current: $($BIN version)"
echo "[2/4] downloading k0s $V ($ARCH)"
dl "https://github.com/k0sproject/k0s/releases/download/$URLV/k0s-$URLV-$ARCH" "$BIN.ktide-new"
chmod 0755 "$BIN.ktide-new"
echo "  downloaded: $($BIN.ktide-new version)"
echo "[3/4] installing $BIN"
mv -f "$BIN.ktide-new" "$BIN"
echo "[4/4] restarting k0s (the API server will be briefly unavailable)"
echo ` + doneMarker + `
sleep 2
if command -v systemctl >/dev/null 2>&1 && systemctl list-unit-files 2>/dev/null | grep -q '^k0scontroller'; then
  systemctl restart k0scontroller
elif command -v systemctl >/dev/null 2>&1 && systemctl list-unit-files 2>/dev/null | grep -q '^k0sworker'; then
  systemctl restart k0sworker
elif command -v rc-service >/dev/null 2>&1 && rc-service -l 2>/dev/null | grep -q k0s; then
  rc-service k0scontroller restart 2>/dev/null || rc-service k0sworker restart
else
  # k0s running as PID 1's child (e.g. in a container): stop it and let the supervisor restart it
  kill -TERM 1
fi
`

func nodeScript(method, mode, target string) (string, error) {
	if !strings.HasPrefix(target, "v") || strings.ContainsAny(target, " \"'`$;&|\\") {
		return "", fmt.Errorf("invalid target version %q", target)
	}
	switch method {
	case k8s.MethodKubeadm:
		core := strings.SplitN(target, "+", 2)[0]
		return strings.NewReplacer("__VERSION__", core, "__MODE__", mode).Replace(kubeadmScript), nil
	case k8s.MethodK0s:
		v := target
		if !strings.Contains(v, "+k0s") {
			v += "+k0s.0"
		}
		return strings.NewReplacer("__VERSION__", v).Replace(k0sScript), nil
	}
	return "", fmt.Errorf("unsupported method %q", method)
}

// podFailureReason re-reads the tail of a failed upgrade pod. Its last lines often never reached
// the job log because the API server was down while they were written (e.g. kubeadm rolling
// etcd back). Error lines are logged and the most specific one is returned as the reason.
func (e *Engine) podFailureReason(ctx context.Context, jobID string, client *k8s.ClusterClient, podName, src string) string {
	tail := int64(40)
	raw, err := client.Clientset.CoreV1().Pods(nodeJobNamespace).GetLogs(podName, &corev1.PodLogOptions{TailLines: &tail}).DoRaw(ctx)
	if err != nil {
		return "see node log above"
	}
	reason := ""
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		ll := strings.ToLower(l)
		if strings.HasPrefix(ll, "error") || strings.Contains(ll, "failed to") || strings.Contains(ll, "rolled back") ||
			strings.Contains(ll, "fatal") || strings.HasPrefix(l, "ERROR") {
			e.log(jobID, "error", src, l)
			if strings.HasPrefix(ll, "error") || reason == "" {
				reason = l
			}
		}
	}
	if reason == "" {
		return "see node log above"
	}
	reason = strings.TrimPrefix(strings.TrimPrefix(reason, "error: "), "ERROR: ")
	if len(reason) > 300 {
		reason = reason[:300] + "…"
	}
	return reason
}
