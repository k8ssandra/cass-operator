// Copyright DataStax, Inc.
// Please see the included license file for details.

package reconciliation

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	record "k8s.io/client-go/tools/events"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	"github.com/k8ssandra/cass-operator/internal/result"
	"github.com/k8ssandra/cass-operator/pkg/dynamicwatch"
)

func TestCalculateReconciliationActions(t *testing.T) {
	t.Skip("This does not test current functionality and is covered by envtests")
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	service := newServiceForCassandraDatacenter(rc.Datacenter)

	// Objects to keep track of

	pod := &corev1.Pod{
		Name:      "cassandradatacenter-example-cluster-cassandradatacenter-example-default-sts-1",
		Namespace: rc.Datacenter.Namespace,
		Labels:    rc.Datacenter.GetRackLabels("default"),
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: "cassandra",
				},
			},
		},
	}

	trackObjects := []runtime.Object{
		rc.Datacenter,
		service,
		pod,
	}

	fakeClient := fake.NewClientBuilder().WithScheme(setupScheme()).WithStatusSubresource(rc.Datacenter, service).WithRuntimeObjects(trackObjects...).Build()
	rc.Client = fakeClient

	result, err := rc.CalculateReconciliationActions()
	assert.NoErrorf(t, err, "Should not have returned an error while calculating reconciliation actions")
	assert.NotNil(t, result, "Result should not be nil")

	result, err = rc.CalculateReconciliationActions()
	assert.NoErrorf(t, err, "Should not have returned an error while calculating reconciliation actions")
	assert.NotNil(t, result, "Result should not be nil")
}

func TestCalculateReconciliationActions_GetServiceError(t *testing.T) {
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	getErr := fmt.Errorf("")
	rc.Client = fake.NewClientBuilder().
		WithScheme(setupScheme()).
		WithStatusSubresource(rc.Datacenter).
		WithRuntimeObjects(rc.Datacenter).
		WithIndex(&corev1.Pod{}, podPVCClaimNameField, podPVCClaimNames).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*corev1.Service); ok {
					return getErr
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}).
		Build()

	_, err := rc.CalculateReconciliationActions()
	assert.Errorf(t, err, "Should have returned an error while calculating reconciliation actions")
}

func TestCalculateReconciliationActions_FailedUpdate(t *testing.T) {
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	updateErr := fmt.Errorf("failed to update CassandraDatacenter with removed finalizers")
	rc.Client = fake.NewClientBuilder().
		WithScheme(setupScheme()).
		WithStatusSubresource(rc.Datacenter).
		WithRuntimeObjects(rc.Datacenter).
		WithIndex(&corev1.Pod{}, podPVCClaimNameField, podPVCClaimNames).
		WithInterceptorFuncs(interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, ok := obj.(*api.CassandraDatacenter); ok {
					return updateErr
				}
				return c.Update(ctx, obj, opts...)
			},
		}).
		Build()

	_, err := rc.CalculateReconciliationActions()
	assert.Errorf(t, err, "Should have returned an error while calculating reconciliation actions")
}

func emptySecretWatcher(rc *ReconciliationContext) {
	rc.SecretWatches = dynamicwatch.NewDynamicSecretWatches(rc.Client)
}

func pvcProto(rc *ReconciliationContext) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{
		Name:      "server-data",
		Namespace: rc.Datacenter.Namespace,
		Labels:    rc.Datacenter.GetDatacenterLabels(),
	}
}

// TestProcessDeletion_FailedDelete fails one step of the deletion process and should not cause
// the removal of the finalizer, instead controller-runtime will return an error and retry later
func TestProcessDeletion_FailedDelete(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	rc.Datacenter.Spec.Size = 0
	rc.Datacenter.SetFinalizers([]string{api.Finalizer})
	now := metav1.Now()
	rc.Datacenter.SetDeletionTimestamp(&now)
	sts, err := newStatefulSetForCassandraDatacenter(nil, "default", rc.Datacenter, 0, imageRegistry)
	assert.NoError(err)
	pvc := pvcProto(rc)
	deleteErr := fmt.Errorf("failed to delete pvc")
	rc.Client = fake.NewClientBuilder().
		WithScheme(setupScheme()).
		WithStatusSubresource(rc.Datacenter).
		WithRuntimeObjects(rc.Datacenter, sts, pvc).
		WithIndex(&corev1.Pod{}, podPVCClaimNameField, podPVCClaimNames).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if _, ok := obj.(*corev1.PersistentVolumeClaim); ok {
					return deleteErr
				}
				return c.Delete(ctx, obj, opts...)
			},
		}).
		Build()
	emptySecretWatcher(rc)

	result, err := rc.CalculateReconciliationActions()
	assert.Errorf(err, "Should have returned an error while calculating reconciliation actions")
	assert.Equal(reconcile.Result{}, result, "Should not requeue request as error does cause requeue")

	storedDC := &api.CassandraDatacenter{}
	getErr := rc.Client.Get(rc.Ctx, client.ObjectKeyFromObject(rc.Datacenter), storedDC)
	assert.NoError(getErr)
	assert.True(controllerutil.ContainsFinalizer(storedDC, api.Finalizer))
}

