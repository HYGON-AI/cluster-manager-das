package kube

import (
	"context"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"training-analysis/internal/model"
)

func TestManagedIdentityLabelsRequireIDUIDAndPositiveDispatch(t *testing.T) {
	valid := map[string]string{
		workloadIDLabel:  "train-1",
		workloadUIDLabel: "safe-uid",
		dispatchLabel:    "2",
	}
	wid, uid, dispatch, reason := managedIdentityLabels(valid)
	if reason != "" || wid != "train-1" || uid != "safe-uid" || dispatch != "2" {
		t.Fatalf("valid labels rejected: wid=%q uid=%q dispatch=%q reason=%q", wid, uid, dispatch, reason)
	}

	for name, mutate := range map[string]func(map[string]string){
		"missing-id":       func(v map[string]string) { delete(v, workloadIDLabel) },
		"missing-uid":      func(v map[string]string) { delete(v, workloadUIDLabel) },
		"missing-dispatch": func(v map[string]string) { delete(v, dispatchLabel) },
		"zero-dispatch":    func(v map[string]string) { v[dispatchLabel] = "0" },
		"bad-dispatch":     func(v map[string]string) { v[dispatchLabel] = "not-a-number" },
	} {
		t.Run(name, func(t *testing.T) {
			labels := map[string]string{}
			for key, value := range valid {
				labels[key] = value
			}
			mutate(labels)
			if _, _, _, reason := managedIdentityLabels(labels); reason == "" {
				t.Fatal("invalid labels accepted")
			}
		})
	}
}

func TestPodIdentityMismatchRequiresExactIdentity(t *testing.T) {
	identity := model.WorkloadIdentity{WorkloadID: "train-1", WorkloadUID: "safe-uid", Dispatch: "2"}
	valid := map[string]string{workloadIDLabel: "train-1", workloadUIDLabel: "safe-uid", dispatchLabel: "2"}
	if reason := podIdentityMismatch(valid, identity); reason != "" {
		t.Fatalf("valid Pod identity rejected: %s", reason)
	}

	for label, replacement := range map[string]string{
		workloadIDLabel:  "other-train",
		workloadUIDLabel: "other-uid",
		dispatchLabel:    "3",
	} {
		labels := map[string]string{}
		for key, value := range valid {
			labels[key] = value
		}
		labels[label] = replacement
		if reason := podIdentityMismatch(labels, identity); reason == "" {
			t.Fatalf("mismatched %s accepted", label)
		}
	}

	labels := map[string]string{workloadIDLabel: "train-1", dispatchLabel: "2"}
	if reason := podIdentityMismatch(labels, identity); reason == "" {
		t.Fatal("Pod without workload UID accepted")
	}
}

func TestFindRaySubmitterUsesWorkloadIDAndUIDAndOwnerChain(t *testing.T) {
	identity, pod, job := submitterFixture()
	// Discovery deliberately does not require the dispatch label on the Pod.
	clientset := fake.NewSimpleClientset(pod, job)
	client := &Client{core: clientset}
	got, err := client.FindRaySubmitter(context.Background(), identity)
	if err != nil {
		t.Fatalf("FindRaySubmitter: %v", err)
	}
	if got == nil || got.UID != string(pod.UID) || got.Role != "submitter" || got.ContainerName != "ray-job-submitter" || got.ContainerID != "docker://abcdef1234567890" {
		t.Fatalf("unexpected submitter identity: %+v", got)
	}
	var selector string
	for _, action := range clientset.Actions() {
		if action.Matches("list", "pods") {
			selector = action.(k8stesting.ListAction).GetListRestrictions().Labels.String()
		}
	}
	if selector != "primus-safe.workload.id=training-1,primus-safe.workload.uid=workload-uid" {
		t.Fatalf("Pod selector = %q, want only workload ID and UID", selector)
	}
}

func TestFindRaySubmittersTreatsMissingBatchJobAsTransient(t *testing.T) {
	identity, pod, _ := submitterFixture()
	client := &Client{core: fake.NewSimpleClientset(pod)}
	gots, err := client.FindRaySubmitters(context.Background(), identity)
	if err != nil {
		t.Fatalf("missing BatchJob should be transient, got error: %v", err)
	}
	if len(gots) != 0 {
		t.Fatalf("Pod without its owner Job must not be accepted: %+v", gots)
	}
}

func TestFindRaySubmitterRejectsWrongOwnerChain(t *testing.T) {
	for name, mutate := range map[string]func(*corev1.Pod, *batchv1.Job){
		"wrong-pod-job-uid": func(pod *corev1.Pod, _ *batchv1.Job) {
			pod.OwnerReferences[0].UID = types.UID("old-job-uid")
		},
		"wrong-rayjob-uid": func(_ *corev1.Pod, job *batchv1.Job) {
			job.OwnerReferences[0].UID = types.UID("another-rayjob-uid")
		},
		"wrong-owner-kind": func(_ *corev1.Pod, job *batchv1.Job) {
			job.OwnerReferences[0].Kind = "RayCluster"
		},
	} {
		t.Run(name, func(t *testing.T) {
			identity, pod, job := submitterFixture()
			mutate(pod, job)
			client := &Client{core: fake.NewSimpleClientset(pod, job)}
			got, err := client.FindRaySubmitter(context.Background(), identity)
			if err != nil {
				t.Fatalf("FindRaySubmitter: %v", err)
			}
			if got != nil {
				t.Fatalf("accepted Pod with wrong owner chain: %+v", got)
			}
		})
	}
}

