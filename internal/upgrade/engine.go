package upgrade

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/health"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/store"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type Engine struct {
	store       *store.Store
	k8sMgr      *k8s.Manager
	broadcaster *Broadcaster
	active      map[string]context.CancelFunc
	mu          sync.Mutex

	// ReplicaID identifies this Kubetide instance as the runner of the jobs it claims.
	ReplicaID string
	// MaxConcurrent caps the upgrades this replica runs at once (0 = no limit).
	MaxConcurrent int

	// Events receives notifications about job state changes.
	Events notify.Sink

	// OnJobDone is called (in its own goroutine) when a job stops running, so the cluster
	// inventory can pick up the new version right away.
	OnJobDone func(clusterID string)
}

func NewEngine(s *store.Store, m *k8s.Manager, b *Broadcaster) *Engine {
	return &Engine{
		store:       s,
		k8sMgr:      m,
		broadcaster: b,
		active:      make(map[string]context.CancelFunc),
		Events:      notify.Nop,
	}
}

const (
	jobHeartbeatEvery = 15 * time.Second
	jobStaleAfter     = 2 * time.Minute // a running job without heartbeat for this long lost its replica
)

// Run is the background loop that picks up approved jobs. Several replicas may run it: a
// job is claimed atomically, so exactly one replica executes it.
func (e *Engine) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	recover := time.NewTicker(30 * time.Second)
	defer recover.Stop()

	// jobs this replica was running before it restarted can't be resumed
	e.recoverOrphans(true)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.processApprovedJobs(ctx)
		case <-recover.C:
			e.recoverOrphans(false) // jobs of replicas that died
		}
	}
}

func (e *Engine) recoverOrphans(own bool) {
	runner := ""
	if own {
		runner = e.ReplicaID
	}
	jobs, err := e.store.FailOrphanedJobs(runner, time.Now().Add(-jobStaleAfter))
	if err != nil {
		return
	}
	for _, j := range jobs {
		e.log(j.ID, "error", "engine", "The Kubetide replica running this upgrade stopped (restart or crash). Job marked as failed — check the cluster's state and start a new upgrade.")
	}
}

func (e *Engine) runningCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.active)
}

func (e *Engine) processApprovedJobs(ctx context.Context) {
	jobs, err := e.store.ListApprovedJobs()
	if err != nil {
		return
	}
	for _, j := range jobs {
		if e.MaxConcurrent > 0 && e.runningCount() >= e.MaxConcurrent {
			return // the remaining approved jobs wait for a free slot (here or on another replica)
		}
		e.mu.Lock()
		_, running := e.active[j.ID]
		e.mu.Unlock()
		if running || !e.store.ClaimJob(j.ID, e.ReplicaID) {
			continue // another replica won the claim
		}
		jobCtx, cancel := context.WithCancel(ctx)
		e.mu.Lock()
		e.active[j.ID] = cancel
		e.mu.Unlock()
		go e.heartbeat(jobCtx, cancel, j.ID)
		go e.runJob(jobCtx, j.ID)
	}
}

// heartbeat keeps the job's ownership alive and stops it when its status changed elsewhere
// (cancelled through another replica).
func (e *Engine) heartbeat(ctx context.Context, cancel context.CancelFunc, jobID string) {
	t := time.NewTicker(jobHeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			status, err := e.store.HeartbeatJob(jobID, e.ReplicaID)
			if err == nil && status != store.StatusInProgress {
				cancel()
				return
			}
		}
	}
}

func (e *Engine) CancelJob(jobID string) {
	e.mu.Lock()
	cancel, ok := e.active[jobID]
	e.mu.Unlock()
	if ok {
		cancel()
	}
}

func (e *Engine) RollbackJob(ctx context.Context, jobID string) error {
	job, err := e.store.GetUpgradeJob(jobID)
	if err != nil {
		return err
	}
	if job.Status != store.StatusFailed && job.Status != store.StatusCompleted {
		return fmt.Errorf("can only rollback failed or completed jobs")
	}
	if job.Method == k8s.MethodKubeadm || job.Method == k8s.MethodK0s {
		return fmt.Errorf("%s does not support downgrades; restore from an etcd/backup snapshot instead", job.Method)
	}

	client, err := e.k8sMgr.GetClient(job.ClusterID)
	if err != nil {
		return err
	}

	_ = e.store.UpdateJobStatus(jobID, store.StatusRollingBack)
	e.log(jobID, "info", "engine", fmt.Sprintf("Starting rollback to %s", job.CurrentVersion))

	opts, _ := ParseOptions(job.Options, k8s.MethodSUC, job.Strategy)
	opts.AllowMinorSkip = true
	for _, role := range []string{"server", "agent"} {
		name := fmt.Sprintf("ktide-rollback-%s-%s", role, jobID[:8])
		if err := ApplyPlan(ctx, client, opts.RenderPlan(name, role, job.CurrentVersion, job.CurrentVersion)); err != nil {
			e.log(jobID, "warn", "engine", fmt.Sprintf("Could not create %s rollback plan: %v", role, err))
		}
	}

	_ = e.store.UpdateJobStatus(jobID, store.StatusRolledBack)
	e.log(jobID, "info", "engine", "Rollback plans created. Monitor node status for progress.")
	e.jobEvent(jobID, notify.UpgradeRolledBack, notify.SeverityWarning, "Rollback started", fmt.Sprintf("Rolling back to %s.", job.CurrentVersion))
	return nil
}

