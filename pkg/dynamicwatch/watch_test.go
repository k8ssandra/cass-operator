// Copyright DataStax, Inc.
// Please see the included license file for details.

package dynamicwatch

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

type watchState struct {
	watchedBy string
	labeled   bool
}

func secretWithState(name types.NamespacedName, state watchState) *corev1.Secret {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Namespace:   name.Namespace,
		Name:        name.Name,
		Annotations: map[string]string{"external": "annotation"},
		Labels:      map[string]string{"external": "label"},
	}}
	if state.watchedBy != "" {
		secret.Annotations[WatchedByAnnotation] = state.watchedBy
	}
	if state.labeled {
		secret.Labels[WatchedLabel] = "true"
	}
	return secret
}

func TestUpdateWatch(t *testing.T) {
	watcher := types.NamespacedName{Namespace: "ns", Name: "dc1"}
	secretA := types.NamespacedName{Namespace: "ns", Name: "a"}
	secretB := types.NamespacedName{Namespace: "ns", Name: "b"}
	otherNamespace := types.NamespacedName{Namespace: "other", Name: "a"}
	missing := types.NamespacedName{Namespace: "ns", Name: "missing"}

	tests := []struct {
		name        string
		secrets     map[types.NamespacedName]watchState
		watched     []types.NamespacedName
		want        map[types.NamespacedName]watchState
		wantPatches int
	}{
		{
			name:        "watches only the requested secrets",
			secrets:     map[types.NamespacedName]watchState{secretA: {}, secretB: {}},
			watched:     []types.NamespacedName{secretA},
			want:        map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}, secretB: {}},
			wantPatches: 1,
		},
		{
			name:        "keeps the other watchers when adding",
			secrets:     map[types.NamespacedName]watchState{secretA: {`["ns/dc2"]`, true}},
			watched:     []types.NamespacedName{secretA},
			want:        map[types.NamespacedName]watchState{secretA: {`["ns/dc2","ns/dc1"]`, true}},
			wantPatches: 1,
		},
		{
			name:    "does not patch a secret that is already watched",
			secrets: map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}},
			watched: []types.NamespacedName{secretA},
			want:    map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}},
		},
		{
			name:        "restores a missing label",
			secrets:     map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, false}},
			watched:     []types.NamespacedName{secretA},
			want:        map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}},
			wantPatches: 1,
		},
		{
			name:        "replaces an invalid annotation",
			secrets:     map[types.NamespacedName]watchState{secretA: {`not json`, true}},
			watched:     []types.NamespacedName{secretA},
			want:        map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}},
			wantPatches: 1,
		},
		{
			name:        "moves the watch when the watched secret changes",
			secrets:     map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}, secretB: {}},
			watched:     []types.NamespacedName{secretB},
			want:        map[types.NamespacedName]watchState{secretA: {}, secretB: {`["ns/dc1"]`, true}},
			wantPatches: 2,
		},
		{
			name:        "keeps the other watchers when removing",
			secrets:     map[types.NamespacedName]watchState{secretA: {`["ns/dc1","ns/dc2"]`, true}, secretB: {`["ns/dc2"]`, true}},
			want:        map[types.NamespacedName]watchState{secretA: {`["ns/dc2"]`, true}, secretB: {`["ns/dc2"]`, true}},
			wantPatches: 1,
		},
		{
			name:    "does not touch secrets in other namespaces",
			secrets: map[types.NamespacedName]watchState{otherNamespace: {`["ns/dc1"]`, true}},
			want:    map[types.NamespacedName]watchState{otherNamespace: {`["ns/dc1"]`, true}},
		},
		{
			name:        "skips a missing secret and watches the rest",
			secrets:     map[types.NamespacedName]watchState{secretA: {}, secretB: {`["ns/dc1"]`, true}},
			watched:     []types.NamespacedName{missing, secretA},
			want:        map[types.NamespacedName]watchState{secretA: {`["ns/dc1"]`, true}, secretB: {}},
			wantPatches: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patches := 0
			builder := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
				Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
					patches++
					return c.Patch(ctx, obj, patch, opts...)
				},
			})
			for name, state := range tt.secrets {
				builder.WithObjects(secretWithState(name, state))
			}
			k8sClient := builder.Build()

			require.NoError(t, NewDynamicSecretWatches(k8sClient).UpdateWatch(watcher, tt.watched))

			for name, state := range tt.want {
				got := &corev1.Secret{}
				require.NoError(t, k8sClient.Get(t.Context(), name, got))
				want := secretWithState(name, state)
				require.Equal(t, want.Annotations, got.Annotations, "annotations of %s", name)
				require.Equal(t, want.Labels, got.Labels, "labels of %s", name)
			}
			require.Equal(t, tt.wantPatches, patches)
		})
	}
}

func TestUpdateWatchErrors(t *testing.T) {
	watcher := types.NamespacedName{Namespace: "ns", Name: "dc1"}
	secretA := types.NamespacedName{Namespace: "ns", Name: "a"}
	secretB := types.NamespacedName{Namespace: "ns", Name: "b"}
	apiErr := errors.New("request failed")

	tests := []struct {
		name        string
		funcs       interceptor.Funcs
		wantWatched []types.NamespacedName
	}{
		{
			name: "list fails",
			funcs: interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					return apiErr
				},
			},
		},
		{
			name: "get fails",
			funcs: interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if key == secretB {
						return apiErr
					}
					return c.Get(ctx, key, obj, opts...)
				},
			},
		},
		{
			name: "patch failure does not stop the other patches",
			funcs: interceptor.Funcs{
				Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
					if obj.GetName() == secretA.Name {
						return apiErr
					}
					return c.Patch(ctx, obj, patch, opts...)
				},
			},
			wantWatched: []types.NamespacedName{secretB},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stored := fake.NewClientBuilder().
				WithObjects(secretWithState(secretA, watchState{}), secretWithState(secretB, watchState{})).
				Build()
			watches := NewDynamicSecretWatches(interceptor.NewClient(stored, tt.funcs))

			require.ErrorIs(t, watches.UpdateWatch(watcher, []types.NamespacedName{secretA, secretB}), apiErr)

			secrets := &corev1.SecretList{}
			require.NoError(t, stored.List(t.Context(), secrets, client.MatchingLabels{WatchedLabel: "true"}))
			var watched []types.NamespacedName
			for i := range secrets.Items {
				watched = append(watched, client.ObjectKeyFromObject(&secrets.Items[i]))
			}
			require.Equal(t, tt.wantWatched, watched)
		})
	}
}