func TestFindRaySubmitterWaitsForMainContainerID(t *testing.T) {
	identity, pod, job := submitterFixture()
	oldPod := pod.DeepCopy()
	oldPod.Name = "ray-training-old-submitter"
	oldPod.UID = types.UID("old-pod-uid")
	oldPod.CreationTimestamp = metav1.NewTime(time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC))
	pod.Name = "ray-training-new-submitter"
	pod.UID = types.UID("new-pod-uid")
	pod.CreationTimestamp = metav1.NewTime(time.Date(2026, 9, 30, 9, 1, 0, 0, time.UTC))
	pod.Status.ContainerStatuses[0].ContainerID = ""
	clientset := fake.NewSimpleClientset(oldPod, pod, job)
	client := &Client{core: clientset}
	gots, err := client.FindRaySubmitters(context.Background(), identity)
	if err != nil || len(gots) != 1 || gots[0].UID != string(oldPod.UID) {
		t.Fatalf("incomplete newer Pod should not hide the complete prior attempt: got=%+v err=%v", gots, err)
	}
	if gots[0].BatchJobUID != string(job.UID) || gots[0].BatchJobBackoffLimit != 6 {
		t.Fatalf("Job identity/default retry budget missing: %+v", gots[0])
	}
	got, err := client.FindRaySubmitter(context.Background(), identity)
	if err != nil || got == nil || got.UID != string(oldPod.UID) {
		t.Fatalf("new Pod without container ID should keep the previous complete attempt discoverable: got=%+v err=%v", got, err)
	}
	pod.Status.ContainerStatuses[0].ContainerID = "docker://abcdef1234567890"
	if _, err := clientset.CoreV1().Pods(identity.Namespace).UpdateStatus(context.Background(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update Pod status: %v", err)
	}
	gots, err = client.FindRaySubmitters(context.Background(), identity)
	if err != nil || len(gots) != 2 || gots[0].UID != string(pod.UID) || gots[1].UID != string(oldPod.UID) {
		t.Fatalf("both complete retries should be returned newest-first: got=%+v err=%v", gots, err)
	}
	got, err = client.FindRaySubmitter(context.Background(), identity)
	if err != nil || got == nil || got.UID != string(pod.UID) {
		t.Fatalf("newest complete submitter: got=%+v err=%v", got, err)
	}
}

func TestFindRaySubmittersReturnsAllVerifiedPodUIDAttempts(t *testing.T) {
	identity, pod, job := submitterFixture()
	older := pod.DeepCopy()
	older.Name = "ray-training-submitter-old"
	older.UID = types.UID("pod-uid-old")
	older.CreationTimestamp = metav1.NewTime(time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC))
	pod.CreationTimestamp = metav1.NewTime(time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC))
	client := &Client{core: fake.NewSimpleClientset(older, pod, job)}
	gots, err := client.FindRaySubmitters(context.Background(), identity)
	if err != nil || len(gots) != 2 {
		t.Fatalf("expected both owner-verified attempts, got=%+v err=%v", gots, err)
	}
	if gots[0].UID != string(pod.UID) || gots[1].UID != string(older.UID) {
		t.Fatalf("attempts must be newest-first: %+v", gots)
	}
}

func submitterFixture() (model.WorkloadIdentity, *corev1.Pod, *batchv1.Job) {
	controller := true
	identity := model.WorkloadIdentity{
		Namespace: "training", JobName: "ray-training", PyTorchJobUID: "rayjob-uid",
		JobKind: "RayJob", WorkloadID: "training-1", WorkloadUID: "workload-uid", Dispatch: "1",
	}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Namespace: identity.Namespace, Name: "ray-training", UID: types.UID("batch-job-uid"),
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "ray.io/v1", Kind: "RayJob", Name: identity.JobName, UID: types.UID(identity.PyTorchJobUID), Controller: &controller}},
	}}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: identity.Namespace, Name: "ray-training-submitter", UID: types.UID("pod-uid"),
			Labels:          map[string]string{workloadIDLabel: identity.WorkloadID, workloadUIDLabel: identity.WorkloadUID},
			Annotations:     map[string]string{mainContainerAnnotation: "ray-job-submitter"},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: job.Name, UID: job.UID, Controller: &controller}},
		},
		Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "ray-job-submitter"}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "ray-job-submitter", ContainerID: "docker://abcdef1234567890"}}},
	}
	return identity, pod, job
}
