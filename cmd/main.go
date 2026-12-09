package main

import (
	"encoding/json"
	"fmt"
	"os"

	api "github.com/sanfouse/rpm-update-operator/api/v1alpha1"
	"github.com/sanfouse/rpm-update-operator/internal/controller"
	"github.com/sanfouse/rpm-update-operator/internal/worker"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ctx := ctrl.SetupSignalHandler()
	if (len(os.Args) == 3 || len(os.Args) == 4) && os.Args[1] == "worker" {
		var deadline string
		if len(os.Args) == 4 {
			deadline = os.Args[3]
		}
		result := worker.Host(ctx, os.Args[2], deadline)
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return os.WriteFile("/dev/termination-log", data, 0600)
	}
	if len(os.Args) != 1 {
		return fmt.Errorf("usage: %s [worker PACKAGE [START_DEADLINE]]", os.Args[0])
	}
	namespace, image := os.Getenv("POD_NAMESPACE"), os.Getenv("WORKER_IMAGE")
	if namespace == "" || image == "" {
		return fmt.Errorf("POD_NAMESPACE and WORKER_IMAGE are required")
	}
	ctrl.SetLogger(zap.New())
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := api.AddToScheme(scheme); err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{Scheme: scheme, Metrics: server.Options{BindAddress: "0"}})
	if err != nil {
		return err
	}
	r := &controller.PackageUpdateReconciler{
		Client:    mgr.GetClient(),
		Reader:    mgr.GetAPIReader(),
		Namespace: namespace,
		Image:     image,
	}
	if err := r.SetupWithManager(mgr); err != nil {
		return err
	}
	return mgr.Start(ctx)
}