// TestProcessDeletion verifies the correct amount of calls to k8sClient on the deletion process
func TestProcessDeletion(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	rc.Datacenter.SetFinalizers([]string{api.Finalizer})
	now := metav1.Now()
	rc.Datacenter.SetDeletionTimestamp(&now)
	sts, err := newStatefulSetForCassandraDatacenter(nil, "default", rc.Datacenter, 0, imageRegistry)
	assert.NoError(err)
	pvc := pvcProto(rc)
	rc.Client = fake.NewClientBuilder().
		WithScheme(setupScheme()).
		WithStatusSubresource(rc.Datacenter).
		WithRuntimeObjects(rc.Datacenter, sts, pvc).
		WithIndex(&corev1.Pod{}, podPVCClaimNameField, podPVCClaimNames).
		Build()
	emptySecretWatcher(rc)

	result, err := rc.CalculateReconciliationActions()
	assert.NoError(err)
	assert.Equal(reconcile.Result{}, result, "Should not requeue request")

	storedDC := &api.CassandraDatacenter{}
	getErr := rc.Client.Get(rc.Ctx, client.ObjectKeyFromObject(rc.Datacenter), storedDC)
	assert.True(apierrors.IsNotFound(getErr))
}

func TestProcessDeletionWithMissingSecrets(t *testing.T) {
	tests := []struct {
		name                 string
		deleting             bool
		decommissionOnDelete bool
		scalingDown          bool
		manualTLS            bool
		wantErr              bool
	}{
		{name: "active datacenter with missing user secret", wantErr: true},
		{name: "active datacenter with missing TLS secrets", manualTLS: true, wantErr: true},
		{name: "deletion with missing user secret", deleting: true},
		{name: "deletion with missing TLS secrets", deleting: true, manualTLS: true},
		{name: "decommission on delete with missing user secret", deleting: true, decommissionOnDelete: true, wantErr: true},
		{name: "decommission on delete with missing TLS secrets", deleting: true, decommissionOnDelete: true, manualTLS: true, wantErr: true},
		{name: "deletion while scaling down with missing TLS secrets", deleting: true, scalingDown: true, manualTLS: true, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require := require.New(t)
			mockRc, _, cleanupMockScr := setupTest()
			defer cleanupMockScr()

			dc := mockRc.Datacenter
			dc.SetFinalizers([]string{api.Finalizer})
			dc.Spec.Users = []api.CassandraUser{{SecretName: "missing-user"}}
			if test.manualTLS {
				dc.Spec.ManagementApiAuth.Manual = &api.ManagementApiAuthManualConfig{
					ClientSecretName: "missing-client", ServerSecretName: "missing-server",
				}
			}
			if test.deleting {
				now := metav1.Now()
				dc.SetDeletionTimestamp(&now)
			}
			if test.decommissionOnDelete {
				metav1.SetMetaDataAnnotation(&dc.ObjectMeta, api.DecommissionOnDeleteAnnotation, "true")
			}
			if test.scalingDown {
				dc.SetCondition(*api.NewDatacenterCondition(api.DatacenterScalingDown, corev1.ConditionTrue))
			}
			sts, err := newStatefulSetForCassandraDatacenter(nil, "default", dc, 0, imageRegistry)
			require.NoError(err)
			fakeClient := fake.NewClientBuilder().
				WithScheme(setupScheme()).
				WithStatusSubresource(dc).
				WithRuntimeObjects(dc, sts).
				WithIndex(&corev1.Pod{}, podPVCClaimNameField, podPVCClaimNames).
				Build()

			rc, err := CreateReconciliationContext(mockRc.Ctx, mockRc.Request, fakeClient, fakeClient, mockRc.Scheme,
				record.NewFakeRecorder(100), dynamicwatch.NewDynamicSecretWatches(fakeClient), mockRc.ImageRegistry, false)
			if err == nil {
				err = rc.IsValid(rc.Datacenter)
			}
			if test.wantErr {
				require.Error(err)
				return
			}
			require.NoError(err)

			_, err = rc.CalculateReconciliationActions()
			require.NoError(err)
			getErr := fakeClient.Get(rc.Ctx, client.ObjectKeyFromObject(dc), &api.CassandraDatacenter{})
			require.True(apierrors.IsNotFound(getErr), "datacenter should be deleted, got %v", getErr)
		})
	}
}

