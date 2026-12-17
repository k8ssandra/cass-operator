// Copyright DataStax, Inc.
// Please see the included license file for details.

package reconciliation

import (
	"context"
	"fmt"
	"slices"

	"github.com/k8ssandra/cass-operator/internal/result"
	"github.com/k8ssandra/cass-operator/pkg/events"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
)

// deletionNeedsOnlyKubernetes reports whether ProcessDeletion finishes the deletion without the management API
// or ReconcileAllRacks, so secrets only a running datacenter needs may already be gone.
func (rc *ReconciliationContext) deletionNeedsOnlyKubernetes() bool {
	dc := rc.Datacenter
	if dc.GetDeletionTimestamp() == nil {
		return false
	}
	if _, found := dc.Annotations[api.DecommissionOnDeleteAnnotation]; found {
		return false
	}
	return dc.Status.GetConditionStatus(api.DatacenterScalingDown) != corev1.ConditionTrue &&
		dc.Status.GetConditionStatus(api.DatacenterDecommission) != corev1.ConditionTrue
}

// ProcessDeletion ...
func (rc *ReconciliationContext) ProcessDeletion() result.ReconcileResult {
	if rc.Datacenter.GetDeletionTimestamp() == nil {
		return result.Continue()
	}

	// If finalizer was removed, we will not do our finalizer processes
	if !controllerutil.ContainsFinalizer(rc.Datacenter, api.Finalizer) {
		return result.Done()
	}

	// set the label here but no need to remove since we're deleting the CassandraDatacenter
	if err := setOperatorProgressStatus(rc, api.ProgressUpdating); err != nil {
		return result.Error(err)
	}

	origSize := rc.Datacenter.Spec.Size
	if rc.Datacenter.Status.GetConditionStatus(api.DatacenterDecommission) == corev1.ConditionTrue {
		rc.Datacenter.Spec.Size = 0
	}

	if rc.Datacenter.Status.GetConditionStatus(api.DatacenterScalingDown) == corev1.ConditionTrue {
		// ScalingDown is still happening
		rc.Recorder.Event(rc.Datacenter, corev1.EventTypeNormal, events.DecommissionDatacenter, "Datacenter is decommissioning")
		rc.ReqLogger.V(1).Info("Waiting for the decommission to complete first, before deleting")
		return result.Continue()
	}

	decommissionOnDelete := false
	if _, found := rc.Datacenter.Annotations[api.DecommissionOnDeleteAnnotation]; found {
		decommissionOnDelete = true
		dcPods, err := rc.listPods(rc.Datacenter.GetDatacenterLabels())
		if err != nil {
			rc.ReqLogger.Error(err, "Failed to list pods, unable to proceed with deletion")
			return result.Error(err)
		}
		if len(dcPods) > 0 {
			if rc.Datacenter.Status.GetConditionStatus(api.DatacenterDecommission) == corev1.ConditionTrue {
				// Do not revisit the decision, the remaining pods might no longer see the other datacenters
				return result.Continue()
			}
			scaledDown, err := rc.allStatefulSetsScaledDown()
			if err != nil {
				return result.Error(err)
			}
			if scaledDown && !rc.Datacenter.Spec.Stopped {
				// Only the deletion without decommission below scales every StatefulSet to 0, the terminating pods
				// must not be asked for the topology again
				decommissionOnDelete = false
			} else {
				rc.ReqLogger.V(1).Info("Deletion is being processed by the decommission check")
				dcs, err := rc.getClusterDatacenters(dcPods)
				if err != nil {
					rc.ReqLogger.Error(err, "Unable to verify if Cassandra Cluster has multiple datacenters")
					// We can't continue, we risk corrupting the Datacenter
					return result.Error(err)
				}

				dcName := rc.Datacenter.DatacenterName()
				if slices.ContainsFunc(dcs, func(dc string) bool { return dc != dcName }) {
					if err := rc.setConditionStatus(api.DatacenterDecommission, corev1.ConditionTrue); err != nil {
						return result.Error(err)
					}

					rc.ReqLogger.V(1).Info("Decommissioning the datacenter to 0 nodes first before deletion")
					// Exiting to let other parts of the process take care of the decommission
					return result.Continue()
				}

				if !slices.Contains(dcs, dcName) {
					rc.Recorder.Event(rc.Datacenter, corev1.EventTypeWarning, events.DecommissionDatacenter,
						"Unable to read the cluster topology from any datacenter pod, waiting before decommissioning the datacenter. If the datacenter never joined the cluster, remove the decommission-on-delete annotation to delete it without decommission")
					return result.RequeueSoon(5)
				}

				rc.Recorder.Event(rc.Datacenter, corev1.EventTypeNormal, events.DecommissionDatacenter,
					"Datacenter is the only datacenter in the cluster, deleting it without decommission")
				decommissionOnDelete = false
			}
		}
	}

	if !decommissionOnDelete {
		// This is small mini reconcile to make everything 0 sized before we finish deletion, but do not run decommission in Cassandra
		rc.ReqLogger.Info("Proceeding with deletion, setting all StatefulSets to 0 replicas")
		if err := rc.CalculateRackInformation(); err != nil {
			return result.Error(err)
		}

		waitingForRackScale := false
		for _, rackInfo := range rc.desiredRackInformation {
			sts, statefulSetFound, err := rc.GetStatefulSetForRack(rackInfo)
			if err != nil {
				rc.ReqLogger.Error(
					err,
					"Could not locate statefulSet for",
					"Rack", rackInfo.RackName)
				return result.Error(err)
			}

			if statefulSetFound {
				currentReplicas := int(*sts.Spec.Replicas)
				if currentReplicas > 0 {
					waitingForRackScale = true
					if err := rc.UpdateRackNodeCount(sts, 0); err != nil {
						return result.Error(err)
					}
				}
			}
		}
		if waitingForRackScale {
			return result.RequeueSoon(5)
		}
	}

	// Clean up annotation litter on the user Secrets
	err := rc.SecretWatches.RemoveWatcher(types.NamespacedName{
		Name: rc.Datacenter.GetName(), Namespace: rc.Datacenter.GetNamespace(),
	})
	if err != nil {
		rc.ReqLogger.Error(err, "Failed to remove dynamic secret watches for CassandraDatacenter")
	}

	if err := rc.deletePVCs(); err != nil {
		rc.ReqLogger.Error(err, "Failed to delete PVCs for CassandraDatacenter")
		return result.Error(err)
	}

	// Update finalizer to allow delete of CassandraDatacenter
	rc.Datacenter.SetFinalizers(nil)
	rc.Datacenter.Spec.Size = origSize // Has to be set to original size, since 0 isn't allowed for the Update to succeed

	// Update CassandraDatacenter
	if err := rc.Client.Update(rc.Ctx, rc.Datacenter); err != nil {
		return result.Error(err)
	}

	return result.Done()
}