func (e *Engine) runJob(ctx context.Context, jobID string) {
	defer func() {
		e.mu.Lock()
		delete(e.active, jobID)
		e.mu.Unlock()
	}()

	job, err := e.store.GetUpgradeJob(jobID)
	if err != nil {
		return
	}
	if e.OnJobDone != nil {
		defer func() { go e.OnJobDone(job.ClusterID) }()
	}

	client, err := e.k8sMgr.GetClient(job.ClusterID)
	if err != nil {
		e.failJob(jobID, "cluster client not available: "+err.Error())
		return
	}

	e.log(jobID, "info", "engine", fmt.Sprintf("Starting upgrade %s → %s using %s strategy (replica %s)", job.CurrentVersion, job.TargetVersion, job.Strategy, e.ReplicaID))
	e.jobEvent(jobID, notify.UpgradeStarted, notify.SeverityInfo, "Upgrade started", "")

	method := job.Method
	if method == "" {
		method = k8s.UpgradeMethod(k8s.DetectDistro(job.CurrentVersion))
	}
	opts, err := ParseOptions(job.Options, method, job.Strategy)
	if err != nil {
		e.failJob(jobID, err.Error())
		return
	}
	if method != k8s.MethodSUC && !k8s.NodeJobUpgradesEnabled() {
		e.failJob(jobID, "upgrade method "+method+" is disabled; Kubetide currently supports only system-upgrade-controller distros (k3s, RKE2)")
		return
	}
	var before *health.Snapshot
	if opts.HealthCheck {
		before = e.takeSnapshot(ctx, jobID, client)
	} else {
		_ = e.store.UpdateJobHealth(jobID, health.StatusSkipped, "")
	}

	if method == k8s.MethodKubeadm || method == k8s.MethodK0s {
		err = e.runNodeJobUpgrade(ctx, jobID, client, method, job.TargetVersion, opts)
	} else {
		err = e.runSUCUpgrade(ctx, jobID, client, job.CurrentVersion, job.TargetVersion, opts)
	}
	if err != nil {
		if ctx.Err() != nil {
			e.failJob(jobID, "cancelled")
		} else {
			e.failJob(jobID, err.Error())
		}
		return
	}
	e.log(jobID, "info", "engine", "All nodes upgraded successfully!")

	if before != nil {
		if err := e.validateHealth(ctx, jobID, client, before, opts); err != nil {
			if ctx.Err() != nil {
				e.failJob(jobID, "cancelled during health validation")
			} else {
				e.failJob(jobID, err.Error())
			}
			return
		}
	}
	_ = e.store.UpdateJobStatus(jobID, store.StatusCompleted)
	if j, err := e.store.GetUpgradeJob(jobID); err == nil && j.HealthStatus == health.StatusDegraded {
		e.jobEvent(jobID, notify.UpgradeDegraded, notify.SeverityWarning, "Upgrade finished with regressions",
			"All nodes are on the new version, but some workloads did not recover. Check the health report.")
	} else {
		e.jobEvent(jobID, notify.UpgradeCompleted, notify.SeverityInfo, "Upgrade completed", "All nodes upgraded and the cluster is healthy.")
	}
}

// jobEvent emits a notification about a job.
func (e *Engine) jobEvent(jobID, typ, severity, title, text string) {
	j, err := e.store.GetUpgradeJob(jobID)
	if err != nil {
		return
	}
	name := j.Cluster.Name
	if name == "" {
		name = j.ClusterID
	}
	e.Events.Emit(notify.Event{
		Type: typ, Severity: severity, Title: fmt.Sprintf("%s: %s", name, title), Text: text, Cluster: name,
		Link:   "/upgrades/" + jobID,
		Fields: map[string]string{"Cluster": name, "From": j.CurrentVersion, "To": j.TargetVersion, "Strategy": j.Strategy},
	})
}