func TestProcessDeletion_DecommissionOnDelete(t *testing.T) {
	const (
		singleDc    = `{"entity":[{"DC":"cassandradatacenter-example","STATUS":"NORMAL","IS_ALIVE":"true"},{"DC":"dc2","STATUS":"LEFT","IS_ALIVE":"false"}]}`
		multiDc     = `{"entity":[{"DC":"cassandradatacenter-example","STATUS":"NORMAL","IS_ALIVE":"true"},{"DC":"dc2","STATUS":"NORMAL","IS_ALIVE":"true"}]}`
		otherDcDown = `{"entity":[{"DC":"cassandradatacenter-example","STATUS":"NORMAL","IS_ALIVE":"true"},{"DC":"dc2","STATUS":"NORMAL","IS_ALIVE":"false"}]}`
		noEndpoints = `{"entity":[]}`
	)
	tests := []struct {
		name               string
		responses          [2]string
		firstPodState      string
		firstPodNotReady   bool
		noPods             bool
		decommissioning    bool
		scaledDown         bool
		stopped            bool
		want               result.ReconcileResult
		wantErr            bool
		wantDecommission   bool
		wantReplicas       int32
		wantCalls          [2]int
		wantEventSubstring string
	}{
		{name: "multiple datacenters are decommissioned", responses: [2]string{multiDc, multiDc}, want: result.Continue(), wantDecommission: true, wantReplicas: 2, wantCalls: [2]int{1, 0}},
		{name: "down datacenter is still decommissioned", responses: [2]string{otherDcDown, otherDcDown}, want: result.Continue(), wantDecommission: true, wantReplicas: 2, wantCalls: [2]int{1, 0}},
		{name: "single datacenter is deleted without decommission", responses: [2]string{singleDc, singleDc}, want: result.RequeueSoon(5), wantReplicas: 0, wantCalls: [2]int{1, 0}, wantEventSubstring: "only datacenter"},
		{name: "failing pod falls back to next pod", responses: [2]string{"", multiDc}, want: result.Continue(), wantDecommission: true, wantReplicas: 2, wantCalls: [2]int{1, 1}},
		{name: "empty metadata falls back to next pod", responses: [2]string{noEndpoints, multiDc}, want: result.Continue(), wantDecommission: true, wantReplicas: 2, wantCalls: [2]int{1, 1}},
		{name: "decommissioning pod is not queried", responses: [2]string{multiDc, singleDc}, firstPodState: stateDecommissioning, want: result.RequeueSoon(5), wantReplicas: 0, wantCalls: [2]int{0, 1}},
		{name: "not ready pod is not queried", responses: [2]string{multiDc, singleDc}, firstPodNotReady: true, want: result.RequeueSoon(5), wantReplicas: 0, wantCalls: [2]int{0, 1}},
		{name: "all pods failing returns an error", responses: [2]string{"", ""}, wantErr: true, wantReplicas: 2, wantCalls: [2]int{1, 1}},
		{name: "no topology waits", responses: [2]string{noEndpoints, noEndpoints}, want: result.RequeueSoon(5), wantReplicas: 2, wantCalls: [2]int{1, 1}, wantEventSubstring: "Unable to read the cluster topology"},
		{name: "ongoing decommission is not reevaluated", responses: [2]string{singleDc, singleDc}, decommissioning: true, want: result.Continue(), wantDecommission: true, wantReplicas: 2},
		{name: "decommissioned datacenter is deleted", noPods: true, decommissioning: true, want: result.Done(), wantDecommission: true, wantReplicas: 2},
		{name: "terminating pods are not queried after deletion without decommission", responses: [2]string{multiDc, multiDc}, scaledDown: true, want: result.Done()},
		{name: "stopped datacenter is still queried", responses: [2]string{multiDc, multiDc}, scaledDown: true, stopped: true, want: result.Continue(), wantDecommission: true, wantCalls: [2]int{1, 0}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc, _, cleanupMockScr := setupTest()
			defer cleanupMockScr()

			rc.Datacenter.SetFinalizers([]string{api.Finalizer})
			rc.Datacenter.Annotations = map[string]string{api.DecommissionOnDeleteAnnotation: "true"}
			now := metav1.Now()
			rc.Datacenter.SetDeletionTimestamp(&now)
			if tt.decommissioning {
				rc.Datacenter.SetCondition(api.DatacenterCondition{Type: api.DatacenterDecommission, Status: corev1.ConditionTrue})
			}
			rc.Datacenter.Spec.Stopped = tt.stopped
			replicas := 2
			if tt.scaledDown {
				replicas = 0
			}
			sts, err := newStatefulSetForCassandraDatacenter(nil, "default", rc.Datacenter, replicas, imageRegistry)
			require.NoError(t, err)

			objs := []runtime.Object{rc.Datacenter, sts}
			var servers [2]*fakeMgmtApiServer
			for i, response := range tt.responses {
				servers[i] = newFakeMgmtApiServer(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/api/v0/metadata/endpoints" || response == "" {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					_, _ = w.Write([]byte(response))
				})
				if tt.noPods {
					continue
				}
				pod := &corev1.Pod{
					Name:      getStatefulSetPodNameForIdx(sts, int32(i)),
					Namespace: rc.Datacenter.Namespace,
					Labels:    rc.Datacenter.GetDatacenterLabels(),
					Spec:      corev1.PodSpec{Containers: []corev1.Container{{Name: "cassandra"}}},
					Status:    corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "cassandra", Ready: true}}},
				}
				pod.Labels[api.CassNodeState] = stateStarted
				if i == 0 {
					if tt.firstPodState != "" {
						pod.Labels[api.CassNodeState] = tt.firstPodState
					}
					pod.Status.ContainerStatuses[0].Ready = !tt.firstPodNotReady
				}
				servers[i].attachToPod(t, pod)
				objs = append(objs, pod)
			}
			rc.NodeMgmtClient = servers[0].client(rc.ReqLogger)
			rc.Client = fake.NewClientBuilder().
				WithScheme(setupScheme()).
				WithStatusSubresource(rc.Datacenter).
				WithRuntimeObjects(objs...).
				WithIndex(&corev1.Pod{}, podPVCClaimNameField, podPVCClaimNames).
				Build()
			emptySecretWatcher(rc)
			require.NoError(t, rc.Client.Get(rc.Ctx, client.ObjectKeyFromObject(rc.Datacenter), rc.Datacenter))

			r := rc.ProcessDeletion()
			if tt.wantErr {
				require.True(t, r.Completed())
				_, err := r.Output()
				require.Error(t, err)
			} else {
				require.Equal(t, tt.want, r)
			}

			storedDC := &api.CassandraDatacenter{}
			getErr := rc.Client.Get(rc.Ctx, client.ObjectKeyFromObject(rc.Datacenter), storedDC)
			if tt.want == result.Done() {
				require.True(t, apierrors.IsNotFound(getErr))
			} else {
				require.NoError(t, getErr)
				require.True(t, controllerutil.ContainsFinalizer(storedDC, api.Finalizer))
				require.Equal(t, tt.wantDecommission, storedDC.Status.GetConditionStatus(api.DatacenterDecommission) == corev1.ConditionTrue)
			}

			require.NoError(t, rc.Client.Get(rc.Ctx, client.ObjectKeyFromObject(sts), sts))
			require.Equal(t, tt.wantReplicas, *sts.Spec.Replicas)
			for i, server := range servers {
				server.assertCallCount(t, "/api/v0/metadata/endpoints", tt.wantCalls[i])
			}

			recorder := rc.Recorder.EventRecorderLogger.(*record.FakeRecorder)
			if tt.wantEventSubstring != "" {
				require.Len(t, recorder.Events, 1)
				require.Contains(t, <-recorder.Events, tt.wantEventSubstring)
			}
		})
	}
}

