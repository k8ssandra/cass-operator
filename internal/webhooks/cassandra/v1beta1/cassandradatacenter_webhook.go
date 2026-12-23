// Copyright DataStax, Inc.
// Please see the included license file for details.

package v1beta1

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/google/go-cmp/cmp"
	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	corev1 "k8s.io/api/core/v1"
)

// log is for logging in this package.
const (
	datastaxPrefix string = "cassandra.datastax.com"
)

var log = logf.Log.WithName("api")

// SetupCassandraDatacenterWebhookWithManager registers the webhook for CassandraDatacenter in the manager.
func SetupCassandraDatacenterWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &api.CassandraDatacenter{}).
		WithValidator(&CassandraDatacenterCustomValidator{}).
		WithDefaulter(&CassandraDatacenterCustomDefaulter{}).
		Complete()
}

// +kubebuilder:webhook:path=/mutate-cassandra-datastax-com-v1beta1-cassandradatacenter,mutating=true,failurePolicy=fail,sideEffects=None,groups=cassandra.datastax.com,resources=cassandradatacenters,verbs=create;update,versions=v1beta1,name=mcassandradatacenter.kb.io,admissionReviewVersions=v1
// +kubebuilder:webhook:path=/validate-cassandra-datastax-com-v1beta1-cassandradatacenter,mutating=false,failurePolicy=fail,sideEffects=None,groups=cassandra.datastax.com,resources=cassandradatacenters,verbs=create;update,versions=v1beta1,name=vcassandradatacenter.kb.io,admissionReviewVersions=v1

// CassandraDatacenterCustomDefaulter struct is responsible for setting default values on the custom resource of the
// Kind CassandraDatacenter when those are created or updated.
type CassandraDatacenterCustomDefaulter struct{}

// Default implements webhook.CustomDefaulter so a webhook will be registered for the Kind CassandraDatacenter.
func (d *CassandraDatacenterCustomDefaulter) Default(ctx context.Context, dc *api.CassandraDatacenter) error {
	return nil
}

// CassandraDatacenterCustomValidator struct is responsible for validating the CassandraDatacenter resource
// when it is created, updated, or deleted.
type CassandraDatacenterCustomValidator struct{}

// ValidateCreate implements webhook.CustomValidator so a webhook will be registered for the type CassandraDatacenter.
func (v *CassandraDatacenterCustomValidator) ValidateCreate(ctx context.Context, dc *api.CassandraDatacenter) (admission.Warnings, error) {
	log.Info("Validation for CassandraDatacenter upon creation", "name", dc.GetName())

	if err := ValidateSingleDatacenter(dc); err != nil {
		return admission.Warnings{}, err
	}

	return append(ValidateDeprecatedFieldUsage(dc), ValidateTLSMinVersionConfig(dc)...), nil
}

// ValidateUpdate implements webhook.CustomValidator so a webhook will be registered for the type CassandraDatacenter.
func (v *CassandraDatacenterCustomValidator) ValidateUpdate(ctx context.Context, oldDc, dc *api.CassandraDatacenter) (admission.Warnings, error) {
	log.Info("Validation for CassandraDatacenter upon update", "name", dc.GetName())

	if metav1.HasAnnotation(dc.ObjectMeta, api.BypassWebhookValidationsAnnotation) &&
		dc.Annotations[api.BypassWebhookValidationsAnnotation] == "true" {
		log.Info("Webhook validations bypassed with annotation")

		return nil, nil
	}

	if err := ValidateSingleDatacenter(dc); err != nil {
		return nil, err
	}

	if err := ValidateDatacenterFieldChanges(oldDc, dc); err != nil {
		return nil, err
	}

	return append(ValidateDeprecatedFieldUsage(dc), ValidateTLSMinVersionConfig(dc)...), nil
}

// ValidateDelete implements webhook.CustomValidator so a webhook will be registered for the type CassandraDatacenter.
func (v *CassandraDatacenterCustomValidator) ValidateDelete(ctx context.Context, dc *api.CassandraDatacenter) (admission.Warnings, error) {
	return nil, nil
}

