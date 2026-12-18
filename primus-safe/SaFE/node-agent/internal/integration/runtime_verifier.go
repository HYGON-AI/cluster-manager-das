package integration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	// Every enabled monitor revalidates the sealed Kubernetes identity before
	// executing. A 59-check startup can legitimately require four reads per
	// check inside the 30-second jitter window, which exceeds client-go's
	// default 5 QPS / 10 burst and can starve the same periodic checks forever.
	// These bounds cover that fail-closed verification workload without making
	// the client unlimited.
	runtimeVerifierQPS   float32 = 50
	runtimeVerifierBurst         = 100
)

type KubernetesVerifier struct {
	client          kubernetes.Interface
	namespace       string
	podName         string
	podUID          string
	containerName   string
	gateConfigMap   string
	resourceManager string
	buildDigest     string
	sourceDigest    string
}

func NewKubernetesVerifier(namespace, podName, podUID, containerName, gateConfigMap, resourceManager,
	buildDigest, sourceDigest string) (*KubernetesVerifier, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("create integrated verifier Kubernetes config: %w", err)
	}
	configureRuntimeVerifierRateLimit(config)
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create integrated verifier client: %w", err)
	}
	return NewKubernetesVerifierWithClient(client, namespace, podName, podUID, containerName,
		gateConfigMap, resourceManager, buildDigest, sourceDigest), nil
}

func configureRuntimeVerifierRateLimit(config *rest.Config) {
	config.QPS = runtimeVerifierQPS
	config.Burst = runtimeVerifierBurst
}

func NewKubernetesVerifierWithClient(client kubernetes.Interface, namespace, podName, podUID, containerName,
	gateConfigMap, resourceManager, buildDigest, sourceDigest string) *KubernetesVerifier {
	return &KubernetesVerifier{
		client: client, namespace: namespace, podName: podName, podUID: podUID,
		containerName: containerName, gateConfigMap: gateConfigMap, resourceManager: resourceManager,
		buildDigest: buildDigest, sourceDigest: sourceDigest,
	}
}

func (v *KubernetesVerifier) Verify(ctx context.Context, document GateDocument, mounted []byte) (RuntimeObservation, error) {
	var observation RuntimeObservation
	if v == nil || v.client == nil {
		return observation, fmt.Errorf("integrated runtime verifier is not initialized")
	}
	if v.namespace == "" || v.podName == "" || v.podUID == "" || v.containerName == "" ||
		v.gateConfigMap == "" || v.resourceManager == "" || v.buildDigest == "" || v.sourceDigest == "" {
		return observation, fmt.Errorf("integrated runtime verifier identity is incomplete")
	}
	if document.Runtime.BuildDigest != v.buildDigest || document.Runtime.SourceDigest != v.sourceDigest {
		return observation, fmt.Errorf("compiled build/source digest does not match the integrated gate")
	}
	namespace, err := v.client.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil {
		return observation, fmt.Errorf("read kube-system identity: %w", err)
	}
	if string(namespace.UID) != document.ClusterUID {
		return observation, fmt.Errorf("live kube-system UID does not match the integrated gate")
	}
	gate, err := v.client.CoreV1().ConfigMaps(v.namespace).Get(ctx, v.gateConfigMap, metav1.GetOptions{})
	if err != nil {
		return observation, fmt.Errorf("read live integrated gate ConfigMap: %w", err)
	}
	observation.GateUID = string(gate.UID)
	observation.GateResourceVersion = gate.ResourceVersion
	if gate.Labels["app.kubernetes.io/managed-by"] != "primus-node-agent-integrated" ||
		gate.Labels["app.kubernetes.io/name"] != "primus-safe-node-agent" {
		return observation, fmt.Errorf("live integrated gate ConfigMap ownership is invalid")
	}
	liveRaw, present := gate.Data["consumer-ready.json"]
	if !present {
		return observation, fmt.Errorf("live integrated gate ConfigMap has no consumer-ready.json")
	}
	liveDocument, err := decodeDocument([]byte(liveRaw))
	if err != nil {
		return observation, err
	}
	mountedDocument, err := decodeDocument(mounted)
	if err != nil {
		return observation, err
	}
	if !reflect.DeepEqual(document, mountedDocument) {
		return observation, fmt.Errorf("projected and live integrated gate generations differ")
	}
	if !reflect.DeepEqual(document, liveDocument) && !compatibleActiveRefresh(document, liveDocument) {
		return observation, fmt.Errorf("projected and live integrated gate generations differ")
	}
	pod, err := v.client.CoreV1().Pods(v.namespace).Get(ctx, v.podName, metav1.GetOptions{})
	if err != nil {
		return observation, fmt.Errorf("read own Pod identity: %w", err)
	}
	observation.PodName = pod.Name
	observation.PodUID = string(pod.UID)
	observation.NodeName = pod.Spec.NodeName
	if string(pod.UID) != v.podUID {
		return observation, fmt.Errorf("own Pod UID changed")
	}
	if !containsExactly(document.TargetNodes, pod.Spec.NodeName) {
		return observation, fmt.Errorf("own Node is absent or duplicated in the sealed target set")
	}
	if len(document.Runtime.ImageIDs) != len(document.TargetNodes) {
		return observation, fmt.Errorf("runtime image identity set does not cover the sealed target set")
	}
	owner, err := controllerOwner(pod.OwnerReferences)
	if err != nil {
		return observation, err
	}
	if owner.Kind != "DaemonSet" || owner.Name != document.DaemonSet.Name || string(owner.UID) != document.DaemonSet.UID {
		return observation, fmt.Errorf("own Pod controller does not match the sealed DaemonSet")
	}
	container, status, err := findContainer(pod, v.containerName)
	if err != nil {
		return observation, err
	}
	if container.Image != document.Runtime.ImageReference {
		return observation, fmt.Errorf("own Pod image reference differs from the sealed immutable reference")
	}
	observation.ImageID = status.ImageID
	expectedImageID, present := document.Runtime.ImageIDs[pod.Spec.NodeName]
	if !present || expectedImageID == "" || status.ImageID != expectedImageID {
		return observation, fmt.Errorf("own Pod runtime imageID differs from the sealed node mapping")
	}
	if document.ResourceManager.Name != v.resourceManager {
		return observation, fmt.Errorf("resource-manager name differs from the configured consumer")
	}
	deployment, err := v.client.AppsV1().Deployments(v.namespace).Get(ctx, v.resourceManager, metav1.GetOptions{})
	if err != nil {
		return observation, fmt.Errorf("read resource-manager Deployment: %w", err)
	}
	observation.ResourceManagerUID = string(deployment.UID)
	if string(deployment.UID) != document.ResourceManager.UID ||
		fmt.Sprint(deployment.Generation) != document.ResourceManager.Generation {
		return observation, fmt.Errorf("resource-manager UID/generation drifted")
	}
	if deployment.Status.ObservedGeneration < deployment.Generation ||
		deployment.Status.AvailableReplicas < desiredReplicas(deployment) {
		return observation, fmt.Errorf("resource-manager is not available at its current generation")
	}
	templateHash, err := podTemplateHash(deployment)
	if err != nil {
		return observation, err
	}
	if templateHash != document.ResourceManager.TemplateHash {
		return observation, fmt.Errorf("resource-manager Pod template hash drifted")
	}
	images := deploymentImages(deployment)
	if !reflect.DeepEqual(images, document.ResourceManager.Images) {
		return observation, fmt.Errorf("resource-manager image set drifted")
	}
	return observation, nil
}

