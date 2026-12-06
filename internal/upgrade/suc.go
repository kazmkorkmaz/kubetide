package upgrade

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	sigsyaml "sigs.k8s.io/yaml"
)

var planGVR = schema.GroupVersionResource{
	Group:    "upgrade.cattle.io",
	Version:  "v1",
	Resource: "plans",
}

const sucNamespace = "system-upgrade"
const defaultSUCVersion = "v0.13.4"

type gvrEntry struct {
	gvr        schema.GroupVersionResource
	namespaced bool
}

// knownGVRs maps resource Kind → GVR for all types in the SUC manifest
var knownGVRs = map[string]gvrEntry{
	"Namespace":                {schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}, false},
	"ServiceAccount":           {schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}, true},
	"ClusterRole":              {schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"}, false},
	"ClusterRoleBinding":       {schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"}, false},
	"Role":                     {schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"}, true},
	"RoleBinding":              {schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"}, true},
	"ConfigMap":                {schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}, true},
	"CustomResourceDefinition": {schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}, false},
	"Deployment":               {schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}, true},
}

// kindOrder is the order SUC resources are created in: containers before contents.
var kindOrder = map[string]int{
	"Namespace":                0,
	"CustomResourceDefinition": 1,
	"ServiceAccount":           2,
	"ClusterRole":              3,
	"Role":                     3,
	"ClusterRoleBinding":       4,
	"RoleBinding":              4,
	"ConfigMap":                5,
	"Deployment":               6,
}

// EnsureSUC installs the system-upgrade-controller if its CRD is not present.
// logFn receives progress messages that are forwarded to the upgrade job log.
func EnsureSUC(ctx context.Context, c *k8s.ClusterClient, opts Options, logFn func(string)) error {
	_, err := c.Clientset.Discovery().ServerResourcesForGroupVersion("upgrade.cattle.io/v1")
	if err == nil {
		logFn("system-upgrade-controller is installed")
		return nil // already installed
	}

	base := strings.TrimRight(opts.SUCManifestBaseURL, "/")
	ver := opts.SUCVersion
	if ver == "" {
		ver = defaultSUCVersion
	}
	sucManifestURLs := []string{base + "/" + ver + "/crd.yaml", base + "/" + ver + "/system-upgrade-controller.yaml"}
	logFn(fmt.Sprintf("system-upgrade-controller not found, installing %s from %s", ver, base))

	// Collect every object first, then create them in dependency order: the upstream
	// manifest lists the Role/RoleBinding before the Namespace they live in.
	var objs []*unstructured.Unstructured
	for _, manifestURL := range sucManifestURLs {
		resp, fetchErr := http.Get(manifestURL)
		if fetchErr != nil {
			return fmt.Errorf("fetch %s: %w", manifestURL, fetchErr)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("fetch %s: HTTP %d", manifestURL, resp.StatusCode)
		}
		data, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("read manifest: %w", readErr)
		}
		for _, doc := range bytes.Split(data, []byte("\n---")) {
			doc = bytes.TrimSpace(doc)
			if len(doc) == 0 {
				continue
			}
			jsonData, convErr := sigsyaml.YAMLToJSON(doc)
			if convErr != nil {
				continue
			}
			obj := &unstructured.Unstructured{}
			if unmErr := obj.UnmarshalJSON(jsonData); unmErr != nil || obj.Object == nil {
				continue
			}
			if _, ok := knownGVRs[obj.GetKind()]; ok {
				objs = append(objs, obj)
			}
		}
	}
	sort.SliceStable(objs, func(i, j int) bool {
		return kindOrder[objs[i].GetKind()] < kindOrder[objs[j].GetKind()]
	})

	applied := 0
	for _, obj := range objs {
		entry := knownGVRs[obj.GetKind()]
		var dr dynamic.ResourceInterface
		if entry.namespaced {
			ns := obj.GetNamespace()
			if ns == "" {
				ns = sucNamespace
			}
			dr = c.DynamicClient.Resource(entry.gvr).Namespace(ns)
		} else {
			dr = c.DynamicClient.Resource(entry.gvr)
		}
		_, createErr := dr.Create(ctx, obj, metav1.CreateOptions{})
		if createErr != nil && !apierrors.IsAlreadyExists(createErr) {
			// A controller missing its RBAC or Deployment never runs the plan, and the
			// upgrade would wait forever; stop here instead.
			return fmt.Errorf("install system-upgrade-controller: create %s %s: %w", obj.GetKind(), obj.GetName(), createErr)
		}
		applied++
	}
	logFn(fmt.Sprintf("applied %d SUC resources", applied))

	// Wait up to 90s for the CRD to become Established
	crdGVR := schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	for i := 0; i < 45; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}

		// Check CRD "Established" condition directly — more reliable than discovery cache
		crdObj, getErr := c.DynamicClient.Resource(crdGVR).Get(ctx, "plans.upgrade.cattle.io", metav1.GetOptions{})
		if getErr != nil {
			logFn(fmt.Sprintf("waiting for CRD... (%v)", getErr))
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(crdObj.Object, "status", "conditions")
		for _, raw := range conditions {
			cm, _ := raw.(map[string]interface{})
			if cm["type"] == "Established" && cm["status"] == "True" {
				logFn("system-upgrade-controller CRD is ready")
				return nil
			}
		}
		logFn(fmt.Sprintf("CRD exists but not yet Established (attempt %d/45)...", i+1))
	}
	return fmt.Errorf("system-upgrade-controller CRD not ready after 90s — check cluster RBAC and connectivity")
}