// ValidateSingleDatacenter checks that no values are improperly set on a CassandraDatacenter
func ValidateSingleDatacenter(dc *api.CassandraDatacenter) error {
	if dc.Spec.ServerType == "cassandra" && dc.Spec.DseWorkloads != nil {
		if dc.Spec.DseWorkloads.AnalyticsEnabled || dc.Spec.DseWorkloads.GraphEnabled || dc.Spec.DseWorkloads.SearchEnabled {
			return attemptedTo("enable DSE workloads if server type is Cassandra")
		}
	}

	isDse := dc.Spec.ServerType == "dse"
	isCassandra3 := dc.Spec.ServerType == "cassandra" && strings.HasPrefix(dc.Spec.ServerVersion, "3.")

	var c map[string]any
	if dc.Spec.Config != nil {
		if err := json.Unmarshal(dc.Spec.Config, &c); err != nil {
			return fmt.Errorf("unable to parse config json: %v", err)
		}
	}

	_, hasJvmOptions := c["jvm-options"]
	_, hasJvmServerOptions := c["jvm-server-options"]
	_, hasDseYaml := c["dse-yaml"]

	serverStr := fmt.Sprintf("%s-%s", dc.Spec.ServerType, dc.Spec.ServerVersion)
	if hasJvmOptions && !isCassandra3 {
		return attemptedTo("define config jvm-options with %s", serverStr)
	}
	if hasJvmServerOptions && isCassandra3 {
		return attemptedTo("define config jvm-server-options with %s", serverStr)
	}
	if hasDseYaml && !isDse {
		return attemptedTo("define config dse-yaml with %s", serverStr)
	}

	if dc.Spec.MaxUnavailable != nil {
		maxUnavailable, err := intstr.GetScaledValueFromIntOrPercent(dc.Spec.MaxUnavailable, int(dc.Spec.Size), true)
		if err != nil || maxUnavailable < 0 {
			return attemptedTo("use invalid maxUnavailable value '%s'", dc.Spec.MaxUnavailable.String())
		}
	}

	// if using multiple nodes per worker, requests and limits should be set for both cpu and memory
	if dc.Spec.AllowMultipleNodesPerWorker {
		if dc.Spec.Resources.Requests.Cpu().IsZero() ||
			dc.Spec.Resources.Limits.Cpu().IsZero() ||
			dc.Spec.Resources.Requests.Memory().IsZero() ||
			dc.Spec.Resources.Limits.Memory().IsZero() {
			return attemptedTo("use multiple nodes per worker without cpu and memory requests and limits")
		}
	}

	if err := ValidateServiceLabelsAndAnnotations(dc); err != nil {
		return err
	}

	if err := ValidateAdditionalVolumes(dc); err != nil {
		return err
	}

	if err := ValidateManagementApiTLSMinVersion(dc); err != nil {
		return err
	}

	return ValidateFQLConfig(dc)
}