func (rc *ReconciliationContext) allStatefulSetsScaledDown() (bool, error) {
	if err := rc.CalculateRackInformation(); err != nil {
		return false, err
	}
	found := false
	for _, rackInfo := range rc.desiredRackInformation {
		sts, statefulSetFound, err := rc.GetStatefulSetForRack(rackInfo)
		if err != nil {
			return false, err
		}
		if statefulSetFound && *sts.Spec.Replicas > 0 {
			return false, nil
		}
		found = found || statefulSetFound
	}
	return found, nil
}

func (rc *ReconciliationContext) deletePVCs() error {
	rc.ReqLogger.Info("reconciler::deletePVCs")
	logger := rc.ReqLogger.WithValues(
		"cassandraDatacenterNamespace", rc.Datacenter.Namespace,
		"cassandraDatacenterName", rc.Datacenter.Name,
	)

	if metav1.HasAnnotation(rc.Datacenter.ObjectMeta, api.DeletePVCAnnotation) && rc.Datacenter.Annotations[api.DeletePVCAnnotation] == "false" {
		logger.Info("Skipping PVC deletion since annotation is set to false")
		return nil
	}

	persistentVolumeClaimList, err := rc.listPVCs(rc.Datacenter.GetDatacenterLabels())
	if err != nil {
		if errors.IsNotFound(err) {
			logger.Info("No PVCs found for CassandraDatacenter")
			return nil
		}
		logger.Error(err, "Failed to list PVCs for cassandraDatacenter")
		return err
	}

	logger.Info(
		"Found PVCs for cassandraDatacenter",
		"numPVCs", len(persistentVolumeClaimList))

	for _, pvc := range persistentVolumeClaimList {
		if isBeingUsed, err := rc.isBeingUsed(pvc); err != nil {
			logger.Error(err, "Failed to check if PVC is being used")
			return err
		} else if isBeingUsed {
			return fmt.Errorf("PersistentVolumeClaim %s is still being used by a pod", pvc.Name)
		}

		if err := rc.Client.Delete(rc.Ctx, &pvc); err != nil {
			logger.Error(err, "Failed to delete PVCs for cassandraDatacenter")
			return err
		}
		logger.Info(
			"Deleted PVC",
			"pvcNamespace", pvc.Namespace,
			"pvcName", pvc.Name)
	}

	return nil
}

