// Copyright DataStax, Inc.
// Please see the included license file for details.

package ginkgo_util

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/util/jsonpath"
)

const (
	readyCassandraWithSidecar = `{
		"metadata":{"name":"pod-z"},
		"status":{"containerStatuses":[{"name":"sidecar","ready":false},{"name":"cassandra","ready":true}]}
	}`
	unreadyCassandraWithSidecar = `{
		"metadata":{"name":"pod-b"},
		"status":{"containerStatuses":[{"name":"sidecar","ready":true},{"name":"cassandra","ready":false}]}
	}`
	readyCassandraWithoutSidecar = `{
		"metadata":{"name":"pod-a"},
		"status":{"containerStatuses":[{"name":"cassandra","ready":true}]}
	}`
	missingContainerStatuses = `{"metadata":{"name":"pod-c"},"status":{}}`
	missingCassandraStatus   = `{
		"metadata":{"name":"pod-d"},
		"status":{"containerStatuses":[{"name":"sidecar","ready":true},{"ready":true}]}
	}`
)

func TestReadinessJSONPath(t *testing.T) {
	tests := []struct {
		name   string
		format string
		input  string
		want   string
	}{
		{"ready Cassandra with unready sidecar", CassandraPodReadyJSONPath, readyCassandraWithSidecar, "true"},
		{"unready Cassandra with ready sidecar", CassandraPodReadyJSONPath, unreadyCassandraWithSidecar, "false"},
		{"Cassandra without sidecar", CassandraPodReadyJSONPath, readyCassandraWithoutSidecar, "true"},
		{"missing container statuses", CassandraPodReadyJSONPath, missingContainerStatuses, ""},
		{"missing Cassandra status", CassandraPodReadyJSONPath, missingCassandraStatus, ""},
		{
			"list with mixed readiness", CassandraPodListReadyJSONPath,
			podListJSON(readyCassandraWithSidecar, unreadyCassandraWithSidecar, missingContainerStatuses,
				readyCassandraWithoutSidecar, missingCassandraStatus),
			"true false true",
		},
		{"empty list", CassandraPodListReadyJSONPath, podListJSON(), ""},
		{
			"ready operator pod", OperatorPodReadyJSONPath,
			podListJSON(`{"status":{"conditions":[{"type":"Initialized","status":"True"},{"type":"Ready","status":"True"}]}}`),
			"True",
		},
		{
			"unready operator pod", OperatorPodReadyJSONPath,
			podListJSON(`{"status":{"conditions":[{"type":"ContainersReady","status":"True"},{"type":"Ready","status":"False"}]}}`),
			"False",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var obj map[string]any
			if err := json.Unmarshal([]byte(tt.input), &obj); err != nil {
				t.Fatal(err)
			}
			path := jsonpath.New(tt.name).AllowMissingKeys(true)
			if err := path.Parse(strings.TrimPrefix(tt.format, "jsonpath=")); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			if err := path.Execute(&output, obj); err != nil {
				t.Fatal(err)
			}
			if got := output.String(); got != tt.want {
				t.Errorf("readiness output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReadyCassandraPodNames(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			"names sorted by pod name",
			podListJSON(readyCassandraWithSidecar, unreadyCassandraWithSidecar, missingContainerStatuses,
				readyCassandraWithoutSidecar, missingCassandraStatus),
			[]string{"pod-a", "pod-z"},
		},
		{
			"no ready Cassandra containers",
			podListJSON(unreadyCassandraWithSidecar, missingContainerStatuses, missingCassandraStatus),
			nil,
		},
		{"empty list", podListJSON(), nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var pods corev1.PodList
			if err := json.Unmarshal([]byte(tt.input), &pods); err != nil {
				t.Fatal(err)
			}
			if got := readyCassandraPodNames(pods.Items); !slices.Equal(got, tt.want) {
				t.Errorf("ready Cassandra pod names = %q, want %q", got, tt.want)
			}
		})
	}
}

func podListJSON(pods ...string) string {
	return `{"items":[` + strings.Join(pods, ",") + `]}`
}