// ValidateDatacenterFieldChanges checks that no values are improperly changing while updating
// a CassandraDatacenter
func ValidateDatacenterFieldChanges(oldDc *api.CassandraDatacenter, newDc *api.CassandraDatacenter) error {
	if oldDc.Spec.ClusterName != newDc.Spec.ClusterName {
		return attemptedTo("change clusterName")
	}

	if oldDc.Spec.DatacenterName != newDc.Spec.DatacenterName {
		return attemptedTo("change datacenterName")
	}

	if oldDc.Spec.AllowMultipleNodesPerWorker != newDc.Spec.AllowMultipleNodesPerWorker {
		return attemptedTo("change allowMultipleNodesPerWorker")
	}

	if oldDc.Spec.SuperuserSecretName != newDc.Spec.SuperuserSecretName {
		return attemptedTo("change superuserSecretName")
	}

	if oldDc.Spec.DeprecatedServiceAccount != newDc.Spec.DeprecatedServiceAccount {
		return attemptedTo("change serviceAccount")
	}

	oldClaimSpec := oldDc.Spec.StorageConfig.CassandraDataVolumeClaimSpec.DeepCopy()
	newClaimSpec := newDc.Spec.StorageConfig.CassandraDataVolumeClaimSpec.DeepCopy()
	if oldClaimSpec != nil && newClaimSpec != nil {
		oldStorageRequest := oldClaimSpec.Resources.Requests[corev1.ResourceStorage]
		newStorageRequest := newClaimSpec.Resources.Requests[corev1.ResourceStorage]

		if oldStorageRequest.Cmp(newStorageRequest) > 0 {
			return attemptedTo(
				"shrink storageConfig.CassandraDataVolumeClaimSpec from %s to %s", oldStorageRequest.String(), newStorageRequest.String())
		}
	}

	// CassandraDataVolumeClaimSpec changes are disallowed
	if metav1.HasAnnotation(newDc.ObjectMeta, api.AllowStorageChangesAnnotation) && newDc.Annotations[api.AllowStorageChangesAnnotation] == "true" {
		// If the AllowStorageChangesAnnotation is set, we allow changes to the CassandraDataVolumeClaimSpec sizes, but not other fields
		oldClaimSpec.Resources.Requests = newClaimSpec.Resources.Requests
	}

	if !apiequality.Semantic.DeepEqual(oldClaimSpec, newClaimSpec) {
		pvcSourceDiff := cmp.Diff(oldClaimSpec, newClaimSpec)
		return attemptedTo("change storageConfig.CassandraDataVolumeClaimSpec, diff: %s", pvcSourceDiff)
	}

	if oldDc.Spec.Size != newDc.Spec.Size {
		if oldDc.GetConditionStatus(api.DatacenterScalingUp) == corev1.ConditionTrue {
			return attemptedTo("change size while datacenter is still scaling up")
		}

		if oldDc.GetConditionStatus(api.DatacenterScalingDown) == corev1.ConditionTrue {
			// Here we don't want to allow any changes as scaling down is a lot heavier operation
			return attemptedTo("change size while datacenter is still scaling down")
		}
	}

	// Topology changes - Racks
	// - Rack Name and Zone changes are disallowed.
	// - Removing racks is not supported.
	// - Reordering the rack list is not supported.
	// - Any new racks must be added to the end of the current rack list.

	oldRacks := oldDc.GetRacks()
	newRacks := newDc.GetRacks()

	if len(oldRacks) > len(newRacks) {
		return attemptedTo("remove rack")
	}

	newRackCount := len(newRacks) - len(oldRacks)
	if newRackCount > 0 {
		newSizeDifference := newDc.Spec.Size - oldDc.Spec.Size
		oldRackNodeSplit := api.SplitRacks(int(oldDc.Spec.Size), len(oldRacks))
		minNodesFromOldRacks := oldRackNodeSplit[len(oldRackNodeSplit)-1]
		minSizeAdjustment := minNodesFromOldRacks * newRackCount

		if newSizeDifference <= 0 {
			return attemptedTo("add rack without increasing size")
		}

		if int(newSizeDifference) < minSizeAdjustment {
			return attemptedTo(
				"add racks without increasing size enough to prevent existing"+
					" nodes from moving to new racks to maintain balance.\n"+
					"New racks added: %d, size increased by: %d. Expected size increase to be at least %d",
				newRackCount, newSizeDifference, minSizeAdjustment)
		}
	}

	for index, oldRack := range oldRacks {
		newRack := newRacks[index]
		if oldRack.Name != newRack.Name {
			return attemptedTo("change rack name from '%s' to '%s'",
				oldRack.Name,
				newRack.Name)
		}
		if oldRack.DeprecatedZone != newRack.DeprecatedZone {
			if newRack.DeprecatedZone != "" {
				return attemptedTo("change rack zone from '%s' to '%s'",
					oldRack.DeprecatedZone,
					newRack.DeprecatedZone)
			}
		}
	}

	return nil
}

