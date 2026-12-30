// Copyright DataStax, Inc.
// Please see the included license file for details.

package dynamicwatch

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestUpdateWatchContinuesAfterMissingResource(t *testing.T) {
	watcher := types.NamespacedName{Namespace: "ns", Name: "dc1"}
	missing := types.NamespacedName{Namespace: "ns", Name: "missing"}
	existing := types.NamespacedName{Namespace: "ns", Name: "existing"}

	k8sClient := fake.NewClientBuilder().
		WithObjects(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: existing.Namespace, Name: existing.Name}}).
		Build()
	watches := NewDynamicSecretWatches(k8sClient)

	require.NoError(t, watches.UpdateWatch(watcher, []types.NamespacedName{missing, existing}))

	secret := &corev1.Secret{}
	require.NoError(t, k8sClient.Get(t.Context(), existing, secret))
	require.Equal(t, []types.NamespacedName{watcher}, watches.FindWatchers(secret))
}