// runSUCUpgrade rolls the cluster with two system-upgrade-controller Plans: control-plane
// nodes first, then workers. Each phase only ends when every selected node is verified.
func (e *Engine) runSUCUpgrade(ctx context.Context, jobID string, client *k8s.ClusterClient, current, target string, opts Options) (err error) {
	// On failure or cancel: stop the rollout so no further node is touched.
	defer func() {
		if err != nil {
			e.haltSUC(jobID, client)
		}
	}()
	nodes, err := client.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	if unsafe := k8s.K3dSUCUnsafeNodes(nodes.Items); len(unsafe) > 0 {
		return fmt.Errorf("k3d nodes %v cannot be upgraded with system-upgrade-controller: k3s-upgrade would overwrite /bin/sh in the node container (its arguments contain \"k3s\"); upgrade k3d clusters by changing the node image instead", unsafe)
	}
	tracker := e.newTracker(jobID, nodes.Items, current, target)

	e.log(jobID, "info", "engine", "Checking system-upgrade-controller...")
	if err := EnsureSUC(ctx, client, opts, func(msg string) { e.log(jobID, "info", "suc-install", msg) }); err != nil {
		return fmt.Errorf("system-upgrade-controller not available: %w", err)
	}
	if err := EnsureSUCNamespace(ctx, client); err != nil {
		return fmt.Errorf("ensure namespace: %w", err)
	}

	phases := []struct {
		servers bool
		role    string
		plan    string
		timeout time.Duration
	}{
		{true, "server", ServerPlanName(jobID), time.Duration(opts.ServerTimeoutMinutes) * time.Minute},
		{false, "agent", AgentPlanName(jobID), time.Duration(opts.AgentTimeoutMinutes) * time.Minute},
	}
	for _, ph := range phases {
		label := "control-plane"
		if !ph.servers {
			label = "worker"
		}
		names, err := LabelNodesForPlan(ctx, client, ph.servers)
		if err != nil {
			return fmt.Errorf("label %s nodes: %w", label, err)
		}
		if len(names) == 0 {
			e.log(jobID, "info", "engine", fmt.Sprintf("No %s nodes — skipping the %s plan", label, ph.role))
			continue
		}
		plan := opts.RenderPlan(ph.plan, ph.role, current, target)
		spec, _ := plan.Object["spec"].(map[string]interface{})
		_, drains := spec["drain"]
		e.log(jobID, "info", "engine", fmt.Sprintf("Applying %s plan %s for %d node(s): concurrency=%v cordon=%t drain=%t image=%s:%s",
			ph.role, ph.plan, len(names), spec["concurrency"], opts.Cordon, drains, opts.upgradeImage(current), strings.ReplaceAll(target, "+", "-")))
		if err := ApplyPlan(ctx, client, plan); err != nil {
			return fmt.Errorf("apply %s plan: %w", ph.role, err)
		}
		if err := e.waitForPlan(ctx, client, jobID, tracker, ph.plan, target, ph.timeout); err != nil {
			return fmt.Errorf("%s nodes: %w", label, err)
		}
		e.log(jobID, "info", "engine", fmt.Sprintf("All %s nodes upgraded and verified", label))
		_ = DeleteUpgradePlan(context.Background(), client, ph.plan)
	}
	return nil
}

// haltSUC deletes the job's plans, so system-upgrade-controller upgrades no further node,
// and reports nodes left cordoned. Nodes already upgraded keep the new version.
func (e *Engine) haltSUC(jobID string, client *k8s.ClusterClient) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, p := range []string{ServerPlanName(jobID), AgentPlanName(jobID)} {
		if err := DeleteUpgradePlan(ctx, client, p); err != nil {
			e.log(jobID, "error", "engine", fmt.Sprintf("Could not delete plan %s — delete it by hand to stop the rollout: kubectl -n %s delete plan %s (%v)", p, sucNamespace, p, err))
		}
	}
	e.log(jobID, "warn", "engine", "Rollout stopped: upgrade plans deleted, no further node will be upgraded. Nodes already upgraded keep the new version.")
	nodes, err := client.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	var cordoned []string
	for _, n := range nodes.Items {
		if n.Spec.Unschedulable {
			cordoned = append(cordoned, n.Name)
		}
	}
	if len(cordoned) > 0 {
		e.log(jobID, "warn", "engine", fmt.Sprintf("Cordoned node(s): %s. Check them, then make them schedulable again: kubectl uncordon %s",
			strings.Join(cordoned, ", "), strings.Join(cordoned, " ")))
	}
}

