// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	internaltimezone "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/timezone"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

const (
	NodeGPUCountLabel    = "primus-safe.node.gpu.count"
	NodeDiskAnnotation   = "primus-safe.node.disk.info"
	NodeSubnetAnnotation = "primus-safe.node.subnet"
	ClusterIDLabel       = "primus-safe.cluster.id"
	WorkspaceIDLabel     = "primus-safe.workspace.id"
)

var NSENTER = "nsenter --target 1 --mount --uts --ipc --net --pid --"

var ErrFenceDenied = errors.New("node-agent mutation fence denied")

const (
	apiRequestTimeout = 15 * time.Second
	watchTimeout      = int64(60)
	watchStaleAfter   = 2 * time.Minute
)

func IsFenceDenied(err error) bool { return errors.Is(err, ErrFenceDenied) }

type Node struct {
	ctx       context.Context
	name      string
	mu        sync.RWMutex
	k8sNode   *corev1.Node
	k8sClient typedcorev1.CoreV1Interface
	opts      *types.Options
	health    *health.Registry

	fenceMu     sync.Mutex
	selfValid   bool
	anchorValid bool
}

func NewNode(ctx context.Context, opts *types.Options, registry ...*health.Registry) (*Node, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("create in-cluster Kubernetes config: %w", err)
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	var r *health.Registry
	if len(registry) > 0 {
		r = registry[0]
	}
	return NewNodeWithClientSetAndHealth(ctx, opts, clientset, r)
}

func NewNodeWithClientSet(ctx context.Context, opts *types.Options, clientset kubernetes.Interface) (*Node, error) {
	return NewNodeWithClientSetAndHealth(ctx, opts, clientset, nil)
}