func compatibleActiveRefresh(mounted, live GateDocument) bool {
	if mounted.Phase != PhaseActive || live.Phase != PhaseActive || mounted.ExpiresAt == "" || live.ExpiresAt == "" {
		return false
	}
	mountedExpiry, mountedErr := time.Parse(time.RFC3339Nano, mounted.ExpiresAt)
	liveExpiry, liveErr := time.Parse(time.RFC3339Nano, live.ExpiresAt)
	if mountedErr != nil || liveErr != nil || liveExpiry.Before(mountedExpiry) {
		return false
	}
	mounted.ExpiresAt = ""
	live.ExpiresAt = ""
	return reflect.DeepEqual(mounted, live)
}

func containsExactly(values []string, wanted string) bool {
	count := 0
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, duplicate := seen[value]; duplicate {
			return false
		}
		seen[value] = struct{}{}
		if value == wanted {
			count++
		}
	}
	return count == 1
}

func controllerOwner(values []metav1.OwnerReference) (metav1.OwnerReference, error) {
	var result metav1.OwnerReference
	count := 0
	for _, value := range values {
		if value.Controller != nil && *value.Controller {
			result = value
			count++
		}
	}
	if count != 1 {
		return result, fmt.Errorf("own Pod must have exactly one controller ownerReference")
	}
	return result, nil
}

func findContainer(pod *corev1.Pod, name string) (corev1.Container, corev1.ContainerStatus, error) {
	var container corev1.Container
	var status corev1.ContainerStatus
	foundContainer := 0
	foundStatus := 0
	for _, value := range pod.Spec.Containers {
		if value.Name == name {
			container = value
			foundContainer++
		}
	}
	for _, value := range pod.Status.ContainerStatuses {
		if value.Name == name {
			status = value
			foundStatus++
		}
	}
	if foundContainer != 1 || foundStatus != 1 || status.ImageID == "" {
		return container, status, fmt.Errorf("own Pod node-agent container/imageID is not uniquely available")
	}
	return container, status, nil
}

func desiredReplicas(deployment *appsv1.Deployment) int32 {
	if deployment.Spec.Replicas == nil {
		return 1
	}
	return *deployment.Spec.Replicas
}

func deploymentImages(deployment *appsv1.Deployment) []string {
	images := make([]string, 0, len(deployment.Spec.Template.Spec.InitContainers)+len(deployment.Spec.Template.Spec.Containers))
	for _, container := range deployment.Spec.Template.Spec.InitContainers {
		images = append(images, "init:"+container.Name+"="+container.Image)
	}
	for _, container := range deployment.Spec.Template.Spec.Containers {
		images = append(images, "container:"+container.Name+"="+container.Image)
	}
	sort.Strings(images)
	return images
}

func podTemplateHash(deployment *appsv1.Deployment) (string, error) {
	raw, err := json.Marshal(deployment.Spec.Template)
	if err != nil {
		return "", err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(generic)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return fmt.Sprintf("sha256:%x", digest[:]), nil
}