func (rc *ReconciliationContext) isBeingUsed(pvc corev1.PersistentVolumeClaim) (bool, error) {
	rc.ReqLogger.Info("reconciler::isBeingUsed")

	pods := &corev1.PodList{}

	if err := rc.Client.List(rc.Ctx, pods, &client.ListOptions{Namespace: pvc.Namespace, FieldSelector: fields.SelectorFromSet(fields.Set{"spec.volumes.persistentVolumeClaim.claimName": pvc.Name})}); err != nil {
		rc.ReqLogger.Error(err, "error getting pods for pvc", "pvc", pvc.Name)
		return false, err
	}

	return len(pods.Items) > 0, nil
}

func (rc *ReconciliationContext) listPVCs(selector map[string]string) ([]corev1.PersistentVolumeClaim, error) {
	rc.ReqLogger.Info("reconciler::listPVCs")

	listOptions := &client.ListOptions{
		Namespace:     rc.Datacenter.Namespace,
		LabelSelector: labels.SelectorFromSet(selector),
	}

	persistentVolumeClaimList := &corev1.PersistentVolumeClaimList{
		TypeMeta: metav1.TypeMeta{
			Kind:       "PersistentVolumeClaim",
			APIVersion: "v1",
		},
	}

	pvcList, err := persistentVolumeClaimList, rc.Client.List(rc.Ctx, persistentVolumeClaimList, listOptions)
	if err != nil {
		return nil, err
	}

	return pvcList.Items, nil
}

func storageClass(ctx context.Context, c client.Client, storageClassName *string) (*storagev1.StorageClass, error) {
	if storageClassName == nil || *storageClassName == "" {
		storageClassList := &storagev1.StorageClassList{}
		if err := c.List(ctx, storageClassList); err != nil {
			return nil, err
		}

		defaultStorageClasses := make([]storagev1.StorageClass, 0, len(storageClassList.Items))
		for _, storageClass := range storageClassList.Items {
			if metav1.HasAnnotation(storageClass.ObjectMeta, "storageclass.kubernetes.io/is-default-class") && storageClass.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" {
				defaultStorageClasses = append(defaultStorageClasses, storageClass)
			}
		}

		if len(defaultStorageClasses) > 1 {
			return nil, fmt.Errorf("found multiple default storage classes, please specify StorageClassName in the CassandraDatacenter spec")
		} else if len(defaultStorageClasses) == 0 {
			return nil, fmt.Errorf("no default storage class found, please specify StorageClassName in the CassandraDatacenter spec")
		}

		return &defaultStorageClasses[0], nil
	}

	storageClass := &storagev1.StorageClass{}
	if err := c.Get(ctx, types.NamespacedName{Name: *storageClassName}, storageClass); err != nil {
		return nil, err
	}

	return storageClass, nil
}

func (rc *ReconciliationContext) storageExpansion() (bool, error) {
	storageClassName := rc.Datacenter.Spec.StorageConfig.CassandraDataVolumeClaimSpec.StorageClassName
	storageClass, err := storageClass(rc.Ctx, rc.Client, storageClassName)
	if err != nil {
		return false, err
	}

	if storageClass.AllowVolumeExpansion != nil && *storageClass.AllowVolumeExpansion {
		return true, nil
	}

	return false, nil
}