// TestProcessDeletion_NoFinalizer verifies that the removal of finalizer means cass-operator will do nothing
// on the deletion process.
func TestProcessDeletion_NoFinalizer(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	now := metav1.Now()
	rc.Datacenter.SetDeletionTimestamp(&now)

	result, err := rc.CalculateReconciliationActions()
	assert.NoError(err)
	assert.Equal(reconcile.Result{}, result, "Should not requeue request")
}

func TestAddFinalizer(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	err := rc.addFinalizer()
	assert.NoError(err)
	assert.True(controllerutil.ContainsFinalizer(rc.Datacenter, api.Finalizer))

	// This should not add the finalizer again
	rc.Datacenter.Annotations = make(map[string]string)
	rc.Datacenter.Annotations[api.NoFinalizerAnnotation] = "true"
	controllerutil.RemoveFinalizer(rc.Datacenter, api.Finalizer)
	err = rc.addFinalizer()
	assert.NoError(err)
	assert.False(controllerutil.ContainsFinalizer(rc.Datacenter, api.Finalizer))
}

func TestConflictingDcNameOverride(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	err := rc.Client.Create(rc.Ctx, &api.CassandraDatacenter{
		Name:      "dc1",
		Namespace: rc.Datacenter.Namespace,
		Spec: api.CassandraDatacenterSpec{
			ClusterName:    "cluster1",
			DatacenterName: "CassandraDatacenter_example",
		},
		Status: api.CassandraDatacenterStatus{
			DatacenterName: new("CassandraDatacenter_example"),
		},
	})
	assert.NoError(err)

	errs := rc.validateDatacenterNameConflicts()
	assert.NotEmpty(errs, "validateDatacenterNameConflicts should return an error as the datacenter name is already in use")
}