// ValidateDeprecatedFieldUsage prevents adding fields that are deprecated
func ValidateDeprecatedFieldUsage(dc *api.CassandraDatacenter) admission.Warnings {
	warnings := admission.Warnings{}
	for _, rack := range dc.GetRacks() {
		if rack.DeprecatedZone != "" {
			warnings = append(warnings, deprecatedWarning("zone", "NodeAffinityLabels", ""))
		}
	}

	if dc.Spec.DeprecatedDockerImageRunsAsCassandra != nil && !(*dc.Spec.DeprecatedDockerImageRunsAsCassandra) {
		warnings = append(warnings, deprecatedWarning("dockerImageRunsAsCassandra", "SecurityContext", ""))
	}

	return warnings
}

func ValidateAdditionalVolumes(dc *api.CassandraDatacenter) error {
	for _, volume := range dc.Spec.StorageConfig.AdditionalVolumes {
		if volume.PVCSpec != nil && volume.VolumeSource != nil {
			return attemptedTo("create a volume with both PVCSpec and VolumeSource")
		}

		if volume.PVCSpec == nil && volume.VolumeSource == nil {
			return attemptedTo("create AdditionalVolume without PVCSpec or VolumeSource")
		}
	}

	return nil
}

var ErrFQLNotSupported = fmt.Errorf("full query logging is only supported on OSS Cassandra 4.0+")

func ValidateFQLConfig(dc *api.CassandraDatacenter) error {
	if dc.Spec.Config != nil {
		enabled, err := dc.FullQueryEnabled()
		if err != nil {
			return err
		}

		if enabled && !dc.DeploymentSupportsFQL() {
			return ErrFQLNotSupported
		}
	}

	return nil
}

func ValidateManagementApiTLSMinVersion(dc *api.CassandraDatacenter) error {
	auth := dc.Spec.ManagementApiAuth
	if auth.Insecure != nil && auth.Manual != nil && auth.Manual.TLSMinVersion != "" {
		return attemptedTo("set managementApiAuth.manual.tlsMinVersion with managementApiAuth.insecure")
	}
	return nil
}

var tls13CipherSuitePrefixes = []string{"TLS_AES_", "TLS_CHACHA20_"}

// ValidateTLSMinVersionConfig warns when the Management API is restricted to TLS 1.3 but
// Cassandra's own encryption options in cassandra-yaml still allow TLS 1.2.
func ValidateTLSMinVersionConfig(dc *api.CassandraDatacenter) admission.Warnings {
	warnings := admission.Warnings{}
	manual := dc.Spec.ManagementApiAuth.Manual
	if manual == nil || manual.TLSMinVersion != api.ManagementApiTLSVersion13 {
		return warnings
	}
	if dc.Spec.ServerType != "cassandra" && dc.Spec.ServerType != "hcd" {
		return warnings
	}
	if dc.Spec.Config == nil {
		return warnings
	}

	var config map[string]any
	if err := json.Unmarshal(dc.Spec.Config, &config); err != nil {
		return warnings
	}
	cassandraYaml, ok := config["cassandra-yaml"].(map[string]any)
	if !ok {
		return warnings
	}

	for _, section := range []string{"server_encryption_options", "client_encryption_options"} {
		options, ok := cassandraYaml[section].(map[string]any)
		if !ok || !encryptionEnabled(section, options) {
			continue
		}
		if !restrictedToTLS13(options) {
			warnings = append(warnings, fmt.Sprintf(
				"managementApiAuth.manual.tlsMinVersion is 1.3, but cassandra-yaml %s still allows TLS 1.2; set protocol: TLSv1.3 to restrict it", section))
		}
		if suites := stringList(options["cipher_suites"]); len(suites) > 0 && !slices.ContainsFunc(suites, isTLS13CipherSuite) {
			warnings = append(warnings, fmt.Sprintf(
				"managementApiAuth.manual.tlsMinVersion is 1.3, but cassandra-yaml %s cipher_suites has no TLS 1.3 cipher suites, such as TLS_AES_128_GCM_SHA256 or TLS_AES_256_GCM_SHA384", section))
		}
	}

	return warnings
}

