// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package main

import (
	"context"
	"crypto/tls"
	"flag"
	"os"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	prefixv1alpha1 "github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/controller"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/logger"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/metrics"
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(prefixv1alpha1.AddToScheme(scheme))
}

func main() {
	var (
		enableLeaderElection bool
		probeAddr            string
		enableHTTP2          bool
		logLevel             string
		logType              string
	)
	flag.BoolVar(&enableLeaderElection, "leader-elect", true,
		"Enable leader election for controller manager. Enabling this ensures there is only one active controller manager.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.StringVar(&logLevel, "log-level", "info", "Log level (debug, info, warn, error)")
	flag.StringVar(&logType, "log-type", "json", "Log type (json, text)")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	flag.Parse()

	logger.Setup(logLevel, logType)

	ctx := ctrl.SetupSignalHandler()

	if err := metrics.Setup(ctx, "ipv6-prefix-operator"); err != nil {
		setupLog.Error(err, "failed to configure OpenTelemetry metrics")
		os.Exit(1)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := metrics.Shutdown(shutdownCtx); err != nil {
			setupLog.Error(err, "failed to shut down OpenTelemetry metrics")
		}
	}()
	go func() {
		if err := metrics.Serve(ctx); err != nil {
			setupLog.Error(err, "OpenTelemetry Prometheus endpoint failed")
		}
	}()

	// HTTP/2 is disabled by default because of its stream cancellation and
	// rapid reset vulnerabilities.
	tlsOpts := []func(*tls.Config){}
	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, func(c *tls.Config) {
			setupLog.Info("Disabling HTTP/2")
			c.NextProtos = []string{"http/1.1"}
		})
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0", TLSOpts: tlsOpts},
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "ipv6-prefix-operator.prefix.walnuts.dev",
	})
	if err != nil {
		setupLog.Error(err, "failed to start manager")
		os.Exit(1)
	}

	if err := controller.SetupIndexesWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to setup field indexer")
		os.Exit(1)
	}

	dynamicPrefixReconciler := controller.NewDynamicPrefixReconciler(
		mgr.GetClient(),
		mgr.GetScheme(),
		controller.DefaultSourceFactory,
	)
	if err := dynamicPrefixReconciler.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicPrefix")
		os.Exit(1)
	}

	if err := (&controller.DynamicIPPoolReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicIPPool")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager")
	if err := mgr.Start(ctx); err != nil {
		setupLog.Error(err, "failed to run manager")
		os.Exit(1)
	}
}
