package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	k8swatch "k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
)

var (
	subscriptionGVR = schema.GroupVersionResource{Group: "notifications.primus-safe.io", Version: "v1alpha1", Resource: "trainingnotificationsubscriptions"}
	workloadGVR     = schema.GroupVersionResource{Group: "hygon.com", Version: "v1", Resource: "workloads"}
	sessionGVR      = schema.GroupVersionResource{Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysissessions"}
	eventGVR        = schema.GroupVersionResource{Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysisevents"}
)

type controller struct {
	dynamic         dynamic.Interface
	core            kubernetes.Interface
	http            *http.Client
	eventQueue      workqueue.RateLimitingInterface
	deliveredEvents sync.Map
	pendingBatches  sync.Map
}

type workloadBatch struct {
	mu    sync.Mutex
	items []batchItem
	done  bool
}

type batchItem struct {
	event   *unstructured.Unstructured
	current map[string]interface{}
	sub     *unstructured.Unstructured
}

type deliveryError struct {
	err       error
	retryable bool
}

func (e *deliveryError) Error() string { return e.err.Error() }

func main() {
	klog.InitFlags(nil)
	flag.Parse()
	cfg, err := clusterConfig()
	if err != nil {
		klog.Fatalf("build kubernetes config: %v", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		klog.Fatalf("build dynamic client: %v", err)
	}
	core, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		klog.Fatalf("build kubernetes client: %v", err)
	}
	c := &controller{
		dynamic:    dyn,
		core:       core,
		http:       &http.Client{Timeout: 10 * time.Second},
		eventQueue: workqueue.NewNamedRateLimitingQueue(workqueue.DefaultControllerRateLimiter(), "training-analysis-events"),
	}
	ctx := context.Background()
	klog.Info("training-notification controller started")
	defer c.eventQueue.ShutDown()
	for i := 0; i < 4; i++ {
		go c.runEventWorker(ctx)
	}
	go c.watchAnalysisEvents(ctx)
	// A periodic relist is a safety net for watch reconnects and events that
	// became committed while the controller was unavailable.
	go wait.UntilWithContext(ctx, c.enqueueAllEvents, 30*time.Second)
	wait.UntilWithContext(ctx, c.reconcileAll, 5*time.Second)
}

func clusterConfig() (*rest.Config, error) {
	if cfg, err := rest.InClusterConfig(); err == nil {
		return cfg, nil
	}
	return clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
}

func (c *controller) reconcileAll(ctx context.Context) {
	list, err := c.dynamic.Resource(subscriptionGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		klog.Errorf("list subscriptions: %v", err)
		return
	}
	klog.V(2).Infof("reconciling %d training notification subscriptions", len(list.Items))
	for i := range list.Items {
		obj := list.Items[i].DeepCopy()
		if err := c.reconcile(ctx, obj); err != nil {
			klog.Errorf("reconcile %s: %v", obj.GetName(), err)
		}
	}
}

func (c *controller) enqueueAllEvents(ctx context.Context) {
	list, err := c.dynamic.Resource(eventGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		klog.Errorf("list training analysis events: %v", err)
		return
	}
	for i := range list.Items {
		c.enqueueEvent(&list.Items[i])
	}
}

func (c *controller) watchAnalysisEvents(ctx context.Context) {
	for ctx.Err() == nil {
		list, err := c.dynamic.Resource(eventGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
		if err != nil {
			klog.Errorf("list events before watch: %v", err)
			if !waitFor(ctx, time.Second) {
				return
			}
			continue
		}
		for i := range list.Items {
			c.enqueueEvent(&list.Items[i])
		}

		watcher, err := c.dynamic.Resource(eventGVR).Namespace(metav1.NamespaceAll).Watch(ctx, metav1.ListOptions{
			ResourceVersion:     list.GetResourceVersion(),
			AllowWatchBookmarks: true,
		})
		if err != nil {
			klog.Errorf("watch training analysis events: %v", err)
			if !waitFor(ctx, time.Second) {
				return
			}
			continue
		}

		for change := range watcher.ResultChan() {
			if change.Type == k8swatch.Error {
				klog.Warning("training analysis event watch returned an error; relisting")
				break
			}
			if change.Type != k8swatch.Added && change.Type != k8swatch.Modified {
				continue
			}
			event, ok := change.Object.(*unstructured.Unstructured)
			if ok {
				c.enqueueEvent(event)
			}
		}
		watcher.Stop()
		if !waitFor(ctx, time.Second) {
			return
		}
	}
}

func waitFor(ctx context.Context, duration time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(duration):
		return true
	}
}

func (c *controller) enqueueEvent(event *unstructured.Unstructured) {
	if event == nil || event.GetNamespace() == "" || event.GetName() == "" {
		return
	}
	c.eventQueue.Add(event.GetNamespace() + "/" + event.GetName())
}

func (c *controller) runEventWorker(ctx context.Context) {
	for c.processNextEvent(ctx) {
	}
}

func (c *controller) processNextEvent(ctx context.Context) bool {
	item, shutdown := c.eventQueue.Get()
	if shutdown {
		return false
	}
	defer c.eventQueue.Done(item)

	key, ok := item.(string)
	if !ok {
		c.eventQueue.Forget(item)
		return true
	}
	if err := c.processEventKey(ctx, key); err != nil {
		klog.Errorf("process analysis event %s: %v", key, err)
		c.eventQueue.AddRateLimited(key)
		return true
	}
	c.eventQueue.Forget(item)
	return true
}

func (c *controller) processEventKey(ctx context.Context, key string) error {
	parts := strings.SplitN(key, "/", 2)
	if len(parts) != 2 {
		return nil
	}
	event, err := c.dynamic.Resource(eventGVR).Namespace(parts[0]).Get(ctx, parts[1], metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.processCommittedEvent(ctx, event)
}

func (c *controller) processCommittedEvent(ctx context.Context, event *unstructured.Unstructured) error {
	current, found, err := unstructured.NestedMap(event.Object, "status", "versions", "currentCommitted")
	if err != nil || !found || number(current["epoch"]) == 0 {
		return err
	}

	subscriptions, err := c.dynamic.Resource(subscriptionGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for i := range subscriptions.Items {
		sub := subscriptions.Items[i].DeepCopy()
		if !subscriptionMatchesEvent(sub, event) {
			continue
		}
		enabled, _, _ := unstructured.NestedBool(sub.Object, "spec", "enabled")
		mode, _, _ := unstructured.NestedString(sub.Object, "spec", "mode")
		if !enabled || mode == "Test" {
			continue
		}
		detectedAt := fmt.Sprint(current["detectedAt"])
		if detectedAt == "" || detectedAt == "<nil>" {
			detectedAt = fmt.Sprint(current["firstSeen"])
		}
		if !observedAfterEnabled(sub, detectedAt) {
			continue
		}
		batchKey := string(sub.GetUID()) + "/" + nestedString(event, "spec", "workloadID")
		item := batchItem{event: event.DeepCopy(), current: current, sub: sub}
		newBatch := &workloadBatch{items: []batchItem{item}}
		actual, loaded := c.pendingBatches.LoadOrStore(batchKey, newBatch)
		wb := actual.(*workloadBatch)
		if loaded {
			wb.mu.Lock()
			if wb.done {
				wb.mu.Unlock()
				c.pendingBatches.Store(batchKey, newBatch)
				time.AfterFunc(30*time.Second, func() { c.flushBatch(ctx, batchKey, newBatch) })
			} else {
				wb.items = append(wb.items, item)
				wb.mu.Unlock()
			}
		} else {
			time.AfterFunc(30*time.Second, func() { c.flushBatch(ctx, batchKey, newBatch) })
		}
	}
	return nil
}

func (c *controller) flushBatch(ctx context.Context, batchKey string, batch *workloadBatch) {
	if ctx.Err() != nil {
		return
	}
	batch.mu.Lock()
	items := batch.items
	batch.done = true
	batch.mu.Unlock()
	c.pendingBatches.Delete(batchKey)

	type claimed struct {
		item        batchItem
		deliveryKey string
		memoryKey   string
		text        string
	}
	var claimedItems []claimed
	for _, item := range items {
		dKey := eventDeliveryKey(item.sub, item.event)
		mKey := string(item.sub.GetUID()) + "/" + dKey
		text := committedEventText(item.current)
		if _, done := c.deliveredEvents.Load(mKey); done {
			continue
		}
		ok, err := c.claimEventDelivery(ctx, item.sub.GetName(), dKey, string(item.event.GetUID()))
		if err != nil || !ok {
			continue
		}
		claimedItems = append(claimedItems, claimed{item, dKey, mKey, text})
	}
	if len(claimedItems) == 0 {
		return
	}

	workloadName := nestedString(claimedItems[0].item.sub, "spec", "workload", "name")
	var sb strings.Builder
	fmt.Fprintf(&sb, "训练任务 %s 检测到日志解析事件：", workloadName)
	for i, ci := range claimedItems {
		fmt.Fprintf(&sb, "\n%d. %s", i+1, ci.text)
	}

	if err := c.deliver(ctx, claimedItems[0].item.sub, sb.String()); err != nil {
		for _, ci := range claimedItems {
			_ = c.releaseEventDelivery(ctx, ci.item.sub.GetName(), ci.deliveryKey, "故障通知发送失败: "+err.Error())
		}
		klog.Errorf("flush batch %s: %v", batchKey, err)
		return
	}

	lastText := claimedItems[len(claimedItems)-1].text
	for _, ci := range claimedItems {
		c.deliveredEvents.Store(ci.memoryKey, struct{}{})
		if err := c.completeEventDelivery(ctx, ci.item.sub.GetName(), ci.deliveryKey, lastText); err != nil {
			klog.Errorf("complete delivery %s: %v", ci.item.event.GetName(), err)
		}
		c.deliveredEvents.Delete(ci.memoryKey)
	}
	klog.Infof("flushed batch %s: %d events", batchKey, len(claimedItems))
}

func (c *controller) flushCommittedEvents(ctx context.Context, sub, workload *unstructured.Unstructured) {
	workspace := nestedString(sub, "spec", "workload", "workspace")
	cluster := nestedString(sub, "spec", "workload", "cluster")
	namespace := workspace
	if cluster != "" && !strings.HasPrefix(workspace, cluster+"-") {
		namespace = cluster + "-" + workspace
	}
	events, err := c.dynamic.Resource(eventGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		klog.Warningf("flush committed events for %s: %v", workload.GetName(), err)
		return
	}
	for i := range events.Items {
		event := events.Items[i].DeepCopy()
		if !subscriptionMatchesEvent(sub, event) {
			continue
		}
		current, found, _ := unstructured.NestedMap(event.Object, "status", "versions", "currentCommitted")
		if !found || number(current["epoch"]) == 0 {
			continue
		}
		detectedAt := fmt.Sprint(current["detectedAt"])
		if detectedAt == "" || detectedAt == "<nil>" {
			detectedAt = fmt.Sprint(current["firstSeen"])
		}
		if !observedAfterEnabled(sub, detectedAt) {
			continue
		}
		if err := c.deliverCommittedEvent(ctx, sub, event, current); err != nil {
			klog.Warningf("flush committed event %s: %v", event.GetName(), err)
		}
	}
}

func subscriptionMatchesEvent(sub, event *unstructured.Unstructured) bool {
	workloadName := nestedString(sub, "spec", "workload", "name")
	eventWorkload := nestedString(event, "spec", "workloadID")
	if workloadName == "" || workloadName != eventWorkload {
		return false
	}
	workspace := nestedString(sub, "spec", "workload", "workspace")
	cluster := nestedString(sub, "spec", "workload", "cluster")
	namespace := workspace
	if cluster != "" && !strings.HasPrefix(workspace, cluster+"-") {
		namespace = cluster + "-" + workspace
	}
	return namespace == event.GetNamespace()
}

func eventDeliveryKey(sub, event *unstructured.Unstructured) string {
	dispatch, _, _ := unstructured.NestedFieldNoCopy(event.Object, "spec", "dispatch")
	parts := []string{
		string(sub.GetUID()),
		nestedString(event, "spec", "workloadUID"),
		fmt.Sprint(dispatch),
		nestedString(event, "spec", "sessionRef"),
		string(event.GetUID()),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("%x", sum[:])
}

func committedEventText(current map[string]interface{}) string {
	rule := fmt.Sprint(current["rule"])
	severity := fmt.Sprint(current["severity"])
	category := fmt.Sprint(current["category"])
	occurrences := fmt.Sprint(current["occurrences"])
	line := fmt.Sprintf("规则=%s，级别=%s，类别=%s，次数=%s", rule, severity, category, occurrences)
	if samples, ok := current["samples"].([]interface{}); ok && len(samples) > 0 {
		if sample, ok := samples[0].(map[string]interface{}); ok {
			message := strings.TrimSpace(fmt.Sprint(sample["message"]))
			if len([]rune(message)) > 8192 {
				message = string([]rune(message)[:8192]) + "…"
			}
			if message != "" {
				line += "\n" + message
			}
		}
	}
	return line
}

const eventClaimLease = 5 * time.Minute

func (c *controller) deliverCommittedEvent(ctx context.Context, sub, event *unstructured.Unstructured, current map[string]interface{}) error {
	deliveryKey := eventDeliveryKey(sub, event)
	memoryKey := string(sub.GetUID()) + "/" + deliveryKey
	text := committedEventText(current)

	// If Feishu accepted the request but persisting Sent temporarily failed,
	// retry only the status update while this controller process is alive.
	if _, delivered := c.deliveredEvents.Load(memoryKey); delivered {
		if err := c.completeEventDelivery(ctx, sub.GetName(), deliveryKey, text); err != nil {
			return err
		}
		c.deliveredEvents.Delete(memoryKey)
		return nil
	}

	claimed, err := c.claimEventDelivery(ctx, sub.GetName(), deliveryKey, string(event.GetUID()))
	if err != nil || !claimed {
		return err
	}
	message := fmt.Sprintf("训练任务 %s 检测到日志解析事件：\n1. %s", nestedString(sub, "spec", "workload", "name"), text)
	if err := c.deliver(ctx, sub, message); err != nil {
		if statusErr := c.releaseEventDelivery(ctx, sub.GetName(), deliveryKey, "故障通知发送失败: "+err.Error()); statusErr != nil {
			return fmt.Errorf("deliver event: %v; persist failure: %w", err, statusErr)
		}
		klog.Errorf("deliver analysis event %s for subscription %s: %v", event.GetName(), sub.GetName(), err)
		return nil
	}

	c.deliveredEvents.Store(memoryKey, struct{}{})
	if err := c.completeEventDelivery(ctx, sub.GetName(), deliveryKey, text); err != nil {
		return err
	}
	c.deliveredEvents.Delete(memoryKey)
	klog.Infof("delivered analysis event %s for subscription %s", event.GetName(), sub.GetName())
	return nil
}

func (c *controller) claimEventDelivery(ctx context.Context, subscriptionName, deliveryKey, legacyEventUID string) (bool, error) {
	claimed := false
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := c.dynamic.Resource(subscriptionGVR).Get(ctx, subscriptionName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		sent, _, _ := unstructured.NestedStringMap(latest.Object, "status", "sentEvents")
		// v5 stored the raw Event UID. Honor it during the rolling upgrade so
		// already delivered events are not sent again under the new composite key.
		if sent[deliveryKey] != "" || (legacyEventUID != "" && sent[legacyEventUID] != "") {
			return nil
		}
		sending, _, _ := unstructured.NestedStringMap(latest.Object, "status", "sendingEvents")
		if sending == nil {
			sending = map[string]string{}
		}
		if value := sending[deliveryKey]; value != "" {
			if startedAt, parseErr := time.Parse(time.RFC3339Nano, value); parseErr == nil && time.Since(startedAt) < eventClaimLease {
				return nil
			}
		}
		sending[deliveryKey] = now()
		if err := unstructured.SetNestedStringMap(latest.Object, sending, "status", "sendingEvents"); err != nil {
			return err
		}
		if err := unstructured.SetNestedField(latest.Object, latest.GetGeneration(), "status", "observedGeneration"); err != nil {
			return err
		}
		if _, err := c.dynamic.Resource(subscriptionGVR).UpdateStatus(ctx, latest, metav1.UpdateOptions{}); err != nil {
			return err
		}
		claimed = true
		return nil
	})
	return claimed, err
}

func (c *controller) completeEventDelivery(ctx context.Context, subscriptionName, deliveryKey, summary string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := c.dynamic.Resource(subscriptionGVR).Get(ctx, subscriptionName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		sent, _, _ := unstructured.NestedStringMap(latest.Object, "status", "sentEvents")
		if sent == nil {
			sent = map[string]string{}
		}
		sent[deliveryKey] = now()
		sending, _, _ := unstructured.NestedStringMap(latest.Object, "status", "sendingEvents")
		if sending == nil {
			sending = map[string]string{}
		}
		delete(sending, deliveryKey)
		if err := unstructured.SetNestedStringMap(latest.Object, sent, "status", "sentEvents"); err != nil {
			return err
		}
		if err := unstructured.SetNestedStringMap(latest.Object, sending, "status", "sendingEvents"); err != nil {
			return err
		}
		values := map[string]interface{}{
			"lastDelivery":      "AnalysisEvent",
			"lastDeliveryAt":    now(),
			"failureSummary":    summary,
			"eventPendingSince": "",
			"message":           "通知发送成功",
		}
		for key, value := range values {
			if err := unstructured.SetNestedField(latest.Object, value, "status", key); err != nil {
				return err
			}
		}
		if err := unstructured.SetNestedField(latest.Object, latest.GetGeneration(), "status", "observedGeneration"); err != nil {
			return err
		}
		_, err = c.dynamic.Resource(subscriptionGVR).UpdateStatus(ctx, latest, metav1.UpdateOptions{})
		return err
	})
}

func (c *controller) releaseEventDelivery(ctx context.Context, subscriptionName, deliveryKey, message string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := c.dynamic.Resource(subscriptionGVR).Get(ctx, subscriptionName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		sending, _, _ := unstructured.NestedStringMap(latest.Object, "status", "sendingEvents")
		if sending == nil {
			sending = map[string]string{}
		}
		delete(sending, deliveryKey)
		if err := unstructured.SetNestedStringMap(latest.Object, sending, "status", "sendingEvents"); err != nil {
			return err
		}
		if err := unstructured.SetNestedField(latest.Object, message, "status", "message"); err != nil {
			return err
		}
		_, err = c.dynamic.Resource(subscriptionGVR).UpdateStatus(ctx, latest, metav1.UpdateOptions{})
		return err
	})
}

func (c *controller) reconcile(ctx context.Context, sub *unstructured.Unstructured) error {
	mode, _, _ := unstructured.NestedString(sub.Object, "spec", "mode")
	if mode == "Test" {
		return c.reconcileTest(ctx, sub)
	}
	return c.reconcileActive(ctx, sub)
}

func (c *controller) reconcileTest(ctx context.Context, sub *unstructured.Unstructured) error {
	phase, _, _ := unstructured.NestedString(sub.Object, "status", "phase")
	if phase == "Succeeded" || phase == "Failed" {
		return c.cleanupExpired(ctx, sub, 10*time.Minute)
	}
	if phase == "" {
		if err := c.setStatus(ctx, sub, map[string]interface{}{"phase": "Pending", "message": "测试通知待发送"}); err != nil {
			return err
		}
	}
	klog.Infof("sending test notification for subscription %s", sub.GetName())
	err := c.deliver(ctx, sub, "测试成功")
	if err != nil {
		return c.setStatus(ctx, sub, map[string]interface{}{"phase": "Failed", "message": err.Error(), "completedAt": now()})
	}
	return c.setStatus(ctx, sub, map[string]interface{}{"phase": "Succeeded", "message": "测试成功", "lastDelivery": "Test", "lastDeliveryAt": now(), "completedAt": now()})
}

func (c *controller) reconcileActive(ctx context.Context, sub *unstructured.Unstructured) error {
	enabled, _, _ := unstructured.NestedBool(sub.Object, "spec", "enabled")
	if !enabled {
		return nil
	}
	phase, _, _ := unstructured.NestedString(sub.Object, "status", "phase")
	if phase == "Completed" {
		return c.cleanupExpired(ctx, sub, 10*time.Minute)
	}
	name, _, _ := unstructured.NestedString(sub.Object, "spec", "workload", "name")
	workload, err := c.dynamic.Resource(workloadGVR).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// Direct deletion is suppression, not a Stopped signal.
		return c.deleteSubscription(ctx, sub)
	}
	if err != nil {
		return c.patchMessage(ctx, sub, "读取训练任务失败: "+err.Error())
	}
	workloadPhase, _, _ := unstructured.NestedString(workload.Object, "status", "phase")
	sub, err = c.observeRunningHistory(ctx, sub, workload)
	if err != nil {
		return err
	}
	if err := c.deliverRunningTransitions(ctx, sub, workload); err != nil {
		return err
	}

	if workloadPhase == "Running" {
		if err := c.sendAnalysisSignals(ctx, sub, workload, ""); err != nil {
			return err
		}
	}

	if terminal(workloadPhase) {
		// Let committed parser results arrive, but do not hold any other subsystem.
		if err := c.sendAnalysisSignals(ctx, sub, workload, workloadPhase); err != nil {
			return err
		}
		if latest, getErr := c.dynamic.Resource(subscriptionGVR).Get(ctx, sub.GetName(), metav1.GetOptions{}); getErr == nil {
			sub = latest
		}
		message := terminalMessage(name, workloadPhase, sub)
		if err := c.deliverAndRecord(ctx, sub, workloadPhase, message); err != nil {
			return err
		}
		return c.setStatus(ctx, sub, map[string]interface{}{"phase": "Completed", "workloadPhase": workloadPhase, "completedAt": now(), "message": "终态通知已发送"})
	}

	return c.setStatus(ctx, sub, map[string]interface{}{"phase": "Active", "workloadPhase": workloadPhase, "message": "通知功能正常"})
}

func terminal(phase string) bool {
	return phase == "Succeeded" || phase == "Failed" || phase == "Stopped"
}

func runningStartMessage(name string, restarted bool) string {
	if !restarted {
		return fmt.Sprintf("训练任务 %s 已开始运行。", name)
	}
	return fmt.Sprintf("训练任务 %s 已重新进入运行状态。", name)
}

func terminalMessage(name, phase string, sub *unstructured.Unstructured) string {
	switch phase {
	case "Succeeded":
		return fmt.Sprintf("训练任务 %s 已成功完成。", name)
	case "Stopped":
		return fmt.Sprintf("训练任务 %s 已停止。", name)
	default:
		summary, _, _ := unstructured.NestedString(sub.Object, "status", "failureSummary")
		if summary == "" {
			summary = "故障分析中"
		}
		return fmt.Sprintf("训练任务 %s 运行失败。\n故障汇总：%s", name, summary)
	}
}

func (c *controller) sendAnalysisSignals(ctx context.Context, sub, workload *unstructured.Unstructured, terminalPhase string) error {
	name := workload.GetName()
	workspace, _, _ := unstructured.NestedString(sub.Object, "spec", "workload", "workspace")
	cluster, _, _ := unstructured.NestedString(sub.Object, "spec", "workload", "cluster")
	namespace := workspace
	if cluster != "" && !strings.HasPrefix(workspace, cluster+"-") {
		namespace = cluster + "-" + workspace
	}
	sessions, err := c.dynamic.Resource(sessionGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return c.patchMessage(ctx, sub, "等待日志解析器: "+err.Error())
	}
	var selected *unstructured.Unstructured
	for i := range sessions.Items {
		wl, _, _ := unstructured.NestedString(sessions.Items[i].Object, "spec", "workloadID")
		if wl == name && (selected == nil || sessions.Items[i].GetCreationTimestamp().After(selected.GetCreationTimestamp().Time)) {
			selected = sessions.Items[i].DeepCopy()
		}
	}
	if selected == nil {
		return nil
	}
	if hasVerlMetrics(selected) {
		return c.sendVerlSignals(ctx, sub, selected, terminalPhase != "")
	}
	if err := c.sendCheckpoint(ctx, sub, selected); err != nil {
		return err
	}
	if terminalPhase == "" {
		if selected.GetLabels()["analysis.primus-safe.io/job-kind"] == "RayJob" {
			return c.sendRayJobProgress(ctx, sub, selected)
		}
		return c.sendProgress(ctx, sub, selected)
	}
	return nil
}

func (c *controller) sendProgress(ctx context.Context, sub, session *unstructured.Unstructured) error {
	interval, _, _ := unstructured.NestedInt64(sub.Object, "spec", "intervalMinutes")
	if interval == 0 {
		interval = 20
	}
	lastAt, _, _ := unstructured.NestedString(sub.Object, "status", "lastProgressAt")
	if t, err := time.Parse(time.RFC3339Nano, lastAt); err == nil && time.Since(t) < time.Duration(interval)*time.Minute {
		return nil
	}
	metrics, found, _ := unstructured.NestedMap(session.Object, "status", "state", "metrics")
	if !found || len(metrics) == 0 {
		return nil
	}
	metric := selectMetric(metrics)
	values, _, _ := unstructured.NestedMap(metric, "values")

	// megatron: "iteration"   slime/pytorchjob: "train/step"
	iteration := number(values["iteration"])
	if iteration == 0 {
		iteration = number(values["train/step"])
	}

	lastIteration, _, _ := unstructured.NestedInt64(sub.Object, "status", "lastIteration")
	if iteration <= lastIteration {
		return nil
	}
	role, _, _ := unstructured.NestedString(metric, "role")
	parts := []string{fmt.Sprintf("训练任务 %s 正在运行。", nestedString(sub, "spec", "workload", "name")), fmt.Sprintf("iteration: %d", iteration)}
	if role != "" {
		parts = append(parts, "来源: "+role)
	}

	progressFields := []struct{ label, canonical, fallback string }{
		{"loss", "loss", "train/loss"},
		{"grad", "grad", "train/grad_norm"},
		{"stepTimeMs", "stepTimeMs", ""},
		{"tflops", "tflops", ""},
		{"totalIterations", "totalIterations", ""},
	}
	for _, f := range progressFields {
		v, ok := values[f.canonical]
		if !ok && f.fallback != "" {
			v, ok = values[f.fallback]
		}
		if ok {
			parts = append(parts, fmt.Sprintf("%s: %v", f.label, v))
		}
	}
	if err := c.deliver(ctx, sub, strings.Join(parts, "\n")); err != nil {
		return c.recordDeliveryFailure(ctx, sub, err, "Running 通知发送失败: "+err.Error())
	}
	return c.setStatus(ctx, sub, map[string]interface{}{"lastDelivery": "Running", "lastDeliveryAt": now(), "lastProgressAt": now(), "lastIteration": iteration})
}

func (c *controller) sendRayJobProgress(ctx context.Context, sub, session *unstructured.Unstructured) error {
	interval, _, _ := unstructured.NestedInt64(sub.Object, "spec", "intervalMinutes")
	if interval == 0 {
		interval = 20
	}
	currentAttemptUID, _, _ := unstructured.NestedString(session.Object, "status", "state", "currentSubmitterAttemptUid")
	previousAttemptUID, _, _ := unstructured.NestedString(sub.Object, "status", "lastSubmitterAttemptUID")
	currentSessionUID := string(session.GetUID())
	if currentSessionUID == "" {
		currentSessionUID = session.GetName()
	}
	previousSessionUID, _, _ := unstructured.NestedString(sub.Object, "status", "lastSubmitterSessionUID")
	if currentAttemptUID != "" {
		if previousSessionUID != currentSessionUID || previousAttemptUID == "" {
			// A new Session is a new dispatch, not a retry of the prior Session.
			if err := c.setStatus(ctx, sub, submitterAttemptResetStatus(currentSessionUID, currentAttemptUID)); err != nil {
				return err
			}
			// setStatus patches Kubernetes; this in-memory object still has the
			// previous Session's step counters. Re-read it on the next reconcile.
			return nil
		} else if submitterAttemptChanged(previousSessionUID, currentSessionUID, previousAttemptUID, currentAttemptUID) {
			// Persist the attempt boundary and reset step dedupe before delivery so
			// a reconcile retry cannot emit the same transition twice.
			if err := c.setStatus(ctx, sub, submitterAttemptResetStatus(currentSessionUID, currentAttemptUID)); err != nil {
				return err
			}
			name := nestedString(sub, "spec", "workload", "name")
			return c.deliver(ctx, sub, fmt.Sprintf("训练任务 %s 的 RayJob submitter 已重试，新尝试 Pod UID: %s；进度将按新尝试重新统计。", name, currentAttemptUID))
		}
	}
	metrics, found, _ := unstructured.NestedMap(session.Object, "status", "state", "metrics")
	if !found || len(metrics) == 0 {
		return nil
	}
	name := nestedString(sub, "spec", "workload", "name")

	for _, raw := range metrics {
		metric, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		values, _, _ := unstructured.NestedMap(metric, "values")
		if len(values) == 0 {
			continue
		}
		role, _, _ := unstructured.NestedString(metric, "role")
		metricAttemptUID, _, _ := unstructured.NestedString(metric, "attemptUid")
		if !metricBelongsToAttempt(currentAttemptUID, metricAttemptUID) {
			continue
		}

		switch inferRayJobEventType(values) {
		case "train":
			lastAt, _, _ := unstructured.NestedString(sub.Object, "status", "lastTrainProgressAt")
			if t, err := time.Parse(time.RFC3339Nano, lastAt); err == nil && time.Since(t) < time.Duration(interval)*time.Minute {
				continue
			}
			step := number(values["train/step"])
			lastStep, lastStepFound := statusInt64(sub, "lastTrainStep")
			if lastStepFound && step <= lastStep {
				continue
			}
			parts := []string{fmt.Sprintf("训练任务 %s 正在运行。", name), fmt.Sprintf("iteration: %d", step)}
			if role != "" {
				parts = append(parts, "来源: "+role)
			}
			parts = append(parts, sortedKV(values)...)
			if err := c.deliver(ctx, sub, strings.Join(parts, "\n")); err != nil {
				return c.recordDeliveryFailure(ctx, sub, err, "Running 通知发送失败: "+err.Error())
			}
			if err := c.setStatus(ctx, sub, map[string]interface{}{
				"lastDelivery": "Running", "lastDeliveryAt": now(),
				"lastTrainProgressAt": now(), "lastTrainStep": step,
			}); err != nil {
				return err
			}

		case "rollout":
			step := number(values["step"])
			lastStep, lastStepFound := statusInt64(sub, "lastRolloutStep")
			if lastStepFound && step <= lastStep {
				continue
			}
			parts := []string{fmt.Sprintf("训练任务 %s rollout 进度。", name), fmt.Sprintf("step: %d", step)}
			if role != "" {
				parts = append(parts, "来源: "+role)
			}
			parts = append(parts, sortedKV(values)...)
			if err := c.deliver(ctx, sub, strings.Join(parts, "\n")); err != nil {
				return c.recordDeliveryFailure(ctx, sub, err, "rollout 通知发送失败: "+err.Error())
			}
			if err := c.setStatus(ctx, sub, map[string]interface{}{
				"lastDeliveryAt": now(), "lastRolloutStep": step,
			}); err != nil {
				return err
			}

		case "perf_rollout":
			step := number(values["step"])
			lastStep, lastStepFound := statusInt64(sub, "lastPerfRolloutStep")
			if lastStepFound && step <= lastStep {
				continue
			}
			parts := []string{fmt.Sprintf("训练任务 %s rollout 性能指标。", name), fmt.Sprintf("step: %d", step)}
			if role != "" {
				parts = append(parts, "来源: "+role)
			}
			parts = append(parts, sortedKV(values)...)
			if err := c.deliver(ctx, sub, strings.Join(parts, "\n")); err != nil {
				return c.recordDeliveryFailure(ctx, sub, err, "perf_rollout 通知发送失败: "+err.Error())
			}
			if err := c.setStatus(ctx, sub, map[string]interface{}{
				"lastDeliveryAt": now(), "lastPerfRolloutStep": step,
			}); err != nil {
				return err
			}

		case "perf_train":
			step := number(values["step"])
			lastStep, lastStepFound := statusInt64(sub, "lastPerfTrainStep")
			if lastStepFound && step <= lastStep {
				continue
			}
			parts := []string{fmt.Sprintf("训练任务 %s 训练性能指标。", name), fmt.Sprintf("step: %d", step)}
			if role != "" {
				parts = append(parts, "来源: "+role)
			}
			parts = append(parts, sortedKV(values)...)
			if err := c.deliver(ctx, sub, strings.Join(parts, "\n")); err != nil {
				return c.recordDeliveryFailure(ctx, sub, err, "perf_train 通知发送失败: "+err.Error())
			}
			if err := c.setStatus(ctx, sub, map[string]interface{}{
				"lastDeliveryAt": now(), "lastPerfTrainStep": step,
			}); err != nil {
				return err
			}

		case "eval":
			step := number(values["step"])
			lastStep, lastStepFound := statusInt64(sub, "lastEvalStep")
			if lastStepFound && step <= lastStep {
				continue
			}
			parts := []string{fmt.Sprintf("训练任务 %s eval 结果。", name), fmt.Sprintf("step: %d", step)}
			if role != "" {
				parts = append(parts, "来源: "+role)
			}
			parts = append(parts, sortedKV(values)...)
			if err := c.deliver(ctx, sub, strings.Join(parts, "\n")); err != nil {
				return c.recordDeliveryFailure(ctx, sub, err, "eval 通知发送失败: "+err.Error())
			}
			if err := c.setStatus(ctx, sub, map[string]interface{}{
				"lastDeliveryAt": now(), "lastEvalStep": step,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func inferRayJobEventType(values map[string]interface{}) string {
	if _, ok := values["train/step"]; ok {
		return "train"
	}
	var hasEval, hasPerf, hasRollout bool
	for k := range values {
		switch {
		case strings.HasPrefix(k, "eval/"):
			hasEval = true
		case strings.HasPrefix(k, "perf/"):
			hasPerf = true
		case strings.HasPrefix(k, "rollout/"):
			hasRollout = true
		}
	}
	if hasEval {
		return "eval"
	}
	if hasPerf && hasRollout {
		return "perf_rollout"
	}
	if hasPerf {
		return "perf_train"
	}
	if hasRollout {
		return "rollout"
	}
	return ""
}

func sortedKV(values map[string]interface{}) []string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %v", k, values[k]))
	}
	return parts
}

func selectMetric(metrics map[string]interface{}) map[string]interface{} {
	if value, ok := metrics["master-0"].(map[string]interface{}); ok {
		return value
	}
	keys := make([]string, 0, len(metrics))
	for key := range metrics {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if strings.HasPrefix(key, "worker-") {
			if v, ok := metrics[key].(map[string]interface{}); ok {
				return v
			}
		}
	}
	for _, key := range keys {
		if v, ok := metrics[key].(map[string]interface{}); ok {
			return v
		}
	}
	return map[string]interface{}{}
}

func (c *controller) sendCheckpoint(ctx context.Context, sub, session *unstructured.Unstructured) error {
	cp, found, _ := unstructured.NestedMap(session.Object, "status", "state", "checkpoint")
	if !found || len(cp) == 0 {
		return nil
	}
	if !observedAfterEnabled(sub, fmt.Sprint(cp["eventTime"])) {
		return nil
	}
	evidence := fmt.Sprint(cp["evidenceId"])
	if evidence == "" || evidence == "<nil>" {
		return nil
	}
	last, _, _ := unstructured.NestedString(sub.Object, "status", "lastCheckpointEvidenceID")
	if last == evidence {
		return nil
	}
	message := fmt.Sprintf("训练任务 %s 已成功保存 Checkpoint。", nestedString(sub, "spec", "workload", "name"))
	if path := fmt.Sprint(cp["path"]); path != "" && path != "<nil>" {
		message += "\n路径: " + path
	}
	if err := c.deliver(ctx, sub, message); err != nil {
		return c.recordDeliveryFailure(ctx, sub, err, "Checkpoint 通知发送失败: "+err.Error())
	}
	return c.setStatus(ctx, sub, map[string]interface{}{"lastDelivery": "Checkpoint", "lastDeliveryAt": now(), "lastCheckpointEvidenceID": evidence})
}

func observedAfterEnabled(sub *unstructured.Unstructured, observed string) bool {
	enabledAt := nestedString(sub, "spec", "enabledAt")
	enabledTime, enabledErr := time.Parse(time.RFC3339Nano, enabledAt)
	observedTime, observedErr := time.Parse(time.RFC3339Nano, observed)
	if enabledErr != nil || observedErr != nil {
		return false
	}
	return !observedTime.Before(enabledTime)
}

// statusInt64 reads an int64 from obj's status, handling float64 from JSON round-trips.
// found is true only when the field actually exists in the status.
func statusInt64(obj *unstructured.Unstructured, field string) (int64, bool) {
	val, found, _ := unstructured.NestedFieldNoCopy(obj.Object, "status", field)
	if !found || val == nil {
		return 0, false
	}
	return number(val), true
}

func number(value interface{}) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	default:
		return 0
	}
}

func nestedString(obj *unstructured.Unstructured, fields ...string) string {
	value, _, _ := unstructured.NestedString(obj.Object, fields...)
	return value
}

func (c *controller) deliverAndRecord(ctx context.Context, sub *unstructured.Unstructured, kind, message string) error {
	last, _, _ := unstructured.NestedString(sub.Object, "status", "lastDelivery")
	lastPhase, _, _ := unstructured.NestedString(sub.Object, "status", "workloadPhase")
	if last == kind && (kind != "Running" || lastPhase == "Running") {
		return nil
	}
	if err := c.deliver(ctx, sub, message); err != nil {
		return c.recordDeliveryFailure(ctx, sub, err, kind+" 通知发送失败: "+err.Error())
	}
	return c.setStatus(ctx, sub, map[string]interface{}{"lastDelivery": kind, "lastDeliveryAt": now(), "message": "通知发送成功"})
}

func (c *controller) deliver(ctx context.Context, sub *unstructured.Unstructured, text string) error {
	ns := nestedString(sub, "spec", "channel", "secretRef", "namespace")
	name := nestedString(sub, "spec", "channel", "secretRef", "name")
	key := nestedString(sub, "spec", "channel", "secretRef", "key")
	secret, err := c.core.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	webhook := strings.TrimSpace(string(secret.Data[key]))
	parsed, err := url.Parse(webhook)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return errors.New("invalid webhook URL")
	}
	if ip := net.ParseIP(parsed.Hostname()); ip != nil && (ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return errors.New("webhook host is not allowed")
	}
	channelType := "webhook"
	if strings.EqualFold(parsed.Hostname(), "open.feishu.cn") {
		channelType = "feishu"
	}
	delays := []time.Duration{0, 10 * time.Second, 30 * time.Second, 2 * time.Minute}
	var last error
	for i, delay := range delays {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		err = c.postWebhook(ctx, webhook, channelType, text)
		if err == nil {
			return nil
		}
		last = err
		var de *deliveryError
		if !errors.As(err, &de) || !de.retryable || i == len(delays)-1 {
			break
		}
	}
	return last
}

func (c *controller) postWebhook(ctx context.Context, webhook, channelType, text string) error {
	payloadValue := map[string]interface{}{
		"msgType": "text",
		"msgData": map[string]interface{}{
			"text": map[string]interface{}{"content": text},
		},
	}
	if channelType == "feishu" {
		payloadValue = map[string]interface{}{"msg_type": "text", "content": map[string]string{"text": text}}
	}
	payload, _ := json.Marshal(payloadValue)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// net/http includes the complete request URL in transport errors. Never
		// persist the webhook token in CR status or controller logs.
		redacted := strings.ReplaceAll(err.Error(), webhook, "[redacted webhook]")
		return &deliveryError{err: errors.New(redacted), retryable: true}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return &deliveryError{err: fmt.Errorf("HTTP %d: %s", resp.StatusCode, body), retryable: true}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &deliveryError{err: fmt.Errorf("HTTP %d: %s", resp.StatusCode, body)}
	}
	var result struct {
		Code          int    `json:"code"`
		StatusCode    int    `json:"StatusCode"`
		Msg           string `json:"msg"`
		StatusMessage string `json:"StatusMessage"`
		ErrCode       int    `json:"errCode"`
		ErrMsg        string `json:"errMsg"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return &deliveryError{err: errors.New("invalid webhook JSON response")}
	}
	if result.Code != 0 || result.StatusCode != 0 || result.ErrCode != 0 {
		return &deliveryError{err: fmt.Errorf("webhook rejected request: %s%s%s", result.Msg, result.StatusMessage, result.ErrMsg)}
	}
	return nil
}

// recordDeliveryFailure records the error without turning a failed send into success.
func (c *controller) recordDeliveryFailure(ctx context.Context, sub *unstructured.Unstructured, deliveryErr error, message string) error {
	if statusErr := c.patchMessage(ctx, sub, message); statusErr != nil {
		return errors.Join(deliveryErr, statusErr)
	}
	return deliveryErr
}

func (c *controller) patchMessage(ctx context.Context, sub *unstructured.Unstructured, message string) error {
	return c.setStatus(ctx, sub, map[string]interface{}{"message": message})
}

func (c *controller) setStatus(ctx context.Context, sub *unstructured.Unstructured, values map[string]interface{}) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := c.dynamic.Resource(subscriptionGVR).Get(ctx, sub.GetName(), metav1.GetOptions{})
		if err != nil {
			return err
		}
		status, _, _ := unstructured.NestedMap(latest.Object, "status")
		if status == nil {
			status = map[string]interface{}{}
		}
		for key, value := range values {
			status[key] = jsonCompatible(value)
		}
		status["observedGeneration"] = latest.GetGeneration()
		if err := unstructured.SetNestedMap(latest.Object, status, "status"); err != nil {
			return err
		}
		_, err = c.dynamic.Resource(subscriptionGVR).UpdateStatus(ctx, latest, metav1.UpdateOptions{})
		return err
	})
}

func jsonCompatible(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]string:
		converted := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			converted[key] = item
		}
		return converted
	case map[string]interface{}:
		converted := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			converted[key] = jsonCompatible(item)
		}
		return converted
	case []string:
		converted := make([]interface{}, len(typed))
		for i, item := range typed {
			converted[i] = item
		}
		return converted
	case []interface{}:
		converted := make([]interface{}, len(typed))
		for i, item := range typed {
			converted[i] = jsonCompatible(item)
		}
		return converted
	default:
		return value
	}
}

func (c *controller) cleanupExpired(ctx context.Context, sub *unstructured.Unstructured, ttl time.Duration) error {
	completed := nestedString(sub, "status", "completedAt")
	t, err := time.Parse(time.RFC3339Nano, completed)
	if err != nil || time.Since(t) < ttl {
		return nil
	}
	return c.deleteSubscription(ctx, sub)
}

func (c *controller) deleteSubscription(ctx context.Context, sub *unstructured.Unstructured) error {
	ns := nestedString(sub, "spec", "channel", "secretRef", "namespace")
	name := nestedString(sub, "spec", "channel", "secretRef", "name")
	if err := c.dynamic.Resource(subscriptionGVR).Delete(ctx, sub.GetName(), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if name != "" {
		_ = c.core.CoreV1().Secrets(ns).Delete(ctx, name, metav1.DeleteOptions{})
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

var _ = corev1.Secret{}

func metricBelongsToAttempt(currentUID, metricUID string) bool {
	return currentUID == "" || currentUID == metricUID
}

func submitterAttemptResetStatus(sessionUID, attemptUID string) map[string]interface{} {
	return map[string]interface{}{
		"lastSubmitterSessionUID": sessionUID, "lastSubmitterAttemptUID": attemptUID,
		"lastTrainStep": int64(-1), "lastRolloutStep": int64(-1),
		"lastPerfRolloutStep": int64(-1), "lastPerfTrainStep": int64(-1), "lastEvalStep": int64(-1),
		"lastTrainProgressAt": "",
	}
}

func submitterAttemptChanged(previousSessionUID, currentSessionUID, previousUID, currentUID string) bool {
	return previousSessionUID != "" && previousSessionUID == currentSessionUID && previousUID != "" && currentUID != "" && previousUID != currentUID
}
