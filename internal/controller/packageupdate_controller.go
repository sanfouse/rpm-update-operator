package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	api "github.com/sanfouse/rpm-update-operator/api/v1alpha1"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const workerStartupTimeout = 10 * time.Minute

type PackageUpdateReconciler struct {
	client.Client
	Reader    client.Reader
	Namespace string
	Image     string
}

// +kubebuilder:rbac:groups=maintenance.example.org,resources=packageupdates,verbs=get;list;watch
// +kubebuilder:rbac:groups=maintenance.example.org,resources=packageupdates/status,verbs=update
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;create;delete,namespace=rpm-maintenance,roleName=rpm-workers

func (r *PackageUpdateReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var u api.PackageUpdate
	if err := r.Get(ctx, req.NamespacedName, &u); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	s := &u.Status
	switch {
	case !u.DeletionTimestamp.IsZero() || s.Phase == "Succeeded" || s.Phase == "Failed":
		return ctrl.Result{}, nil
	case s.Phase == "":
		targets, err := r.targets(ctx, u.Spec.NodeName)
		if err != nil {
			return ctrl.Result{}, err
		}
		s.Targets = targets
		s.Phase = "Running"
		if len(targets) == 0 {
			s.Phase = "Failed"
		}
	case len(s.Nodes) < len(s.Targets):
		return r.process(ctx, &u, s.Targets[len(s.Nodes)])
	default:
		s.Phase = "Succeeded"
		for _, n := range s.Nodes {
			if n.Outcome == "Failed" || n.RebootError != "" {
				s.Phase = "Failed"
				break
			}
		}
	}
	return ctrl.Result{}, r.Status().Update(ctx, &u)
}

func (r *PackageUpdateReconciler) targets(ctx context.Context, name string) ([]string, error) {
	if name != "" {
		return []string{name}, nil
	}
	var list v1.NodeList
	if err := r.Reader.List(ctx, &list, client.MatchingLabels{v1.LabelOSStable: "linux"}); err != nil {
		return nil, err
	}
	names := make([]string, len(list.Items))
	for i, node := range list.Items {
		names[i] = node.Name
	}
	slices.Sort(names)
	return names, nil
}

func (r *PackageUpdateReconciler) process(ctx context.Context, u *api.PackageUpdate, node string) (ctrl.Result, error) {
	record := func(result api.PackageResult) (ctrl.Result, error) {
		u.Status.Nodes = append(u.Status.Nodes, api.NodeResult{Name: node, PackageResult: result})
		u.Status.PodUID = ""
		return ctrl.Result{}, r.Status().Update(ctx, u)
	}
	hash := sha256.Sum256([]byte(string(u.UID) + "/" + node))
	key := client.ObjectKey{Namespace: r.Namespace, Name: fmt.Sprintf("rpm-%x", hash[:12])}
	var pod v1.Pod
	err := r.Reader.Get(ctx, key, &pod)
	if apierrors.IsNotFound(err) {
		if u.Status.PodUID != "" {
			return record(failed("worker pod disappeared"))
		}
		var target v1.Node
		err = r.Reader.Get(ctx, client.ObjectKey{Name: node}, &target)
		if apierrors.IsNotFound(err) || (err == nil && target.Labels[v1.LabelOSStable] != "linux") {
			return record(failed("Linux node not found"))
		}
		if err != nil {
			return ctrl.Result{}, err
		}
		pod = r.workerPod(u, key, node)
		err = r.Create(ctx, &pod)
		if apierrors.IsAlreadyExists(err) {
			return ctrl.Result{RequeueAfter: time.Second}, nil
		}
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if !metav1.IsControlledBy(&pod, u) || (u.Status.PodUID != "" && pod.UID != u.Status.PodUID) {
		return record(failed("unexpected worker pod identity"))
	}
	if u.Status.PodUID == "" {
		u.Status.PodUID = pod.UID
		return ctrl.Result{}, r.Status().Update(ctx, u)
	}
	if reason := startupTimeout(&pod, time.Now()); reason != "" {
		// A status change since the GET may mean that DNF has started.
		preconditions := client.Preconditions{UID: &pod.UID, ResourceVersion: &pod.ResourceVersion}
		if err := r.Delete(ctx, &pod, preconditions); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
		return record(failed(reason))
	}
	if pod.Status.Phase != v1.PodSucceeded && pod.Status.Phase != v1.PodFailed {
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	}
	return record(workerResult(pod.Status, u.Spec.PackageName))
}

func startupTimeout(pod *v1.Pod, now time.Time) string {
	if pod.Status.Phase != v1.PodPending || now.Before(pod.CreationTimestamp.Add(workerStartupTimeout)) {
		return ""
	}
	reason := "Pending"
	for _, c := range pod.Status.ContainerStatuses {
		if c.Name != "worker" {
			continue
		}
		if c.State.Running != nil || c.State.Terminated != nil {
			return ""
		}
		if w := c.State.Waiting; w != nil && w.Reason != "" {
			reason = w.Reason
		}
	}
	return fmt.Sprintf("worker startup timeout after %s: %s", workerStartupTimeout, reason)
}

func workerResult(status v1.PodStatus, packageName string) api.PackageResult {
	for _, c := range status.ContainerStatuses {
		t := c.State.Terminated
		if c.Name != "worker" || t == nil {
			continue
		}
		if t.ExitCode != 0 {
			return failed(fmt.Sprintf("worker exited with %d: %s", t.ExitCode, t.Reason))
		}
		if status.Phase != v1.PodSucceeded {
			break
		}
		result := api.PackageResult{ExitCode: -1}
		if err := json.Unmarshal([]byte(t.Message), &result); err != nil {
			return failed("invalid worker termination message")
		}
		switch {
		case result.Outcome == "Failed":
		case result.Outcome == "Current" && result.ExitCode == 0:
		case packageName != "" && result.Outcome == "Updated" && result.ExitCode == 0:
		case packageName == "" && result.Outcome == "UpdatesAvailable" && result.ExitCode == 100:
		default:
			return failed("unexpected worker outcome or exit code")
		}
		return result
	}
	return failed(strings.TrimSpace("worker pod " + string(status.Phase) + " " + status.Reason + " " + status.Message))
}

func failed(message string) api.PackageResult {
	return api.PackageResult{Outcome: "Failed", ExitCode: -1, Message: message}
}

func (r *PackageUpdateReconciler) workerPod(u *api.PackageUpdate, key client.ObjectKey, node string) v1.Pod {
	owner := metav1.NewControllerRef(u, api.SchemeGroupVersion.WithKind("PackageUpdate"))
	owner.BlockOwnerDeletion = nil
	return v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            key.Name,
			Namespace:       key.Namespace,
			Labels:          map[string]string{"app.kubernetes.io/name": "rpm-worker"},
			OwnerReferences: []metav1.OwnerReference{*owner},
		},
		Spec: v1.PodSpec{
			NodeName:                     node,
			HostPID:                      true,
			RestartPolicy:                v1.RestartPolicyNever,
			AutomountServiceAccountToken: ptr.To(false),
			Tolerations:                  []v1.Toleration{{Operator: v1.TolerationOpExists}},
			Containers: []v1.Container{{
				Name:            "worker",
				Image:           r.Image,
				ImagePullPolicy: v1.PullIfNotPresent,
				Args:            []string{"worker", u.Spec.PackageName, time.Now().Add(workerStartupTimeout).UTC().Format(time.RFC3339Nano)},
				SecurityContext: &v1.SecurityContext{Privileged: ptr.To(true)},
			}},
		},
	}
}

func (r *PackageUpdateReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&api.PackageUpdate{}).
		Complete(r)
}