// EnsureSUCNamespace creates the system-upgrade namespace if missing
func EnsureSUCNamespace(ctx context.Context, c *k8s.ClusterClient) error {
	_, err := c.Clientset.CoreV1().Namespaces().Get(ctx, sucNamespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: sucNamespace},
		}
		_, err = c.Clientset.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	}
	return err
}

// ApplyPlan creates the Plan, or updates it if it already exists.
func ApplyPlan(ctx context.Context, c *k8s.ClusterClient, plan *unstructured.Unstructured) error {
	ri := c.DynamicClient.Resource(planGVR).Namespace(sucNamespace)
	_, err := ri.Create(ctx, plan, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		existing, getErr := ri.Get(ctx, plan.GetName(), metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		plan.SetResourceVersion(existing.GetResourceVersion())
		_, err = ri.Update(ctx, plan, metav1.UpdateOptions{})
	}
	return err
}

// DeleteUpgradePlan removes a Plan
func DeleteUpgradePlan(ctx context.Context, c *k8s.ClusterClient, planName string) error {
	err := c.DynamicClient.Resource(planGVR).Namespace(sucNamespace).Delete(ctx, planName, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// PlanNodeState is the per-node view of a running SUC Plan.
type PlanNodeState struct {
	Name     string
	Applied  bool   // SUC stamped the node with the plan's latest hash (its job succeeded)
	Version  string // kubelet version
	Ready    bool
	Cordoned bool
}

// PlanProgress reports, for every node the Plan selects, whether SUC has finished with it.
// A Plan is only done when every selected node carries the label
// plan.upgrade.cattle.io/<plan>=<status.latestHash>. status.latestHash alone is set as soon
// as SUC resolves the plan, long before any node is upgraded.
func PlanProgress(ctx context.Context, c *k8s.ClusterClient, planName string) (hash string, nodes []PlanNodeState, err error) {
	plan, err := c.DynamicClient.Resource(planGVR).Namespace(sucNamespace).Get(ctx, planName, metav1.GetOptions{})
	if err != nil {
		return "", nil, err
	}
	hash, _, _ = unstructured.NestedString(plan.Object, "status", "latestHash")
	match, _, _ := unstructured.NestedStringMap(plan.Object, "spec", "nodeSelector", "matchLabels")
	var sel []string
	for k, v := range match {
		sel = append(sel, k+"="+v)
	}
	list, err := c.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: strings.Join(sel, ",")})
	if err != nil {
		return hash, nil, err
	}
	for _, n := range list.Items {
		nodes = append(nodes, PlanNodeState{
			Name:     n.Name,
			Applied:  hash != "" && n.Labels["plan.upgrade.cattle.io/"+planName] == hash,
			Version:  n.Status.NodeInfo.KubeletVersion,
			Ready:    nodeReady(n),
			Cordoned: n.Spec.Unschedulable,
		})
	}
	return hash, nodes, nil
}

// LabelNodesForPlan marks the nodes a plan should pick up (servers = control-plane nodes)
// and returns their names.
func LabelNodesForPlan(ctx context.Context, c *k8s.ClusterClient, servers bool) ([]string, error) {
	nodes, err := c.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	key := agentLabel
	if servers {
		key = serverLabel
	}
	var names []string
	for _, n := range nodes.Items {
		if isControlPlane(n) != servers {
			continue
		}
		patch := fmt.Sprintf(`{"metadata":{"labels":{%q:"true"}}}`, key)
		if _, err := c.Clientset.CoreV1().Nodes().Patch(ctx, n.Name, types.StrategicMergePatchType, []byte(patch), metav1.PatchOptions{}); err != nil {
			return names, fmt.Errorf("label node %s: %w", n.Name, err)
		}
		names = append(names, n.Name)
	}
	return names, nil
}