// waitForPlan follows a Plan until every node it selects is stamped with the plan hash,
// reports the target kubelet version and is Ready. Node progress is mirrored to the job.
func (e *Engine) waitForPlan(ctx context.Context, client *k8s.ClusterClient, jobID string, t *progressTracker, planName, target string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	last := ""
	warned := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(8 * time.Second):
		}

		hash, nodes, err := PlanProgress(ctx, client, planName)
		if err != nil {
			if !warned["api"] {
				e.log(jobID, "warn", "suc", "cannot read plan status (API server restarting?): "+err.Error())
				warned["api"] = true
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("timed out after %s", timeout)
			}
			continue
		}
		warned["api"] = false
		if hash == "" {
			if time.Now().After(deadline) {
				return fmt.Errorf("system-upgrade-controller never picked up plan %s (is the controller running?)", planName)
			}
			continue
		}

		var pending []string
		now := time.Now()
		for _, n := range nodes {
			ok := n.Applied && sameVersion(n.Version, target) && n.Ready
			phase := "pending"
			switch {
			case ok:
				phase = "done"
			case n.Applied || sameVersion(n.Version, target):
				phase = "verifying"
			case n.Cordoned:
				phase = "upgrading"
			}
			if !ok {
				pending = append(pending, n.Name)
			}
			nn, v := n.Name, n.Version
			t.set(nn, func(p *NodeProgress) {
				p.Current = v
				if p.Phase == phase {
					return
				}
				if p.StartedAt == nil && phase != "pending" {
					p.StartedAt = &now
				}
				if phase == "done" {
					p.FinishedAt = &now
				}
				p.Phase = phase
			})
		}
		e.reportSUCPods(ctx, client, jobID, planName, warned)

		summary := fmt.Sprintf("%s: %d/%d node(s) upgraded", planName, len(nodes)-len(pending), len(nodes))
		if len(pending) > 0 {
			summary += " · waiting for " + strings.Join(pending, ", ")
		}
		if summary != last {
			e.log(jobID, "info", "suc", summary)
			last = summary
		}
		if len(pending) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out after %s; not finished: %s", timeout, strings.Join(pending, ", "))
		}
	}
}

// reportSUCPods surfaces image-pull problems and failed attempts of the plan's upgrade pods once each.
func (e *Engine) reportSUCPods(ctx context.Context, client *k8s.ClusterClient, jobID, planName string, warned map[string]bool) {
	pods, err := client.Clientset.CoreV1().Pods(sucNamespace).List(ctx, metav1.ListOptions{LabelSelector: "upgrade.cattle.io/plan=" + planName})
	if err != nil {
		return
	}
	for _, p := range pods.Items {
		node := p.Spec.NodeName
		for _, cs := range append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
			if w := cs.State.Waiting; w != nil && (w.Reason == "ErrImagePull" || w.Reason == "ImagePullBackOff") {
				key := "pull/" + p.Name
				if !warned[key] {
					e.log(jobID, "warn", "suc/"+node, fmt.Sprintf("%s: cannot pull image (%s) — %s", cs.Name, w.Reason, w.Message))
					warned[key] = true
				}
			}
			if term := cs.State.Terminated; term != nil && term.ExitCode != 0 {
				key := "fail/" + p.Name + "/" + cs.Name
				if !warned[key] {
					e.log(jobID, "warn", "suc/"+node, fmt.Sprintf("%s step failed (exit %d, %s); SUC will retry", cs.Name, term.ExitCode, term.Reason))
					warned[key] = true
				}
			}
		}
		if p.Status.Phase == corev1.PodRunning && !warned["run/"+p.Name] {
			e.log(jobID, "info", "suc/"+node, "upgrade pod "+p.Name+" running")
			warned["run/"+p.Name] = true
		}
	}
}

func (e *Engine) log(jobID, level, source, message string) {
	var id uint
	if l, err := e.store.AppendLogEntry(jobID, level, source, message); err == nil {
		id = l.ID
	}
	e.broadcaster.Publish(LogEntry{
		ID:        id,
		JobID:     jobID,
		Level:     level,
		Source:    source,
		Message:   message,
		Timestamp: time.Now(),
	})
}

func (e *Engine) failJob(jobID, reason string) {
	e.log(jobID, "error", "engine", "Upgrade failed: "+reason)
	_ = e.store.FailJob(jobID, reason)
	e.jobEvent(jobID, notify.UpgradeFailed, notify.SeverityCritical, "Upgrade failed", reason)
}