func NewNodeWithClientSetAndHealth(ctx context.Context, opts *types.Options, clientset kubernetes.Interface, registry *health.Registry) (*Node, error) {
	if opts == nil || opts.NodeName == "" {
		return nil, fmt.Errorf("node name is required")
	}
	n := &Node{ctx: ctx, name: opts.NodeName, k8sClient: clientset.CoreV1(), opts: opts, health: registry}
	requestCtx, cancel := context.WithTimeout(ctx, apiRequestTimeout)
	defer cancel()
	current, err := n.k8sClient.Nodes().Get(requestCtx, opts.NodeName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	n.k8sNode = current.DeepCopy()
	return n, nil
}

func (n *Node) Start() error {
	if n == nil || n.k8sNode == nil {
		return fmt.Errorf("please initialize node first")
	}
	if err := n.ValidateFence(n.ctx); err != nil {
		n.setFencingReady(false)
		return err
	}
	if n.opts.DeploymentMode == types.DeploymentModeIntegrated {
		if err := n.updateStartTime(); err != nil {
			return fmt.Errorf("update integrated startup label: %w", err)
		}
	}
	go n.watchNode(n.name, false)
	if n.opts.ExpectedAnchorName != "" {
		go n.watchNode(n.opts.ExpectedAnchorName, true)
	}
	return nil
}

func (n *Node) watchNode(name string, anchor bool) {
	backoff := time.Second
	lastSuccess := time.Now()
	for n.ctx.Err() == nil {
		requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
		current, err := n.k8sClient.Nodes().Get(requestCtx, name, metav1.GetOptions{})
		cancel()
		if err != nil {
			n.setNodeAPIReady(false)
			if time.Since(lastSuccess) >= watchStaleAfter {
				n.markWatchValidity(anchor, false)
			}
			n.sleepBackoff(backoff)
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		lastSuccess = time.Now()
		n.setNodeAPIReady(true)
		n.consumeNode(current, anchor)
		selector := fields.OneTermEqualSelector("metadata.name", name).String()
		watcher, err := n.k8sClient.Nodes().Watch(n.ctx, metav1.ListOptions{
			FieldSelector: selector, ResourceVersion: current.ResourceVersion, AllowWatchBookmarks: true,
			TimeoutSeconds: &[]int64{watchTimeout}[0],
		})
		if err != nil {
			n.setNodeAPIReady(false)
			if time.Since(lastSuccess) >= watchStaleAfter {
				n.markWatchValidity(anchor, false)
			}
			n.sleepBackoff(backoff)
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		closed := n.consumeWatch(watcher, anchor)
		watcher.Stop()
		if !closed {
			return
		}
	}
}

func (n *Node) consumeWatch(watcher watch.Interface, anchor bool) bool {
	for {
		select {
		case <-n.ctx.Done():
			return false
		case event, ok := <-watcher.ResultChan():
			if !ok {
				return true
			}
			switch event.Type {
			case watch.Added, watch.Modified:
				if value, ok := event.Object.(*corev1.Node); ok {
					n.consumeNode(value, anchor)
				}
			case watch.Deleted, watch.Error:
				n.markWatchValidity(anchor, false)
				n.setNodeAPIReady(false)
				return true
			}
		}
	}
}

func (n *Node) consumeNode(value *corev1.Node, anchor bool) {
	if !anchor {
		n.mu.Lock()
		n.k8sNode = value.DeepCopy()
		n.mu.Unlock()
	}
	valid := n.validateNodeFence(value, anchor) == nil
	n.markWatchValidity(anchor, valid)
	n.setNodeAPIReady(true)
}

func (n *Node) markWatchValidity(anchor, valid bool) {
	n.fenceMu.Lock()
	if anchor {
		n.anchorValid = valid
	} else {
		n.selfValid = valid
	}
	both := n.anchorValid && n.selfValid
	n.fenceMu.Unlock()
	n.setFencingReady(both)
}

func (n *Node) setFencingReady(value bool) {
	if n.health != nil {
		n.health.SetReady("fencing", value)
	}
}

func (n *Node) setNodeAPIReady(value bool) {
	if n.health != nil {
		n.health.SetReady("node_api", value)
	}
}

func (n *Node) recordAPIResult(err error) { n.setNodeAPIReady(err == nil) }

func (n *Node) sleepBackoff(delay time.Duration) {
	jitter := time.Duration(rand.Int63n(int64(delay/2 + 1)))
	select {
	case <-time.After(delay + jitter):
	case <-n.ctx.Done():
	}
}

// ValidateFence performs uncached API reads. Every mutation calls it inside its
// conflict-retry loop; informer/watch state is never treated as write authority.
func (n *Node) ValidateFence(ctx context.Context) error {
	if n == nil || n.opts == nil {
		return fmt.Errorf("node is not initialized")
	}
	// Empty identity is supported only by injected-client unit tests. Runtime
	// Options.Init makes every field mandatory.
	if n.opts.ExpectedClusterUID == "" && n.opts.ExpectedLockToken == "" && n.opts.ExpectedAnchorName == "" {
		n.markWatchValidity(true, true)
		n.markWatchValidity(false, true)
		return nil
	}
	requestCtx, cancel := context.WithTimeout(ctx, apiRequestTimeout)
	defer cancel()
	anchor, err := n.k8sClient.Nodes().Get(requestCtx, n.opts.ExpectedAnchorName, metav1.GetOptions{})
	n.recordAPIResult(err)
	if err != nil {
		n.setNodeAPIReady(false)
		return fmt.Errorf("read anchor node: %w", err)
	}
	if err := n.validateNodeFence(anchor, true); err != nil {
		n.markWatchValidity(true, false)
		return err
	}
	self, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
	n.recordAPIResult(err)
	if err != nil {
		n.setNodeAPIReady(false)
		return fmt.Errorf("read local node: %w", err)
	}
	if err := n.validateNodeFence(self, false); err != nil {
		n.markWatchValidity(false, false)
		return err
	}
	n.mu.Lock()
	n.k8sNode = self.DeepCopy()
	n.mu.Unlock()
	n.markWatchValidity(true, true)
	n.markWatchValidity(false, true)
	n.setNodeAPIReady(true)
	return nil
}

func (n *Node) validateNodeFence(value *corev1.Node, anchor bool) error {
	if value == nil {
		return fmt.Errorf("fence node is nil")
	}
	annotations := value.GetAnnotations()
	if anchor {
		if value.Name != n.opts.ExpectedAnchorName || string(value.UID) != n.opts.ExpectedAnchorUID ||
			annotations[types.AnchorModeAnnotation] != n.opts.DeploymentMode ||
			annotations[types.AnchorTokenAnnotation] != n.opts.ExpectedLockToken ||
			annotations[types.AnchorClusterAnnotation] != n.opts.ExpectedClusterUID ||
			annotations[types.AnchorUIDAnnotation] != n.opts.ExpectedAnchorUID {
			return fmt.Errorf("%w: cluster anchor identity does not match expected mode/UID/token", ErrFenceDenied)
		}
		return nil
	}
	if value.Name != n.name || annotations[types.FenceModeAnnotation] != n.opts.DeploymentMode ||
		annotations[types.FenceTokenAnnotation] != n.opts.ExpectedLockToken ||
		annotations[types.FenceClusterAnnotation] != n.opts.ExpectedClusterUID {
		return fmt.Errorf("%w: local node fence identity does not match expected mode/UID/token", ErrFenceDenied)
	}
	return nil
}

func (n *Node) FindConditionByType(conditionType string) *corev1.NodeCondition {
	current := n.GetK8sNode()
	if current == nil {
		return nil
	}
	for i := range current.Status.Conditions {
		if string(current.Status.Conditions[i].Type) == conditionType {
			return &current.Status.Conditions[i]
		}
	}
	return nil
}

func (n *Node) FindCondition(condition *corev1.NodeCondition, equal func(*corev1.NodeCondition, *corev1.NodeCondition) bool) *corev1.NodeCondition {
	current := n.GetK8sNode()
	if current == nil {
		return nil
	}
	for i := range current.Status.Conditions {
		if equal(&current.Status.Conditions[i], condition) {
			return &current.Status.Conditions[i]
		}
	}
	return nil
}

func (n *Node) EnsureCondition(id, message string, at time.Time) (bool, error) {
	changed := false
	err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
		defer cancel()
		if err := n.ValidateFence(requestCtx); err != nil {
			return err
		}
		current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
		n.recordAPIResult(err)
		if err != nil {
			return err
		}
		if err := n.validateNodeFence(current, false); err != nil {
			return err
		}
		conditionType := types.ConditionType(id)
		index, err := ownConditionIndex(current, id)
		if err != nil {
			return err
		}
		if index >= 0 {
			condition := &current.Status.Conditions[index]
			if condition.Status == corev1.ConditionTrue {
				n.cache(current)
				return nil
			}
			condition.Status = corev1.ConditionTrue
			condition.Reason = types.ConditionReason
			condition.Message = limitMessage(message)
			condition.LastTransitionTime = metav1.NewTime(internaltimezone.InBeijing(at))
			updated, err := n.k8sClient.Nodes().UpdateStatus(requestCtx, current, metav1.UpdateOptions{})
			n.recordAPIResult(err)
			if err == nil {
				changed = true
				n.cache(updated)
			}
			return err
		}
		current.Status.Conditions = append(current.Status.Conditions, corev1.NodeCondition{
			Type: corev1.NodeConditionType(conditionType), Status: corev1.ConditionTrue,
			Reason: types.ConditionReason, Message: limitMessage(message), LastTransitionTime: metav1.NewTime(internaltimezone.InBeijing(at)),
		})
		updated, err := n.k8sClient.Nodes().UpdateStatus(requestCtx, current, metav1.UpdateOptions{})
		n.recordAPIResult(err)
		if err == nil {
			changed = true
			n.cache(updated)
		}
		return err
	})
	return changed, err
}

func (n *Node) RemoveCondition(id string) (bool, error) {
	changed := false
	err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
		defer cancel()
		if err := n.ValidateFence(requestCtx); err != nil {
			return err
		}
		current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
		n.recordAPIResult(err)
		if err != nil {
			return err
		}
		if err := n.validateNodeFence(current, false); err != nil {
			return err
		}
		conditionType := types.ConditionType(id)
		index, err := ownConditionIndex(current, id)
		if err != nil {
			return err
		}
		if index < 0 {
			n.cache(current)
			return nil
		}
		conditions := make([]corev1.NodeCondition, 0, len(current.Status.Conditions))
		for _, condition := range current.Status.Conditions {
			if string(condition.Type) != conditionType {
				conditions = append(conditions, condition)
			}
		}
		current.Status.Conditions = conditions
		updated, err := n.k8sClient.Nodes().UpdateStatus(requestCtx, current, metav1.UpdateOptions{})
		n.recordAPIResult(err)
		if err == nil {
			changed = true
			n.cache(updated)
		}
		return err
	})
	return changed, err
}