func encryptionEnabled(section string, options map[string]any) bool {
	if enabled, _ := options["enabled"].(bool); enabled {
		return true
	}
	if optional, _ := options["optional"].(bool); optional {
		return true
	}
	if section == "server_encryption_options" {
		mode, _ := options["internode_encryption"].(string)
		return mode != "" && !strings.EqualFold(mode, "none")
	}
	return false
}

func restrictedToTLS13(options map[string]any) bool {
	if accepted, found := options["accepted_protocols"]; found {
		protocols := stringList(accepted)
		return len(protocols) > 0 && !slices.ContainsFunc(protocols, func(p string) bool {
			return !strings.EqualFold(p, "TLSv1.3")
		})
	}
	protocol, _ := options["protocol"].(string)
	return strings.EqualFold(protocol, "TLSv1.3")
}

func isTLS13CipherSuite(suite string) bool {
	return slices.ContainsFunc(tls13CipherSuitePrefixes, func(prefix string) bool {
		return strings.HasPrefix(suite, prefix)
	})
}

func stringList(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	list := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			list = append(list, s)
		}
	}
	return list
}

func ValidateServiceLabelsAndAnnotations(dc *api.CassandraDatacenter) error {
	// check each service
	addSeedSvc := dc.Spec.AdditionalServiceConfig.AdditionalSeedService
	allPodsSvc := dc.Spec.AdditionalServiceConfig.AllPodsService
	dcSvc := dc.Spec.AdditionalServiceConfig.DatacenterService
	nodePortSvc := dc.Spec.AdditionalServiceConfig.NodePortService
	seedSvc := dc.Spec.AdditionalServiceConfig.SeedService

	services := map[string]api.ServiceConfigAdditions{
		"AdditionalSeedService": addSeedSvc,
		"AllPOdsService":        allPodsSvc,
		"DatacenterService":     dcSvc,
		"NodePOrtService":       nodePortSvc,
		"SeedService":           seedSvc,
	}

	for svcName, config := range services {
		if containsReservedAnnotations(config) || containsReservedLabels(config) {
			return attemptedTo("configure %s with reserved annotations and/or labels (prefix %s)", svcName, datastaxPrefix)
		}
	}

	if metav1.HasAnnotation(dc.ObjectMeta, api.UpdateAllowedAnnotation) {
		updateType := api.AllowUpdateType(dc.Annotations[api.UpdateAllowedAnnotation])
		if updateType != api.AllowUpdateAlways && updateType != api.AllowUpdateOnce {
			return attemptedTo("use %s annotation with value other than 'once' or 'always'", api.UpdateAllowedAnnotation)
		}
	}

	return nil
}

func containsReservedAnnotations(config api.ServiceConfigAdditions) bool {
	return containsReservedPrefixes(config.Annotations)
}

func containsReservedLabels(config api.ServiceConfigAdditions) bool {
	return containsReservedPrefixes(config.Labels)
}

func containsReservedPrefixes(config map[string]string) bool {
	for k := range config {
		if strings.HasPrefix(k, datastaxPrefix) {
			// reserved prefix found
			return true
		}
	}
	return false
}

func attemptedTo(action string, actionStrArgs ...any) error {
	var msg string
	if actionStrArgs != nil {
		msg = fmt.Sprintf(action, actionStrArgs...)
	} else {
		msg = action
	}
	return fmt.Errorf("CassandraDatacenter write rejected, attempted to %s", msg)
}

func deprecatedWarning(field, instead, extra string) string {
	warning := fmt.Sprintf("CassandraDatacenter is using deprecated field '%s'", field)
	if instead != "" {
		warning += fmt.Sprintf(", use '%s' instead", instead)
	}
	if extra != "" {
		warning += ". %s"
	}
	return warning
}