func TestChangeDcNameFailure1(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	rc.Datacenter.Status = api.CassandraDatacenterStatus{
		DatacenterName: new("test"),
	}

	errs := rc.validateDatacenterNameOverride()
	assert.NotEmpty(errs, "validateDatacenterNameOverride should return an error as the datacenter name is being modified")
}

func TestChangeDcNameFailure2(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()

	rc.Datacenter.Spec.DatacenterName = "test"
	rc.Datacenter.Status = api.CassandraDatacenterStatus{
		DatacenterName: new(""),
	}

	errs := rc.validateDatacenterNameOverride()
	assert.NotEmpty(errs, "validateDatacenterNameOverride should return an error as the datacenter name is being modified")
}

func TestChangeDcNameNotModified1(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()
	rc.Datacenter.Spec.DatacenterName = "test"
	rc.Datacenter.Status = api.CassandraDatacenterStatus{
		DatacenterName: new("test"),
	}

	errs := rc.validateDatacenterNameOverride()
	assert.Empty(errs, "validateDatacenterNameOverride should return an error as the datacenter name is being modified")
}

func TestChangeDcNameNotModified2(t *testing.T) {
	assert := assert.New(t)
	rc, _, cleanupMockScr := setupTest()
	defer cleanupMockScr()
	rc.Datacenter.Spec.DatacenterName = "test"
	rc.Datacenter.Status = api.CassandraDatacenterStatus{
		DatacenterName: nil,
	}

	errs := rc.validateDatacenterNameOverride()
	assert.Empty(errs, "validateDatacenterNameOverride should return an error as the datacenter name is being modified")
}