func (n *Node) EnsureTaint(id string, present bool) (bool, error) {
	if n.opts.DeploymentMode != types.DeploymentModeStandalone {
		return false, nil
	}
	changed := false
	err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
		defer cancel()
		if err := n.ValidateFence(requestCtx); err != nil {
			return err
		}
		current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
		n.recordAPIResult(err)
		if err != nil {
			return err
		}
		if err := n.validateNodeFence(current, false); err != nil {
			return err
		}
		target := corev1.Taint{Key: types.ConditionType(id), Value: types.TaintValue, Effect: corev1.TaintEffectNoSchedule}
		result := make([]corev1.Taint, 0, len(current.Spec.Taints)+1)
		found := false
		for _, taint := range current.Spec.Taints {
			if taint.Key == target.Key && taint.Value == target.Value && taint.Effect == target.Effect {
				found = true
				if !present {
					continue
				}
			}
			result = append(result, taint)
		}
		if present && !found {
			result = append(result, target)
		}
		if found == present {
			n.cache(current)
			return nil
		}
		current.Spec.Taints = result
		updated, err := n.k8sClient.Nodes().Update(requestCtx, current, metav1.UpdateOptions{})
		n.recordAPIResult(err)
		if err == nil {
			changed = true
			n.cache(updated)
		}
		return err
	})
	return changed, err
}

