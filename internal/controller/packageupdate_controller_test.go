package controller

import (
	"strings"
	"testing"
	"time"

	api "github.com/sanfouse/rpm-update-operator/api/v1alpha1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestWorkerResult(t *testing.T) {
	for _, test := range []struct {
		name, pkg, message, want string
	}{
		{"scan", "", `{"outcome":"UpdatesAvailable","exitCode":100}`, "UpdatesAvailable"},
		{"upgrade", "tar", `{"outcome":"Updated","exitCode":0}`, "Updated"},
		{"unchanged", "tar", `{"outcome":"Current","exitCode":0}`, "Current"},
		{"bad json", "", "{", "Failed"},
		{"unknown outcome", "", `{"outcome":"OK","exitCode":0}`, "Failed"},
		{"missing code", "", `{"outcome":"Current"}`, "Failed"},
		{"wrong code", "", `{"outcome":"Current","exitCode":1}`, "Failed"},
		{"wrong operation", "tar", `{"outcome":"UpdatesAvailable","exitCode":100}`, "Failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminated := &v1.ContainerStateTerminated{Message: test.message}
			status := v1.PodStatus{Phase: v1.PodSucceeded, ContainerStatuses: []v1.ContainerStatus{
				{Name: "worker", State: v1.ContainerState{Terminated: terminated}},
			}}
			if got := workerResult(status, test.pkg); got.Outcome != test.want {
				t.Fatalf("got %+v, want %s", got, test.want)
			}
			status.Phase = v1.PodFailed
			if got := workerResult(status, test.pkg); got.Outcome != "Failed" {
				t.Fatalf("failed pod returned %+v", got)
			}
		})
	}
}

func TestNoLinuxNodes(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := api.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	update := &api.PackageUpdate{ObjectMeta: metav1.ObjectMeta{Name: "scan"}}
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "win", Labels: map[string]string{v1.LabelOSStable: "windows"}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(update).WithObjects(update, node).Build()
	r := PackageUpdateReconciler{Client: c, Reader: c}
	key := client.ObjectKeyFromObject(update)
	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(t.Context(), key, update); err != nil {
		t.Fatal(err)
	}
	if update.Status.Phase != "Failed" || len(update.Status.Targets) != 0 {
		t.Fatalf("unexpected status %+v", update.Status)
	}
}

func TestStartupTimeout(t *testing.T) {
	created := time.Now()
	deadline := created.Add(10 * time.Minute)
	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.NewTime(created)},
		Status:     v1.PodStatus{Phase: v1.PodPending},
	}
	if got := startupTimeout(pod, deadline.Add(-time.Second)); got != "" {
		t.Fatalf("early timeout: %s", got)
	}
	if got := startupTimeout(pod, deadline); !strings.Contains(got, "Pending") {
		t.Fatalf("missing timeout at deadline: %q", got)
	}
	pod.Status.ContainerStatuses = []v1.ContainerStatus{{
		Name: "worker", State: v1.ContainerState{Waiting: &v1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
	}}
	if got := startupTimeout(pod, deadline); !strings.Contains(got, "ImagePullBackOff") {
		t.Fatalf("missing pull error: %q", got)
	}
	pod.Status.ContainerStatuses[0].State = v1.ContainerState{Running: &v1.ContainerStateRunning{}}
	for _, phase := range []v1.PodPhase{v1.PodPending, v1.PodRunning, v1.PodSucceeded, v1.PodFailed} {
		pod.Status.Phase = phase
		if got := startupTimeout(pod, deadline.Add(time.Hour)); got != "" {
			t.Fatalf("timeout after worker started (%s): %s", phase, got)
		}
	}
}
