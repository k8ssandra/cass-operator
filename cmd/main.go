/*
Copyright 2021.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	"go.uber.org/zap/zapcore"
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	policyv1 "k8s.io/api/policy/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/certwatcher"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	configv1beta1 "github.com/k8ssandra/cass-operator/apis/config/v1beta1"
	controlv1alpha1 "github.com/k8ssandra/cass-operator/apis/control/v1alpha1"
	controllers "github.com/k8ssandra/cass-operator/internal/controllers/cassandra"
	controlcontrollers "github.com/k8ssandra/cass-operator/internal/controllers/control"
	apiwebhook "github.com/k8ssandra/cass-operator/internal/webhooks/cassandra/v1beta1"
	"github.com/k8ssandra/cass-operator/pkg/dynamicwatch"
	"github.com/k8ssandra/cass-operator/pkg/images"
	"github.com/k8ssandra/cass-operator/pkg/oplabels"
	"github.com/k8ssandra/cass-operator/pkg/utils"
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(api.AddToScheme(scheme))
	utilruntime.Must(configv1beta1.AddToScheme(scheme))
	utilruntime.Must(controlv1alpha1.AddToScheme(scheme))
}

func main() {
	var metricsAddr string
	var pprofAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var maxConcurrentReconciles int
	var reconciliationTimeout time.Duration
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var secureMetricsAuth bool
	var enableHTTP2 bool
	var tlsMinVersion string
	var tlsOpts []func(*tls.Config)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&pprofAddr, "pprof-bind-address", "0", "The address the pprof endpoint binds to. "+
		"Use :8082 to enable the pprof endpoint, or leave as 0 to disable it.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.IntVar(&maxConcurrentReconciles, "max-concurrent-reconciles", 1,
		"Maximum number of concurrent CassandraDatacenter reconciles.")
	flag.DurationVar(&reconciliationTimeout, "reconciliation-timeout", 2*time.Minute,
		"Timeout for each reconciliation.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.BoolVar(&secureMetricsAuth, "metrics-secure-auth", false,
		"If set, the metrics endpoint is secured with authentication and authorization. "+
			"Only applies when --metrics-secure=true. Use --metrics-secure-auth=true to also enable authentication and authorization.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")

	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	flag.StringVar(&tlsMinVersion, "tls-min-version", "VersionTLS12",
		"Minimum TLS version accepted by the metrics and webhook servers. One of VersionTLS12, VersionTLS13.")

	opts := zap.Options{
		Development: true,
		TimeEncoder: zapcore.ISO8601TimeEncoder,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	ns, err := utils.GetWatchNamespace()
	if err != nil {
		setupLog.Error(err, "unable to get WatchNamespace, "+
			"the manager will watch and manage resources in all namespaces")
	}

	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("disabling http/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	minVersionOpt, err := tlsMinVersionOption(tlsMinVersion)
	if err != nil {
		setupLog.Error(err, "invalid --tls-min-version")
		os.Exit(1)
	}
	tlsOpts = append(tlsOpts, minVersionOpt)

	// Create watchers for metrics and webhooks certificates
	var metricsCertWatcher, webhookCertWatcher *certwatcher.CertWatcher

	webhookServer, webhookCertWatcher, err := setupWebhookServer(
		webhookCertPath,
		webhookCertName,
		webhookCertKey,
		tlsOpts,
	)
	if err != nil {
		setupLog.Error(err, "Failed to initialize webhook certificate watcher")
		os.Exit(1)
	}
	metrics.RegisterRESTClientMetrics(
		metrics.MetricRequestLatency,
		metrics.MetricRateLimiterLatency,
		metrics.MetricRequestRetry,
	)

	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics && secureMetricsAuth {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.19.1/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		var err error
		metricsCertWatcher, err = certwatcher.New(
			filepath.Join(metricsCertPath, metricsCertName),
			filepath.Join(metricsCertPath, metricsCertKey),
		)
		if err != nil {
			setupLog.Error(err, "to initialize metrics certificate watcher", "error", err)
			os.Exit(1)
		}

		metricsServerOptions.TLSOpts = append(metricsServerOptions.TLSOpts, func(config *tls.Config) {
			config.GetCertificate = metricsCertWatcher.GetCertificate
		})
	}

	options := ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		PprofBindAddress:       pprofAddr,
		HealthProbeBindAddress: probeAddr,
		WebhookServer:          webhookServer,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "b569adb7.cassandra.datastax.com",
		Controller: config.Controller{
			ReconciliationTimeout: reconciliationTimeout,
		},
	}

	// Bound the informer cache so cluster-scoped mode (empty WATCH_NAMESPACE) does not
	// cache every object of every watched type across all namespaces:
	//
	//   * Pod/StatefulSet/PodDisruptionBudget/Service informers are label-scoped to
	//     managed-by=cass-operator: the operator only ever reads objects it created,
	//     and it labels all of them. These are the hot read paths (every reconcile),
	//     so they stay cached.
	//   * Secrets are read through live API calls (Client.Cache.DisableFor) because
	//     the operator also reads user-provided secrets (SuperuserSecretName,
	//     Spec.Users, ConfigSecret, management API TLS) that carry no operator label;
	//     the two Secret watches use metadata-only projection (builder.OnlyMetadata),
	//     so no full-object Secret informer ever exists. PVC/StorageClass/
	//     EndpointSlice/Endpoints/ConfigMap reads are cold paths and also go live,
	//     avoiding lazily-created cluster-wide informers for those types.
	//   * All cached objects are stripped of managedFields and the kubectl
	//     last-applied-configuration annotation, which often dominate object size.
	managedByOperator := labels.SelectorFromSet(labels.Set{
		oplabels.ManagedByLabel: oplabels.ManagedByLabelValue,
	})

	watchedByOperator := labels.SelectorFromSet(labels.Set{
		dynamicwatch.WatchedLabel: "true",
	})
	options.Cache = cache.Options{
		DefaultNamespaces: map[string]cache.Config{},
		DefaultTransform:  stripHeavyMetadata(),
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Pod{}:                   {Label: managedByOperator},
			&appsv1.StatefulSet{}:           {Label: managedByOperator},
			&policyv1.PodDisruptionBudget{}: {Label: managedByOperator},
			&corev1.Service{}:               {Label: managedByOperator},
			&corev1.Secret{}:                {Label: watchedByOperator},
		},
	}
	options.Client = client.Options{
		Cache: &client.CacheOptions{
			EnableReadYourWritesConsistency: new(false),
			DisableFor: []client.Object{
				&corev1.PersistentVolumeClaim{},
				&corev1.ConfigMap{},
				&corev1.Endpoints{}, //nolint:staticcheck // This is to remove old ones
				&discoveryv1.EndpointSlice{},
				&storagev1.StorageClass{},
			},
		},
	}

	clusterScoped := len(ns) == 0

	// Add support for MultiNamespace set in WATCH_NAMESPACE (e.g ns1,ns2)
	if strings.Contains(ns, ",") {
		setupLog.Info("manager set up with multiple namespaces", "namespaces", ns)
		// configure cluster-scoped with MultiNamespacedCacheBuilder
		namespaces := strings.SplitSeq(ns, ",")
		for namespace := range namespaces {
			options.Cache.DefaultNamespaces[namespace] = cache.Config{}
		}
	} else if ns != "" {
		setupLog.Info("watch namespace configured", "namespace", ns)
		options.Cache.DefaultNamespaces[ns] = cache.Config{}
	}

	watchErrCh := make(chan error, 1)
	options.Cache.DefaultWatchErrorHandler = func(ctx context.Context, r *toolscache.Reflector, err error) {
		toolscache.DefaultWatchErrorHandler(ctx, r, err)
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			select {
			case watchErrCh <- err:
			default:
			}
		}
	}

	cfg := ctrl.GetConfigOrDie()
	mgr, err := ctrl.NewManager(cfg, options)
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	ctx := ctrl.SetupSignalHandler()

	registry, err := setupImageRegistry(ctx, cfg)
	if err != nil {
		setupLog.Error(err, "unable to set up image registry")
		os.Exit(1)
	}

	if err := setupCacheIndexers(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to set up field indexers")
		os.Exit(1)
	}

	if err = (&controllers.CassandraDatacenterReconciler{
		Client:                  mgr.GetClient(),
		APIReader:               mgr.GetAPIReader(),
		Log:                     ctrl.Log.WithName("controllers").WithName("CassandraDatacenter"),
		Scheme:                  mgr.GetScheme(),
		Recorder:                mgr.GetEventRecorder("cass-operator"),
		ImageRegistry:           registry,
		ClusterResources:        clusterScoped,
		MaxConcurrentReconciles: maxConcurrentReconciles,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "CassandraDatacenter")
		os.Exit(1)
	}

	if err = apiwebhook.SetupCassandraDatacenterWebhookWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create webhook", "webhook", "CassandraDatacenter")
		os.Exit(1)
	}

	if err = (&controlcontrollers.CassandraTaskReconciler{
		Client:           mgr.GetClient(),
		APIReader:        mgr.GetAPIReader(),
		Scheme:           mgr.GetScheme(),
		LifecycleContext: ctx,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "CassandraTask")
		os.Exit(1)
	}

	if err = (&controlcontrollers.ScheduledTaskReconciler{
		Client: mgr.GetClient(),
		Log:    ctrl.Log.WithName("controllers").WithName("ScheduledTask"),
		Scheme: mgr.GetScheme(),
		Clock:  &controlcontrollers.RealClock{},
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ScheduledTask")
		os.Exit(1)
	}

	if metricsCertWatcher != nil {
		setupLog.Info("Adding metrics certificate watcher to manager")
		if err := mgr.Add(metricsCertWatcher); err != nil {
			setupLog.Error(err, "unable to add metrics certificate watcher to manager")
			os.Exit(1)
		}
	}

	if webhookCertWatcher != nil {
		setupLog.Info("Adding webhook certificate watcher to manager")
		if err := mgr.Add(webhookCertWatcher); err != nil {
			setupLog.Error(err, "unable to add webhook certificate watcher to manager")
			os.Exit(1)
		}
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager")
	startErrCh := make(chan error, 1)
	go func() {
		startErrCh <- mgr.Start(ctx)
	}()

	select {
	case err := <-startErrCh:
		if err != nil {
			setupLog.Error(err, "problem running manager")
			os.Exit(1)
		}
	case err := <-watchErrCh:
		setupLog.Error(err, "fatal cache watch error; exiting")
		os.Exit(1)
	case <-ctx.Done():
		// graceful shutdown
	}
}

func tlsMinVersionOption(name string) (func(*tls.Config), error) {
	var version uint16
	switch name {
	case "VersionTLS12":
		version = tls.VersionTLS12
	case "VersionTLS13":
		version = tls.VersionTLS13
	default:
		return nil, fmt.Errorf("unsupported TLS version %q, expected VersionTLS12 or VersionTLS13", name)
	}
	return func(c *tls.Config) {
		c.MinVersion = version
	}, nil
}

func setupWebhookServer(webhookCertPath, webhookCertName, webhookCertKey string, tlsOpts []func(*tls.Config)) (webhook.Server, *certwatcher.CertWatcher, error) {
	if len(webhookCertPath) == 0 {
		setupLog.Info("webhooks disabled because --webhook-cert-path was not provided")
		return webhook.NewServer(webhook.Options{Port: -1}), nil, nil
	}

	setupLog.Info("Initializing webhook certificate watcher using provided certificates",
		"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

	webhookCertWatcher, err := certwatcher.New(
		filepath.Join(webhookCertPath, webhookCertName),
		filepath.Join(webhookCertPath, webhookCertKey),
	)
	if err != nil {
		return nil, nil, err
	}

	webhookTLSOpts := append([]func(*tls.Config){}, tlsOpts...)
	webhookTLSOpts = append(webhookTLSOpts, func(config *tls.Config) {
		config.GetCertificate = webhookCertWatcher.GetCertificate
	})

	return webhook.NewServer(webhook.Options{
		TLSOpts: webhookTLSOpts,
	}), webhookCertWatcher, nil
}

// stripHeavyMetadata extends cache.TransformStripManagedFields by also dropping the
// kubectl last-applied-configuration annotation from every cached object: for a
// kubectl-applied object that annotation embeds the full object (including Secret
// data), so it dominates cached-object size — and even survives metadata-only
// projection, since annotations are part of PartialObjectMetadata. Nothing in the
// operator reads it.
func stripHeavyMetadata() toolscache.TransformFunc {
	stripManagedFields := cache.TransformStripManagedFields()
	return func(obj any) (any, error) {
		obj, err := stripManagedFields(obj)
		if err != nil {
			return obj, err
		}
		if m, ok := obj.(metav1.Object); ok {
			annotations := m.GetAnnotations()
			if _, found := annotations[corev1.LastAppliedConfigAnnotation]; found {
				delete(annotations, corev1.LastAppliedConfigAnnotation)
				m.SetAnnotations(annotations)
			}
		}
		return obj, nil
	}
}

func setupCacheIndexers(ctx context.Context, mgr ctrl.Manager) error {
	if err := mgr.GetCache().IndexField(ctx, &corev1.Pod{}, "spec.volumes.persistentVolumeClaim.claimName", func(obj client.Object) []string {
		pod, ok := obj.(*corev1.Pod)
		if !ok {
			return nil
		}

		var pvcNames []string
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim != nil {
				pvcNames = append(pvcNames, volume.PersistentVolumeClaim.ClaimName)
			}
		}
		return pvcNames
	}); err != nil {
		return err
	}

	return nil
}

func setupImageRegistry(ctx context.Context, cfg *rest.Config) (images.ImageRegistry, error) {
	operatorNs, err := utils.GetOperatorNamespace()
	if err != nil {
		setupLog.Error(err, "unable to get operator namespace")
		return nil, err
	}

	uncachedClient, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		setupLog.Error(err, "unable to fetch config connection")
		return nil, err
	}

	registry, err := images.NewImageRegistryFromConfigMap(ctx, client.NewNamespacedClient(uncachedClient, operatorNs))
	if err != nil {
		setupLog.Error(err, "unable to load the image config file")
		return nil, err
	}

	return registry, nil
}