func (n *Node) HasOwnCondition(id string) (bool, error) {
	requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
	defer cancel()
	current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
	n.recordAPIResult(err)
	if err != nil {
		return false, err
	}
	index, err := ownConditionIndex(current, id)
	if err != nil {
		return false, err
	}
	return index >= 0 && current.Status.Conditions[index].Status == corev1.ConditionTrue, nil
}

func (n *Node) GetOwnCondition(id string) (*corev1.NodeCondition, error) {
	requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
	defer cancel()
	current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
	n.recordAPIResult(err)
	if err != nil {
		return nil, err
	}
	index, err := ownConditionIndex(current, id)
	if err != nil || index < 0 {
		return nil, err
	}
	return current.Status.Conditions[index].DeepCopy(), nil
}

func ownConditionIndex(current *corev1.Node, id string) (int, error) {
	conditionType := types.ConditionType(id)
	index := -1
	for i := range current.Status.Conditions {
		condition := &current.Status.Conditions[i]
		if string(condition.Type) != conditionType {
			continue
		}
		if condition.Reason != types.ConditionReason {
			return -1, fmt.Errorf("condition %s is owned by reason %q", conditionType, condition.Reason)
		}
		if index >= 0 {
			return -1, fmt.Errorf("duplicate owned condition %s", conditionType)
		}
		index = i
	}
	return index, nil
}

func (n *Node) HasOwnTaint(id string) (bool, error) {
	requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
	defer cancel()
	current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
	n.recordAPIResult(err)
	if err != nil {
		return false, err
	}
	for _, taint := range current.Spec.Taints {
		if taint.Key == types.ConditionType(id) && taint.Value == types.TaintValue && taint.Effect == corev1.TaintEffectNoSchedule {
			return true, nil
		}
	}
	return false, nil
}