// Regression test for https://github.com/k8ssandra/cass-operator/issues/1049
func TestIsValidReturnsValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(t *testing.T, rc *ReconciliationContext)
		wantErr string
	}{
		{
			name:   "valid datacenter",
			mutate: func(t *testing.T, rc *ReconciliationContext) {},
		},
		{
			name: "valid datacenter that has been ready",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				require.NoError(t, setOperatorProgressStatus(rc, api.ProgressReady))
				require.NotNil(t, rc.Datacenter.Status.DatacenterName)
			},
		},
		{
			name: "valid datacenter with a name override that has been ready",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.DatacenterName = "My Super DC"
				require.NoError(t, setOperatorProgressStatus(rc, api.ProgressReady))
				require.NotNil(t, rc.Datacenter.Status.DatacenterName)
			},
		},
		{
			name: "reserved service label",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.AdditionalServiceConfig.SeedService.Labels = map[string]string{
					"cassandra.datastax.com/reserved": "value",
				}
			},
			wantErr: "configure SeedService with reserved annotations and/or labels",
		},
		{
			name: "management API secret missing",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.ManagementApiAuth.Manual = &api.ManagementApiAuthManualConfig{
					ClientSecretName: "missing-client-secret",
					ServerSecretName: "missing-server-secret",
				}
			},
			wantErr: "missing-client-secret",
		},
		{
			name: "datacenter name override changed",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Status.DatacenterName = new("original")
			},
			wantErr: "cannot be changed after creation",
		},
		{
			name: "sanitized datacenter name already in use",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				require.NoError(t, rc.Client.Create(rc.Ctx, &api.CassandraDatacenter{
					Name:      "dc",
					Namespace: rc.Datacenter.Namespace,
					Spec:      api.CassandraDatacenterSpec{ClusterName: rc.Datacenter.Spec.ClusterName},
				}))
				rc.Datacenter.Name = "dc.011"
			},
			wantErr: "datacenter name/override dc.011/dc is already in use by CassandraDatacenter dc/dc",
		},
		{
			name: "sanitized datacenter name already in use by a newer datacenter",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.CreationTimestamp = metav1.Now()
				require.NoError(t, rc.Client.Create(rc.Ctx, &api.CassandraDatacenter{
					Name:              "dc.011",
					Namespace:         rc.Datacenter.Namespace,
					CreationTimestamp: metav1.NewTime(rc.Datacenter.CreationTimestamp.Add(time.Minute)),
					Spec:              api.CassandraDatacenterSpec{ClusterName: rc.Datacenter.Spec.ClusterName},
				}))
				rc.Datacenter.Name = "dc"
			},
		},
		{
			name: "invalid configuration while deleting",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.DeletionTimestamp = new(metav1.Now())
				rc.Datacenter.Spec.AdditionalServiceConfig.SeedService.Labels = map[string]string{
					"cassandra.datastax.com/reserved": "value",
				}
				rc.Datacenter.Status.DatacenterName = new("original")
				rc.Datacenter.Spec.StorageConfig.CassandraDataVolumeClaimSpec = nil
			},
		},
		{
			name: "invalid configuration while deleting with decommission",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.DeletionTimestamp = new(metav1.Now())
				rc.Datacenter.Annotations = map[string]string{api.DecommissionOnDeleteAnnotation: "true"}
				rc.Datacenter.Status.DatacenterName = new("original")
			},
			wantErr: "cannot be changed after creation",
		},
		{
			name: "sanitized datacenter name already in use while deleting",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				require.NoError(t, rc.Client.Create(rc.Ctx, &api.CassandraDatacenter{
					Name:      "dc",
					Namespace: rc.Datacenter.Namespace,
					Spec:      api.CassandraDatacenterSpec{ClusterName: rc.Datacenter.Spec.ClusterName},
				}))
				rc.Datacenter.Name = "dc.011"
				rc.Datacenter.DeletionTimestamp = new(metav1.Now())
			},
			wantErr: "is already in use by CassandraDatacenter dc/dc",
		},
		{
			name: "multiple errors",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.ManagementApiAuth.Manual = &api.ManagementApiAuthManualConfig{
					ClientSecretName: "missing-client-secret",
					ServerSecretName: "missing-server-secret",
				}
				rc.Datacenter.Status.DatacenterName = new("original")
			},
			wantErr: "cannot be changed after creation",
		},
		{
			name: "volume claim spec missing",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.StorageConfig.CassandraDataVolumeClaimSpec = nil
			},
			wantErr: "cassandraDataVolumeClaimSpec is required",
		},
		{
			name: "storage class name missing uses the default storage class",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.StorageConfig.CassandraDataVolumeClaimSpec.StorageClassName = nil
			},
		},
		{
			name: "access modes missing",
			mutate: func(t *testing.T, rc *ReconciliationContext) {
				rc.Datacenter.Spec.StorageConfig.CassandraDataVolumeClaimSpec.AccessModes = nil
			},
			wantErr: "accessModes is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc, _, cleanupMockScr := setupTest()
			defer cleanupMockScr()
			tt.mutate(t, rc)

			err := rc.IsValid(rc.Datacenter)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