func (n *Node) GetK8sNode() *corev1.Node {
	if n == nil {
		return nil
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.k8sNode == nil {
		return nil
	}
	return n.k8sNode.DeepCopy()
}

func (n *Node) cache(value *corev1.Node) {
	n.mu.Lock()
	n.k8sNode = value.DeepCopy()
	n.mu.Unlock()
	if n.health != nil {
		n.health.SetReady("node_api", true)
	}
}

func (n *Node) IsMatchGpuChip(chip string) bool {
	current := n.GetK8sNode()
	if current == nil {
		return false
	}
	switch strings.ToLower(chip) {
	case "", "hygon", "hcu", "dcu": // Older monitor configurations may use the last alias.
		return chip == "" || n.isHygonHCU(current)
	case "rocm", "amd":
		return !n.isHygonHCU(current) && current.Labels[types.LegacyGpuIdentification] == "true"
	case "nvidia":
		_, ok := current.Labels[types.NVIDIAIdentification]
		return ok
	default:
		return false
	}
}

func (n *Node) GetGpuQuantity() resource.Quantity {
	current := n.GetK8sNode()
	if current == nil {
		return resource.Quantity{}
	}
	for _, name := range []corev1.ResourceName{types.HygonHCUResource, types.LegacyGpuResource, types.NVIDIAResource} {
		if value, ok := current.Status.Allocatable[name]; ok {
			return value
		}
	}
	return resource.Quantity{}
}

func (n *Node) GetEphemeralStorage() resource.Quantity {
	current := n.GetK8sNode()
	if current == nil {
		return resource.Quantity{}
	}
	return current.Status.Allocatable[corev1.ResourceEphemeralStorage]
}

func (n *Node) isHygonHCU(value *corev1.Node) bool {
	_, ok := value.Status.Allocatable[corev1.ResourceName(types.HygonHCUResource)]
	if ok {
		return true
	}
	return value.Labels["hygon.com/hcu"] == "true"
}

func (n *Node) updateStartTime() error {
	location, err := getLocation()
	if err != nil {
		return err
	}
	uptime, err := getUptime(location)
	if err != nil {
		return err
	}
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		requestCtx, cancel := context.WithTimeout(n.ctx, apiRequestTimeout)
		defer cancel()
		if err := n.ValidateFence(requestCtx); err != nil {
			return err
		}
		current, err := n.k8sClient.Nodes().Get(requestCtx, n.name, metav1.GetOptions{})
		n.recordAPIResult(err)
		if err != nil {
			return err
		}
		if err := n.validateNodeFence(current, false); err != nil {
			return err
		}
		value := strconv.FormatInt(uptime.Unix(), 10)
		if current.Labels[types.NodeStartupTimeLabel] == value {
			return nil
		}
		if current.Labels == nil {
			current.Labels = make(map[string]string)
		}
		current.Labels[types.NodeStartupTimeLabel] = value
		updated, err := n.k8sClient.Nodes().Update(requestCtx, current, metav1.UpdateOptions{})
		n.recordAPIResult(err)
		if err == nil {
			n.cache(updated)
		}
		return err
	})
}

func getLocation() (*time.Location, error) {
	code, output := utils.ExecuteCommand(fmt.Sprintf(`%s timedatectl | grep "Time zone" | awk -F" " '{print $3}'`, NSENTER), 30*time.Second)
	if code != types.StatusOK {
		return nil, fmt.Errorf("read host timezone: %s", output)
	}
	if output == "" {
		output = "UTC"
	}
	location, err := time.LoadLocation(output)
	if err != nil {
		klog.ErrorS(err, "invalid host timezone, using UTC")
		return time.UTC, nil
	}
	return location, nil
}

func getUptime(location *time.Location) (time.Time, error) {
	code, output := utils.ExecuteCommand(fmt.Sprintf("%s uptime -s", NSENTER), 30*time.Second)
	if code != types.StatusOK {
		return time.Time{}, fmt.Errorf("read host uptime: %s", output)
	}
	value, err := time.ParseInLocation(time.DateTime, output, location)
	if err != nil {
		return time.Time{}, err
	}
	return internaltimezone.InBeijing(value), nil
}

func limitMessage(message string) string {
	return utils.RedactTextLimit(strings.TrimSpace(message), types.ConditionMessageMaxBytes)
}

type DiskInfo struct {
	Type             string `json:"type,omitempty"`
	Count            int    `json:"count,omitempty"`
	EphemeralStorage int64  `json:"ephemeralStorage,omitempty"`
}

func DecodeDiskInfo(value *corev1.Node) DiskInfo {
	var info DiskInfo
	if value != nil {
		_ = json.Unmarshal([]byte(value.Annotations[NodeDiskAnnotation]), &info)
	}
	return info
}

func IsConflict(err error) bool { return apierrors.IsConflict(err) }
