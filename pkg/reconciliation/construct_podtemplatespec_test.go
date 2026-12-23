// Copyright DataStax, Inc.
// Please see the included license file for details.

package reconciliation

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"k8s.io/apimachinery/pkg/api/resource"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	"github.com/k8ssandra/cass-operator/pkg/images"
	"github.com/k8ssandra/cass-operator/pkg/oplabels"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

var imageRegistry images.ImageRegistry

func init() {
	imageRegistry = newTestImageRegistry()
	// imageConfigFile := filepath.Join("..", "..", "tests", "testdata", "image_config_parsing.yaml")
	// registry, err := images.NewImageRegistry(imageConfigFile)
	// if err != nil {
	// 	panic(fmt.Sprintf("failed to create image registry: %v", err))
	// }
	// imageRegistry = registry
}

func Test_calculatePodAntiAffinity(t *testing.T) {
	assert := assert.New(t)
	t.Run("check when we allow more than one server pod per node", func(t *testing.T) {
		paa := calculatePodAntiAffinity(true, nil, nil)
		if paa != nil {
			t.Errorf("calculatePodAntiAffinity() = %v, and we want nil", paa)
		}
	})

	t.Run("allow setting custom podAntiAffinity to exclude only the same datacenter", func(t *testing.T) {
		paa := calculatePodAntiAffinity(true, &corev1.PodAntiAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{
				{
					LabelSelector: &metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      api.ClusterLabel,
								Operator: metav1.LabelSelectorOpIn,
								Values:   []string{"cluster1"},
							},
							{
								Key:      api.DatacenterLabel,
								Operator: metav1.LabelSelectorOpIn,
								Values:   []string{"dc1"},
							},
						},
					},
				},
			},
		}, nil)
		if paa == nil ||
			len(paa.RequiredDuringSchedulingIgnoredDuringExecution) != 1 {
			t.Errorf("calculatePodAntiAffinity() = %v, and we want one element in RequiredDuringSchedulingIgnoredDuringExecution", paa)
		}
		assert.Equal(api.ClusterLabel, paa.RequiredDuringSchedulingIgnoredDuringExecution[0].LabelSelector.MatchExpressions[0].Key)
		assert.Equal("cluster1", paa.RequiredDuringSchedulingIgnoredDuringExecution[0].LabelSelector.MatchExpressions[0].Values[0])
	})

	t.Run("allow setting custom podAntiAffinity to run entire rack on one worker node", func(t *testing.T) {
		paa := calculatePodAntiAffinity(true, nil, &corev1.PodAntiAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{
				{
					LabelSelector: &metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      api.ClusterLabel,
								Operator: metav1.LabelSelectorOpExists,
							},
							{
								Key:      api.DatacenterLabel,
								Operator: metav1.LabelSelectorOpExists,
							},
							{
								Key:      api.RackLabel,
								Operator: metav1.LabelSelectorOpIn,
								Values:   []string{"rack1"},
							},
						},
					},
					TopologyKey: "kubernetes.io/hostname",
				},
			},
		})
		if paa == nil ||
			len(paa.RequiredDuringSchedulingIgnoredDuringExecution) != 1 {
			t.Errorf("calculatePodAntiAffinity() = %v, and we want one element in RequiredDuringSchedulingIgnoredDuringExecution", paa)
		}
		assert.Equal(api.RackLabel, paa.RequiredDuringSchedulingIgnoredDuringExecution[0].LabelSelector.MatchExpressions[2].Key)
		assert.Equal("rack1", paa.RequiredDuringSchedulingIgnoredDuringExecution[0].LabelSelector.MatchExpressions[2].Values[0])
		assert.Equal("kubernetes.io/hostname", paa.RequiredDuringSchedulingIgnoredDuringExecution[0].TopologyKey)
	})

	t.Run("check when we do not allow more than one server pod per node", func(t *testing.T) {
		paa := calculatePodAntiAffinity(false, &corev1.PodAntiAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{
				{
					LabelSelector: &metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      "my.heavy.other.application",
								Operator: metav1.LabelSelectorOpExists,
							},
						},
					},
				},
			},
		}, nil)
		if paa == nil ||
			len(paa.RequiredDuringSchedulingIgnoredDuringExecution) != 2 {
			t.Errorf("calculatePodAntiAffinity() = %v, and we want two elements in RequiredDuringSchedulingIgnoredDuringExecution", paa)
		}
	})

	t.Run("check when allowMultipleWorkers is set to false that default rules are set", func(t *testing.T) {
		paa := calculatePodAntiAffinity(false, nil, nil)
		if paa == nil ||
			len(paa.RequiredDuringSchedulingIgnoredDuringExecution) != 1 {
			t.Errorf("calculatePodAntiAffinity() = %v, and we want one element in RequiredDuringSchedulingIgnoredDuringExecution", paa)
		}
	})
}

func Test_calculateNodeAffinity(t *testing.T) {
	t.Run("check when we dont have a zone we want to use", func(t *testing.T) {
		na := calculateNodeAffinity(map[string]string{}, nil, nil)
		if na != nil {
			t.Errorf("calculateNodeAffinity() = %v, and we want nil", na)
		}
	})

	t.Run("check when we do not allow more than one dse pod per node", func(t *testing.T) {
		na := calculateNodeAffinity(map[string]string{"topology.kubernetes.io/zone": "thezone"}, nil, nil)
		if na == nil ||
			na.RequiredDuringSchedulingIgnoredDuringExecution == nil {
			t.Errorf("calculateNodeAffinity() = %v, and we want a non-nil RequiredDuringSchedulingIgnoredDuringExecution", na)
		}
	})
}

func TestCassandraDatacenter_buildInitContainer_resources_set(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			ConfigBuilderResources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					"cpu":    *resource.NewMilliQuantity(1, resource.DecimalSI),
					"memory": *resource.NewScaledQuantity(1, resource.Giga),
				},
				Requests: corev1.ResourceList{
					"cpu":    *resource.NewMilliQuantity(1, resource.DecimalSI),
					"memory": *resource.NewScaledQuantity(1, resource.Giga),
				},
			},
		},
	}

	podTemplateSpec := corev1.PodTemplateSpec{}
	err := buildInitContainers(dc, "testRack", &podTemplateSpec, imageRegistry)
	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(t, initContainers, "Unexpected init containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, initContainers, 1, "Unexpected number of init containers returned")
	if !reflect.DeepEqual(dc.Spec.ConfigBuilderResources, initContainers[0].Resources) {
		t.Errorf("system-config-init container resources not correctly set")
		t.Errorf("got: %v", initContainers[0])
	}
}

func TestCassandraDatacenter_buildInitContainer_resources_set_when_not_specified(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
		},
	}

	podTemplateSpec := corev1.PodTemplateSpec{}
	err := buildInitContainers(dc, "testRack", &podTemplateSpec, imageRegistry)
	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(t, initContainers, "Unexpected init containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, initContainers, 1, "Unexpected number of init containers returned")
	if !reflect.DeepEqual(initContainers[0].Resources, DefaultsConfigInitContainer) {
		t.Error("Unexpected default resources allocated for the init container.")
	}
}

func TestCassandraDatacenter_buildInitContainer_with_overrides(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{
				{
					Name: ServerConfigContainerName,
					Env: []corev1.EnvVar{
						{
							Name:  "k1",
							Value: "v1",
						},
					},
				},
			},
		},
	}

	err := buildInitContainers(dc, "testRack", podTemplateSpec, imageRegistry)
	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(t, initContainers, "Unexpected init containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, initContainers, 1, "Unexpected number of init containers returned")
	if !reflect.DeepEqual(initContainers[0].Resources, DefaultsConfigInitContainer) {
		t.Error("Unexpected default resources allocated for the init container.")
	}

	assert.Contains(t, initContainers[0].Env, corev1.EnvVar{Name: "k1", Value: "v1"},
		fmt.Sprintf("Unexpected env vars allocated for the init container: %v", initContainers[0].Env))

	assert.Contains(t, initContainers[0].Env, corev1.EnvVar{Name: "USE_HOST_IP_FOR_BROADCAST", Value: "false"},
		fmt.Sprintf("Unexpected env vars allocated for the init container: %v", initContainers[0].Env))
}

func TestCassandraDatacenter_buildContainers_systemlogger_resources_set(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			SystemLoggerResources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					"cpu":    *resource.NewMilliQuantity(1, resource.DecimalSI),
					"memory": *resource.NewScaledQuantity(1, resource.Giga),
				},
				Requests: corev1.ResourceList{
					"cpu":    *resource.NewMilliQuantity(1, resource.DecimalSI),
					"memory": *resource.NewScaledQuantity(1, resource.Giga),
				},
			},
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{}
	err := buildContainers(dc, podTemplateSpec, imageRegistry)
	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(t, containers, "Unexpected containers containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, containers, 2, "Unexpected number of containers containers returned")
	assert.Equal(t, containers[1].Resources, dc.Spec.SystemLoggerResources,
		"server-system-logger container resources are unexpected")
}

func TestCassandraDatacenter_buildContainers_systemlogger_resources_set_when_not_specified(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{}
	err := buildContainers(dc, podTemplateSpec, imageRegistry)
	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(t, containers, "Unexpected containers containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, containers, 2, "Unexpected number of containers containers returned")
	if !reflect.DeepEqual(containers[1].Resources, DefaultsLoggerContainer) {
		t.Error("server-system-logger container resources are not set to default values.")
	}
}

func TestCassandraDatacenter_buildContainers_use_cassandra_settings(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
		},
	}

	cassContainer := corev1.Container{
		Name: "cassandra",
		Env: []corev1.EnvVar{
			{
				Name:  "k1",
				Value: "v1",
			},
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{}
	podTemplateSpec.Spec.Containers = append(podTemplateSpec.Spec.Containers, cassContainer)

	err := buildContainers(dc, podTemplateSpec, imageRegistry)
	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(t, containers, "Unexpected containers containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, containers, 2, "Unexpected number of containers containers returned")

	if !reflect.DeepEqual(containers[0].Env[0].Name, "k1") {
		t.Errorf("Unexpected env vars allocated for the cassandra container: %v", containers[0].Env)
	}
}

func TestServerConfigInitContainerEnvVars(t *testing.T) {
	rack := "rack1"
	podIPEnvVar := corev1.EnvVar{Name: "POD_IP", ValueFrom: selectorFromFieldPath("status.podIP")}
	podNameEnvVar := corev1.EnvVar{Name: "POD_NAME", ValueFrom: selectorFromFieldPath("metadata.name")}
	hostIPEnvVar := corev1.EnvVar{Name: "HOST_IP", ValueFrom: selectorFromFieldPath("status.hostIP")}

	tests := []struct {
		name         string
		annotations  map[string]string
		config       []byte
		configSecret string
		want         []corev1.EnvVar
	}{
		{
			name:   "use config",
			config: []byte(`{"cassandra-yaml":{"read_request_timeout_in_ms":10000}}`),
			want: []corev1.EnvVar{
				podIPEnvVar,
				hostIPEnvVar,
				{
					Name:  "USE_HOST_IP_FOR_BROADCAST",
					Value: "false",
				},
				{
					Name:  "RACK_NAME",
					Value: rack,
				},
				{
					Name:  "PRODUCT_VERSION",
					Value: "3.11.10",
				},
				{
					Name:  "PRODUCT_NAME",
					Value: "cassandra",
				},
				podNameEnvVar,
			},
		},
		{
			name: "use config secret",
			annotations: map[string]string{
				api.ConfigHashAnnotation: "123456789",
			},
			configSecret: "secret-config",
			want: []corev1.EnvVar{
				podIPEnvVar,
				hostIPEnvVar,
				{
					Name:  "USE_HOST_IP_FOR_BROADCAST",
					Value: "false",
				},
				{
					Name:  "RACK_NAME",
					Value: rack,
				},
				{
					Name:  "PRODUCT_VERSION",
					Value: "3.11.10",
				},
				{
					Name:  "PRODUCT_NAME",
					Value: "cassandra",
				},
				podNameEnvVar,
			},
		},
	}
	for _, tt := range tests {
		templateSpec := &corev1.PodTemplateSpec{}
		dc := &api.CassandraDatacenter{
			Namespace:   "test",
			Name:        "test",
			Annotations: tt.annotations,
			Spec: api.CassandraDatacenterSpec{
				ClusterName:   "test",
				ServerType:    "cassandra",
				ServerVersion: "3.11.10",
				Config:        tt.config,
				ConfigSecret:  tt.configSecret,
			},
		}

		configEnVars, err := getConfigDataEnVars(dc)
		assert.NoError(t, err, "failed to get config env vars")

		tt.want = append(tt.want, configEnVars...)

		if err := buildInitContainers(dc, rack, templateSpec, imageRegistry); err == nil {
			assert.Equal(t, 1, len(templateSpec.Spec.InitContainers), fmt.Sprintf("%s: expected to find 1 init container", tt.name))

			initContainer := templateSpec.Spec.InitContainers[0]
			assert.Equal(t, ServerConfigContainerName, initContainer.Name, fmt.Sprintf("%s: expected to find %s init container", tt.name, ServerConfigContainerName))

			assert.True(t, envVarsMatch(tt.want, initContainer.Env), fmt.Sprintf("%s: wanted %+v, got %+v", tt.name, tt.want, initContainer.Env))
		} else {
			t.Errorf("%s: failed to build init containers: %s", tt.name, err)
		}
	}
}

func TestCassandraContainerEnvVars(t *testing.T) {
	assert := assert.New(t)
	podNameEnvVar := corev1.EnvVar{Name: "POD_NAME", ValueFrom: selectorFromFieldPath("metadata.name")}
	nodeNameEnvVar := corev1.EnvVar{Name: "NODE_NAME", ValueFrom: selectorFromFieldPath("spec.nodeName")}
	useMgmtApiEnvVar := corev1.EnvVar{Name: "USE_MGMT_API", Value: "true"}
	explicitStartEnvVar := corev1.EnvVar{Name: "MGMT_API_EXPLICIT_START", Value: "true"}
	noKeepAliveEnvVar := corev1.EnvVar{Name: "MGMT_API_NO_KEEP_ALIVE", Value: "true"}
	listenPortEnvVar := corev1.EnvVar{Name: "MGMT_API_LISTEN_TCP_PORT", Value: "8080"}

	templateSpec := &corev1.PodTemplateSpec{}
	dc := &api.CassandraDatacenter{
		Namespace: "test",
		Name:      "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "4.0.7",
		},
	}

	err := buildContainers(dc, templateSpec, imageRegistry)
	require.NoError(t, err)
	assert.Equal(2, len(templateSpec.Spec.Containers), "expected to find 2 containers, cassandra and server-system-logger")

	cassContainer := findContainer(templateSpec.Spec.Containers, CassandraContainerName)
	assert.Equal(CassandraContainerName, cassContainer.Name)

	assert.True(envVarsContains(cassContainer.Env, podNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, useMgmtApiEnvVar))
	assert.True(envVarsContains(cassContainer.Env, explicitStartEnvVar))
	assert.True(envVarsContains(cassContainer.Env, noKeepAliveEnvVar))
	assert.True(envVarsContains(cassContainer.Env, listenPortEnvVar))
}

func TestCustomMgmtApiPortConfiguration(t *testing.T) {
	const mgmtApiPort int32 = 8081
	dc := &api.CassandraDatacenter{
		Namespace: "test", Name: "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "4.0.7",
			ManagementApiAuth: api.ManagementApiAuthConfig{
				Manual: &api.ManagementApiAuthManualConfig{},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: CassandraContainerName,
							Ports: []corev1.ContainerPort{
								{Name: "mgmt-api-http", ContainerPort: mgmtApiPort},
							},
						},
					},
				},
			},
		},
	}
	templateSpec := dc.Spec.PodTemplateSpec.DeepCopy()

	require.NoError(t, buildContainers(dc, templateSpec, imageRegistry))
	cassContainer := findContainer(templateSpec.Spec.Containers, CassandraContainerName)
	require.NotNil(t, cassContainer)

	assert.True(t, envVarsContains(cassContainer.Env, corev1.EnvVar{
		Name:  "MGMT_API_LISTEN_TCP_PORT",
		Value: "8081",
	}))
	require.NotNil(t, cassContainer.LivenessProbe)
	require.NotNil(t, cassContainer.LivenessProbe.HTTPGet)
	assert.Equal(t, mgmtApiPort, cassContainer.LivenessProbe.HTTPGet.Port.IntVal)
	require.NotNil(t, cassContainer.ReadinessProbe)
	require.NotNil(t, cassContainer.ReadinessProbe.HTTPGet)
	assert.Equal(t, mgmtApiPort, cassContainer.ReadinessProbe.HTTPGet.Port.IntVal)
	require.NotNil(t, cassContainer.Lifecycle)
	require.NotNil(t, cassContainer.Lifecycle.PreStop)
	require.NotNil(t, cassContainer.Lifecycle.PreStop.Exec)
	assert.Contains(t, cassContainer.Lifecycle.PreStop.Exec.Command,
		"https://localhost:8081/api/v0/ops/node/drain")
}

func TestHCDContainerEnvVars(t *testing.T) {
	assert := assert.New(t)
	podNameEnvVar := corev1.EnvVar{Name: "POD_NAME", ValueFrom: selectorFromFieldPath("metadata.name")}
	nodeNameEnvVar := corev1.EnvVar{Name: "NODE_NAME", ValueFrom: selectorFromFieldPath("spec.nodeName")}
	useMgmtApiEnvVar := corev1.EnvVar{Name: "USE_MGMT_API", Value: "true"}
	explicitStartEnvVar := corev1.EnvVar{Name: "MGMT_API_EXPLICIT_START", Value: "true"}
	hcdAutoConf := corev1.EnvVar{Name: "HCD_AUTO_CONF_OFF", Value: "all"}
	noKeepAliveEnvVar := corev1.EnvVar{Name: "MGMT_API_NO_KEEP_ALIVE", Value: "true"}

	templateSpec := &corev1.PodTemplateSpec{}
	dc := &api.CassandraDatacenter{
		Namespace: "test",
		Name:      "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "hcd",
			ServerVersion: "1.0.0",
		},
	}

	err := buildContainers(dc, templateSpec, imageRegistry)
	require.NoError(t, err)
	assert.Equal(2, len(templateSpec.Spec.Containers), "expected to find 2 containers, cassandra and server-system-logger")

	cassContainer := findContainer(templateSpec.Spec.Containers, CassandraContainerName)
	assert.Equal(CassandraContainerName, cassContainer.Name)

	assert.True(envVarsContains(cassContainer.Env, podNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, useMgmtApiEnvVar))
	assert.True(envVarsContains(cassContainer.Env, explicitStartEnvVar))
	assert.True(envVarsContains(cassContainer.Env, noKeepAliveEnvVar))
	assert.True(envVarsContains(cassContainer.Env, hcdAutoConf))
}

func TestDSEContainerEnvVars(t *testing.T) {
	assert := assert.New(t)
	podNameEnvVar := corev1.EnvVar{Name: "POD_NAME", ValueFrom: selectorFromFieldPath("metadata.name")}
	nodeNameEnvVar := corev1.EnvVar{Name: "NODE_NAME", ValueFrom: selectorFromFieldPath("spec.nodeName")}
	useMgmtApiEnvVar := corev1.EnvVar{Name: "USE_MGMT_API", Value: "true"}
	explicitStartEnvVar := corev1.EnvVar{Name: "MGMT_API_EXPLICIT_START", Value: "true"}
	noKeepAliveEnvVar := corev1.EnvVar{Name: "MGMT_API_NO_KEEP_ALIVE", Value: "true"}
	dseExplicitStartEnvVar := corev1.EnvVar{Name: "DSE_MGMT_EXPLICIT_START", Value: "true"}
	dseAutoConf := corev1.EnvVar{Name: "DSE_AUTO_CONF_OFF", Value: "all"}

	templateSpec := &corev1.PodTemplateSpec{}
	dc := &api.CassandraDatacenter{
		Namespace: "test",
		Name:      "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "dse",
			ServerVersion: "6.8.49",
		},
	}

	err := buildContainers(dc, templateSpec, imageRegistry)
	require.NoError(t, err)
	assert.Equal(2, len(templateSpec.Spec.Containers), "expected to find 2 containers, cassandra and server-system-logger")

	cassContainer := findContainer(templateSpec.Spec.Containers, CassandraContainerName)
	assert.Equal(CassandraContainerName, cassContainer.Name)

	assert.True(envVarsContains(cassContainer.Env, podNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(cassContainer.Env, useMgmtApiEnvVar))
	assert.True(envVarsContains(cassContainer.Env, explicitStartEnvVar))
	assert.True(envVarsContains(cassContainer.Env, noKeepAliveEnvVar))
	assert.True(envVarsContains(cassContainer.Env, dseAutoConf))
	assert.True(envVarsContains(cassContainer.Env, dseExplicitStartEnvVar))
}

func TestLoggerContainerEnvVars(t *testing.T) {
	assert := assert.New(t)

	podNameEnvVar := corev1.EnvVar{Name: "POD_NAME", ValueFrom: selectorFromFieldPath("metadata.name")}
	nodeNameEnvVar := corev1.EnvVar{Name: "NODE_NAME", ValueFrom: selectorFromFieldPath("spec.nodeName")}
	rackNameEnvVar := corev1.EnvVar{Name: "RACK_NAME", ValueFrom: selectorFromFieldPath("metadata.labels['cassandra.datastax.com/rack']")}
	namespaceEnvVar := corev1.EnvVar{Name: "NAMESPACE", ValueFrom: selectorFromFieldPath("metadata.namespace")}

	templateSpec := &corev1.PodTemplateSpec{}
	dc := &api.CassandraDatacenter{
		Namespace: "test",
		Name:      "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "4.0.7",
		},
	}

	err := buildContainers(dc, templateSpec, imageRegistry)
	require.NoError(t, err)
	assert.Equal(2, len(templateSpec.Spec.Containers), "expected to find 2 containers, cassandra and server-system-logger")

	loggerContainer := findContainer(templateSpec.Spec.Containers, SystemLoggerContainerName)
	assert.Equal(SystemLoggerContainerName, loggerContainer.Name)

	assert.Equal(6, len(loggerContainer.Env))

	assert.True(envVarsContains(loggerContainer.Env, podNameEnvVar))
	assert.True(envVarsContains(loggerContainer.Env, nodeNameEnvVar))
	assert.True(envVarsContains(loggerContainer.Env, rackNameEnvVar))
	assert.True(envVarsContains(loggerContainer.Env, namespaceEnvVar))
	assert.True(envVarsContains(loggerContainer.Env, corev1.EnvVar{Name: "CLUSTER_NAME", Value: dc.Spec.ClusterName}))
	assert.True(envVarsContains(loggerContainer.Env, corev1.EnvVar{Name: "DATACENTER_NAME", Value: dc.DatacenterName()}))
}

func TestLoggerContainerKeepsUserEnvVars(t *testing.T) {
	assert := assert.New(t)

	opensslConf := corev1.EnvVar{Name: "OPENSSL_CONF", Value: "/etc/system-logger/openssl-tls13.cnf"}
	clusterName := corev1.EnvVar{Name: "CLUSTER_NAME", Value: "user-cluster"}

	dc := &api.CassandraDatacenter{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "test",
		},
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "4.0.7",
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: SystemLoggerContainerName,
							Env:  []corev1.EnvVar{opensslConf, clusterName},
						},
					},
				},
			},
			Racks: []api.Rack{{Name: "r1"}},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	require.NoError(t, err)

	loggerContainer := findContainer(podTemplateSpec.Spec.Containers, SystemLoggerContainerName)
	require.NotNil(t, loggerContainer)

	assert.Len(loggerContainer.Env, 7)
	assert.True(envVarsContains(loggerContainer.Env, opensslConf))
	assert.True(envVarsContains(loggerContainer.Env, clusterName), "a user env var overrides the operator default of the same name")
	assert.False(envVarsContains(loggerContainer.Env, corev1.EnvVar{Name: "CLUSTER_NAME", Value: dc.Spec.ClusterName}))
	assert.True(envVarsContains(loggerContainer.Env, corev1.EnvVar{Name: "DATACENTER_NAME", Value: dc.DatacenterName()}))
	assert.True(envVarsContains(loggerContainer.Env, corev1.EnvVar{Name: "POD_NAME", ValueFrom: selectorFromFieldPath("metadata.name")}))
}

func TestCassandraDatacenter_buildContainers_override_other_containers(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: SystemLoggerContainerName,
					VolumeMounts: []corev1.VolumeMount{
						{
							Name:      "extra",
							MountPath: "/extra",
						},
					},
				},
			},
		},
	}

	err := buildContainers(dc, podTemplateSpec, imageRegistry)
	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(t, containers, "Unexpected containers containers received")
	assert.Nil(t, err, "Unexpected error encountered")

	assert.Len(t, containers, 2, "Unexpected number of containers containers returned")

	if !reflect.DeepEqual(containers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "extra",
				MountPath: "/extra",
			},
			{
				Name:      "server-logs",
				MountPath: "/var/log/cassandra",
			},
			{
				Name:      "vector-lib",
				MountPath: "/var/lib/vector",
			},
		}) {
		t.Errorf("Unexpected volume mounts for the logger container: %v", containers[0].VolumeMounts)
	}
}

func TestCassandraDatacenter_buildPodTemplateSpec_containers_merge(t *testing.T) {
	testContainer := corev1.Container{}
	testContainer.Name = "test-container"
	testContainer.Image = "test-image"
	testContainer.Env = []corev1.EnvVar{
		{Name: "TEST_VAL", Value: "TEST"},
	}

	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{testContainer},
				},
			},
		},
	}
	got, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")
	assert.Equal(t, 3, len(got.Spec.Containers))
	if !reflect.DeepEqual(testContainer, got.Spec.Containers[0]) {
		t.Errorf("third container = %v, want %v", got, testContainer)
	}
}

func TestCassandraDatacenter_buildPodTemplateSpec_initcontainers_merge(t *testing.T) {
	testContainer := corev1.Container{}
	testContainer.Name = "test-container-init"
	testContainer.Image = "test-image-init"
	testContainer.Env = []corev1.EnvVar{
		{Name: "TEST_VAL", Value: "TEST"},
	}
	testContainer.SecurityContext = &corev1.SecurityContext{}

	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{testContainer},
				},
			},
			ConfigBuilderResources: testContainer.Resources,
		},
	}
	got, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")
	assert.Equal(t, 2, len(got.Spec.InitContainers))
	if !reflect.DeepEqual(testContainer, got.Spec.InitContainers[0]) {
		t.Errorf("second init container = %+v\n, want %+v", got.Spec.InitContainers[0], testContainer)
	}
}

func TestCassandraDatacenter_buildPodTemplateSpec_add_initContainer_after_config_initContainer(t *testing.T) {
	// When adding an initContainer with podTemplate spec it will run before
	// the server config initContainer by default. This test demonstrates and
	// verifies how to specify the initContainer to run after the server config
	// initContainer.

	initContainer := corev1.Container{
		Name:  "test-container",
		Image: "test-image",
	}

	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name: ServerConfigContainerName,
						},
						initContainer,
					},
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers
	assert.Equal(t, 2, len(initContainers))
	assert.Equal(t, initContainers[0].Name, ServerConfigContainerName)
	assert.Equal(t, initContainers[1].Name, initContainer.Name)
}

func TestCassandraDatacenter_buildPodTemplateSpec_add_initContainer_with_volumes(t *testing.T) {
	// This test adds an initContainer, a new volume, a volume mount for the
	// new volume, and mounts for existing volumes. Not only does the test
	// verify that the initContainer has the correct volumes, but it also
	// verifies that the "built-in" containers have the correct mounts.

	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name:  "test",
							Image: "test",
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "server-data",
									MountPath: "/var/lib/cassandra",
								},
								{
									Name:      "server-config",
									MountPath: "/config",
								},
								{
									Name:      "test-data",
									MountPath: "/test",
								},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name:     "test-data",
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						},
					},
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], true, imageRegistry)

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers

	assert.Equal(t, 2, len(initContainers))
	assert.Equal(t, "test", initContainers[0].Name)
	assert.Equal(t, 3, len(initContainers[0].VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumeMountsContains(initContainers[0].VolumeMounts, volumeMountNameMatcher(PvcName)))
	assert.True(t, volumeMountsContains(initContainers[0].VolumeMounts, volumeMountNameMatcher("test-data")))
	assert.True(t, volumeMountsContains(initContainers[0].VolumeMounts, volumeMountNameMatcher("server-config")))

	assert.Equal(t, ServerConfigContainerName, initContainers[1].Name)
	assert.Equal(t, 1, len(initContainers[1].VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumeMountsContains(initContainers[1].VolumeMounts, volumeMountNameMatcher("server-config")))

	volumes := podTemplateSpec.Spec.Volumes
	assert.Equal(t, 6, len(volumes))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumesContains(volumes, volumeNameMatcher("server-config")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("test-data")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("server-logs")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("encryption-cred-storage")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("tmp")))

	containers := podTemplateSpec.Spec.Containers
	assert.Equal(t, 2, len(containers))

	cassandraContainer := findContainer(containers, CassandraContainerName)
	assert.NotNil(t, cassandraContainer)

	cassandraVolumeMounts := cassandraContainer.VolumeMounts
	assert.Equal(t, 5, len(cassandraVolumeMounts))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-config")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-logs")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("encryption-cred-storage")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-data")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("tmp")))

	loggerContainer := findContainer(containers, SystemLoggerContainerName)
	assert.NotNil(t, loggerContainer)

	loggerVolumeMounts := loggerContainer.VolumeMounts
	assert.Equal(t, 2, len(loggerVolumeMounts))
	assert.True(t, volumeMountsContains(loggerVolumeMounts, volumeMountNameMatcher("server-logs")))
	assert.True(t, volumeMountsContains(loggerVolumeMounts, volumeMountNameMatcher("vector-lib")))
}

func TestCassandraDatacenter_buildPodTemplateSpec_add_container_with_volumes(t *testing.T) {
	// This test adds a container, a new volume, a volume mount for the
	// new volume, and mounts for existing volumes. Not only does the test
	// verify that the container has the correct volumes, but it also verifies
	// that the "built-in" containers have the correct mounts. Note that a
	// volume mount for the new volume is also added to the cassandra container.

	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "test",
							Image: "test",
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "server-data",
									MountPath: "/var/lib/cassandra",
								},
								{
									Name:      "server-config",
									MountPath: "/config",
								},
								{
									Name:      "test-data",
									MountPath: "/test",
								},
							},
						},
						{
							Name: "cassandra",
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "test-data",
									MountPath: "/test",
								},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name:     "test-data",
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						},
					},
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], true, imageRegistry)

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers

	assert.Equal(t, 1, len(initContainers))
	assert.Equal(t, ServerConfigContainerName, initContainers[0].Name)

	serverConfigInitContainer := initContainers[0]
	assert.Equal(t, 1, len(serverConfigInitContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config")))

	volumes := podTemplateSpec.Spec.Volumes
	assert.Equal(t, 6, len(volumes))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumesContains(volumes, volumeNameMatcher("server-config")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("test-data")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("server-logs")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("encryption-cred-storage")))
	assert.True(t, volumesContains(volumes, volumeNameMatcher("tmp")))

	containers := podTemplateSpec.Spec.Containers
	assert.Equal(t, 3, len(containers))

	testContainer := findContainer(containers, "test")
	assert.NotNil(t, testContainer)

	assert.Equal(t, 3, len(testContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumeMountsContains(testContainer.VolumeMounts, volumeMountNameMatcher(PvcName)))
	assert.True(t, volumeMountsContains(testContainer.VolumeMounts, volumeMountNameMatcher("test-data")))
	assert.True(t, volumeMountsContains(testContainer.VolumeMounts, volumeMountNameMatcher("server-config")))

	cassandraContainer := findContainer(containers, CassandraContainerName)
	assert.NotNil(t, cassandraContainer)

	cassandraVolumeMounts := cassandraContainer.VolumeMounts
	assert.Equal(t, 6, len(cassandraVolumeMounts))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-config")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-logs")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("encryption-cred-storage")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-data")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("test-data")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("tmp")))

	loggerContainer := findContainer(containers, SystemLoggerContainerName)
	assert.NotNil(t, loggerContainer)

	loggerVolumeMounts := loggerContainer.VolumeMounts
	assert.Equal(t, 2, len(loggerVolumeMounts))
	assert.True(t, volumeMountsContains(loggerVolumeMounts, volumeMountNameMatcher("server-logs")))
	assert.True(t, volumeMountsContains(loggerVolumeMounts, volumeMountNameMatcher("vector-lib")))

	// Test the non-Legacy mode also (for new datacenters)
	testZoneRack := dc.Spec.Racks[0]
	testZoneRack.NodeAffinityLabels = map[string]string{zoneLabel: "testzone"}
	dc.Spec.Racks[0] = testZoneRack
	podTemplateSpec, err = buildPodTemplateSpec(dc, testZoneRack, false, imageRegistry)
	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")

	volumes = podTemplateSpec.Spec.Volumes
	assert.Equal(t, 5, len(volumes))
	assert.False(t, volumesContains(volumes, volumeNameMatcher("encryption-cred-storage")))

	containers = podTemplateSpec.Spec.Containers
	assert.Equal(t, 3, len(containers))

	cassandraContainer = findContainer(containers, CassandraContainerName)
	assert.NotNil(t, cassandraContainer)

	cassandraVolumeMounts = cassandraContainer.VolumeMounts
	assert.Equal(t, 5, len(cassandraVolumeMounts))
	assert.False(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("encryption-cred-storage")))
}

type VolumeMountMatcher func(volumeMount corev1.VolumeMount) bool

type VolumeMatcher func(volume corev1.Volume) bool

func volumeNameMatcher(name string) VolumeMatcher {
	return func(volume corev1.Volume) bool {
		return volume.Name == name
	}
}

func volumeMountNameMatcher(name string) VolumeMountMatcher {
	return func(volumeMount corev1.VolumeMount) bool {
		return volumeMount.Name == name
	}
}

func volumeMountsContains(volumeMounts []corev1.VolumeMount, matcher VolumeMountMatcher) bool {
	return slices.ContainsFunc(volumeMounts, matcher)
}

func volumesContains(volumes []corev1.Volume, matcher VolumeMatcher) bool {
	return slices.ContainsFunc(volumes, matcher)
}

func envVarsMatch(expected, actual []corev1.EnvVar) bool {
	if len(expected) != len(actual) {
		return false
	}

	for _, v := range expected {
		if !envVarsContains(actual, v) {
			return false
		}
	}

	return true
}

func envVarsContains(envVars []corev1.EnvVar, envVar corev1.EnvVar) bool {
	for _, v := range envVars {
		if v.Name == envVar.Name {
			return reflect.DeepEqual(envVar, v)
		}
	}
	return false
}

func findContainer(containers []corev1.Container, name string) *corev1.Container {
	for _, container := range containers {
		if container.Name == name {
			return &container
		}
	}
	return nil
}

func TestCassandraDatacenter_buildPodTemplateSpec_labels_merge(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{},
		},
	}
	dc.Spec.PodTemplateSpec.Labels = map[string]string{"abc": "123"}

	spec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	got := spec.Labels

	expected := dc.GetRackLabels("testrack")
	oplabels.AddOperatorLabels(expected, dc)
	expected[api.CassNodeState] = stateReadyToStart
	expected["app.kubernetes.io/managed-by"] = oplabels.ManagedByLabelValue
	expected["abc"] = "123"

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")
	if !reflect.DeepEqual(expected, got) {
		t.Errorf("labels = %v, want %v", got, expected)
	}
}

func TestCassandraDatacenter_buildContainers_additional_labels(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{},
			AdditionalLabels: map[string]string{
				"Add": "Label",
			},
			AdditionalAnnotations: map[string]string{
				"Add": "Annotation",
			},
		},
	}
	dc.Spec.PodTemplateSpec.Labels = map[string]string{"abc": "123"}

	spec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	gotLabels := spec.Labels

	expectedLabels := dc.GetRackLabels("testrack")
	oplabels.AddOperatorLabels(expectedLabels, dc)
	expectedLabels[api.CassNodeState] = stateReadyToStart
	expectedLabels["app.kubernetes.io/managed-by"] = oplabels.ManagedByLabelValue
	expectedLabels["abc"] = "123"
	expectedLabels["Add"] = "Label"

	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")
	if !reflect.DeepEqual(expectedLabels, gotLabels) {
		t.Errorf("labels = %v, want %v", gotLabels, expectedLabels)
	}

	gotAnns := spec.Annotations
	expectedAnnotations := map[string]string{"Add": "Annotation"}
	if !reflect.DeepEqual(expectedAnnotations, gotAnns) {
		t.Errorf("labels = %v, want %v", gotAnns, expectedAnnotations)
	}
}

func TestCassandraDatacenter_buildPodTemplateSpec_overrideSecurityContext(t *testing.T) {
	uid := int64(1111)
	gid := int64(2222)

	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "rack1",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser:  &uid,
						RunAsGroup: &gid,
					},
				},
			},
		},
	}

	spec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)

	assert.NoError(t, err, "should not have gotten an error when building podTemplateSpec")
	assert.NotNil(t, spec)

	expected := &corev1.PodSecurityContext{
		RunAsUser:  &uid,
		RunAsGroup: &gid,
	}

	actual := spec.Spec.SecurityContext

	assert.True(t, reflect.DeepEqual(expected, actual), "SecurityContext does not match expected value")
}

func TestCassandraDatacenter_buildPodTemplateSpec_do_not_propagate_volumes(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "3.11.7",
			Racks: []api.Rack{
				{
					Name: "testrack",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name: ServerConfigContainerName,
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "extra",
									MountPath: "/extra",
								},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name:     "extra",
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						},
					},
				},
			},
		},
	}

	spec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], true, imageRegistry)
	assert.NoError(t, err, "should not have gotten error when building podTemplateSpec")

	initContainers := spec.Spec.InitContainers

	assert.Equal(t, 1, len(initContainers))
	assert.Equal(t, ServerConfigContainerName, initContainers[0].Name)

	serverConfigInitContainer := initContainers[0]
	assert.Equal(t, 2, len(serverConfigInitContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(t, volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config")))
	assert.True(t, volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("extra")))

	containers := spec.Spec.Containers
	cassandraContainer := findContainer(containers, CassandraContainerName)
	assert.NotNil(t, cassandraContainer)

	cassandraVolumeMounts := cassandraContainer.VolumeMounts
	assert.Equal(t, 5, len(cassandraVolumeMounts))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-config")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-logs")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("encryption-cred-storage")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("server-data")))
	assert.True(t, volumeMountsContains(cassandraVolumeMounts, volumeMountNameMatcher("tmp")))

	systemLoggerContainer := findContainer(containers, SystemLoggerContainerName)
	assert.NotNil(t, systemLoggerContainer)

	systemLoggerVolumeMounts := systemLoggerContainer.VolumeMounts
	assert.Equal(t, 2, len(systemLoggerVolumeMounts))
	assert.True(t, volumeMountsContains(systemLoggerVolumeMounts, volumeMountNameMatcher("server-logs")))
	assert.True(t, volumeMountsContains(systemLoggerVolumeMounts, volumeMountNameMatcher("vector-lib")))
}

func TestCassandraDatacenter_buildPodTemplateSpec_clientImage(t *testing.T) {
	assert := assert.New(t)

	dc40 := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "4.0.8",
			Racks: []api.Rack{
				{
					Name: "default",
				},
			},
			ReadOnlyRootFilesystem: new(false),
		},
	}

	dc41 := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "4.1.2",
			Racks: []api.Rack{
				{
					Name: "default",
				},
			},
			ReadOnlyRootFilesystem: new(false),
		},
	}

	// 4.0 should not have the client image or new config builder, 4.1 should

	spec40, err := buildPodTemplateSpec(dc40, dc40.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "should not have gotten error when building podTemplateSpec")

	initContainers := spec40.Spec.InitContainers

	assert.Equal(1, len(initContainers))
	assert.Equal(ServerConfigContainerName, initContainers[0].Name)

	volumes := spec40.Spec.Volumes
	assert.Equal(4, len(volumes))
	// We use a contains check here because the ordering is not important
	assert.True(volumesContains(volumes, volumeNameMatcher("server-config")))
	assert.True(volumesContains(volumes, volumeNameMatcher("server-logs")))
	assert.True(volumesContains(volumes, volumeNameMatcher("vector-lib")))
	assert.True(volumesContains(volumes, volumeNameMatcher("tmp")))

	spec41, err := buildPodTemplateSpec(dc41, dc41.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "should not have gotten error when building podTemplateSpec")

	initContainers = spec41.Spec.InitContainers

	assert.Equal(2, len(initContainers))

	serverBaseConfigInitContainer := initContainers[0]
	assert.Equal(ServerBaseConfigContainerName, serverBaseConfigInitContainer.Name)
	assert.Equal(1, len(serverBaseConfigInitContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(volumeMountsContains(serverBaseConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config-base")))

	serverConfigInitContainer := initContainers[1]
	assert.Equal(ServerConfigContainerName, serverConfigInitContainer.Name)
	assert.Equal(2, len(serverConfigInitContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config")))
	assert.True(volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config-base")))

	volumes = spec41.Spec.Volumes
	assert.Equal(5, len(volumes))
	// We use a contains check here because the ordering is not important
	assert.True(volumesContains(volumes, volumeNameMatcher("server-config")))
	assert.True(volumesContains(volumes, volumeNameMatcher("server-logs")))
	assert.True(volumesContains(volumes, volumeNameMatcher("server-config-base")))
	assert.True(volumesContains(volumes, volumeNameMatcher("vector-lib")))
	assert.True(volumesContains(volumes, volumeNameMatcher("tmp")))
}

func TestCassandraDatacenter_buildPodTemplateSpec_clientImage_withContainerOverrides(t *testing.T) {
	assert := assert.New(t)

	// Example from k8ssandra-operator when medusa is used
	dc41 := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "4.1.2",
			Racks: []api.Rack{
				{
					Name: "default",
				},
			},
			ReadOnlyRootFilesystem: new(false),
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name:      ServerConfigContainerName,
							Resources: corev1.ResourceRequirements{},
						},
					},
				},
			},
		},
	}

	spec41, err := buildPodTemplateSpec(dc41, dc41.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "should not have gotten error when building podTemplateSpec")

	initContainers := spec41.Spec.InitContainers

	assert.Equal(2, len(initContainers))

	serverBaseConfigInitContainer := initContainers[0]
	assert.Equal(ServerBaseConfigContainerName, serverBaseConfigInitContainer.Name)
	assert.Equal(1, len(serverBaseConfigInitContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(volumeMountsContains(serverBaseConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config-base")))

	serverConfigInitContainer := initContainers[1]
	assert.Equal(ServerConfigContainerName, serverConfigInitContainer.Name)
	assert.Equal(2, len(serverConfigInitContainer.VolumeMounts))
	// We use a contains check here because the ordering is not important
	assert.True(volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config")))
	assert.True(volumeMountsContains(serverConfigInitContainer.VolumeMounts, volumeMountNameMatcher("server-config-base")))

	volumes := spec41.Spec.Volumes
	assert.Equal(5, len(volumes))
	// We use a contains check here because the ordering is not important
	assert.True(volumesContains(volumes, volumeNameMatcher("server-config")))
	assert.True(volumesContains(volumes, volumeNameMatcher("server-logs")))
	assert.True(volumesContains(volumes, volumeNameMatcher("server-config-base")))
	assert.True(volumesContains(volumes, volumeNameMatcher("vector-lib")))
	assert.True(volumesContains(volumes, volumeNameMatcher("tmp")))

	// Give extra containers and swap the orders

	dc41 = &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "4.1.2",
			Racks: []api.Rack{
				{
					Name: "default",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name: "my-own-init-container",
						},
						{
							Name:      ServerBaseConfigContainerName,
							Resources: corev1.ResourceRequirements{},
						},
					},
				},
			},
		},
	}

	spec41, err = buildPodTemplateSpec(dc41, dc41.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "should not have gotten error when building podTemplateSpec")
	initContainers = spec41.Spec.InitContainers
	assert.Equal(3, len(initContainers))

	assert.Equal(ServerBaseConfigContainerName, initContainers[1].Name)
	assert.Equal(ServerConfigContainerName, initContainers[2].Name)

	//

	dc41 = &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "4.1.2",
			Racks: []api.Rack{
				{
					Name: "default",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name:      ServerBaseConfigContainerName,
							Resources: corev1.ResourceRequirements{},
						},
						{
							Name: "my-own-init-container",
						},
					},
				},
			},
		},
	}

	spec41, err = buildPodTemplateSpec(dc41, dc41.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "should not have gotten error when building podTemplateSpec")
	initContainers = spec41.Spec.InitContainers
	assert.Equal(3, len(initContainers))

	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal("my-own-init-container", initContainers[1].Name)
	assert.Equal(ServerConfigContainerName, initContainers[2].Name)

	//

	dc41 = &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "cassandra",
			ServerVersion: "4.1.2",
			Racks: []api.Rack{
				{
					Name: "default",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name:      ServerConfigContainerName,
							Resources: corev1.ResourceRequirements{},
						},
						{
							Name: "my-own-init-container",
						},
					},
				},
			},
		},
	}

	spec41, err = buildPodTemplateSpec(dc41, dc41.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "should not have gotten error when building podTemplateSpec")
	initContainers = spec41.Spec.InitContainers
	assert.Equal(3, len(initContainers))

	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal(ServerConfigContainerName, initContainers[1].Name)
	assert.Equal("my-own-init-container", initContainers[2].Name)
}

func TestCassandraDatacenter_buildContainers_DisableSystemLoggerSidecar(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:                "bob",
			ServerType:                 "cassandra",
			ServerVersion:              "3.11.7",
			PodTemplateSpec:            nil,
			DisableSystemLoggerSidecar: true,
			SystemLoggerImage:          "alpine",
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{}

	err := buildContainers(dc, podTemplateSpec, imageRegistry)

	assert.NoError(t, err, "should not have gotten error from calling buildContainers()")

	assert.Len(t, podTemplateSpec.Spec.Containers, 1, "should have one container in the podTemplateSpec")
	assert.Equal(t, "cassandra", podTemplateSpec.Spec.Containers[0].Name)
}

func TestCassandraDatacenter_buildContainers_EnableSystemLoggerSidecar_CustomImage(t *testing.T) {
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:                "bob",
			ServerType:                 "cassandra",
			ServerVersion:              "3.11.7",
			PodTemplateSpec:            nil,
			DisableSystemLoggerSidecar: false,
			SystemLoggerImage:          "alpine",
		},
	}

	podTemplateSpec := &corev1.PodTemplateSpec{}

	err := buildContainers(dc, podTemplateSpec, imageRegistry)

	assert.NoError(t, err, "should not have gotten error from calling buildContainers()")

	assert.Len(t, podTemplateSpec.Spec.Containers, 2, "should have two containers in the podTemplateSpec")
	assert.Equal(t, "cassandra", podTemplateSpec.Spec.Containers[0].Name)
	assert.Equal(t, "server-system-logger", podTemplateSpec.Spec.Containers[1].Name)

	assert.Equal(t, "alpine", podTemplateSpec.Spec.Containers[1].Image)
}

func Test_makeImage(t *testing.T) {
	type args struct {
		serverType    string
		serverImage   string
		serverVersion string
	}
	tests := []struct {
		name      string
		args      args
		want      string
		errString string
	}{
		{
			name: "test empty image",
			args: args{
				serverImage:   "",
				serverType:    "dse",
				serverVersion: "6.8.0",
			},
			want:      "localhost:5000/datastax/dse-mgmtapi-6_8:6.8.0-ubi",
			errString: "",
		},
		{
			name: "test empty image cassandra",
			args: args{
				serverImage:   "",
				serverType:    "cassandra",
				serverVersion: "3.11.10",
			},
			want:      "localhost:5000/k8ssandra/cass-management-api:3.11.10-ubi",
			errString: "",
		},
		{
			name: "test private repo server",
			args: args{
				serverImage:   "datastax.jfrog.io/secret-debug-image/dse-server:6.8.0-test123",
				serverType:    "dse",
				serverVersion: "6.8.0",
			},
			want:      "datastax.jfrog.io/secret-debug-image/dse-server:6.8.0-test123",
			errString: "",
		},
		{
			name: "test fallback",
			args: args{
				serverImage:   "",
				serverType:    "dse",
				serverVersion: "6.8.1234",
			},
			want:      "localhost:5000/datastax/dse-mgmtapi-6_8:6.8.1234-ubi",
			errString: "",
		},
		{
			name: "test 6.8.26",
			args: args{
				serverImage:   "",
				serverType:    "dse",
				serverVersion: "6.8.26",
			},
			want:      "localhost:5000/datastax/dse-mgmtapi-6_8:6.8.26-ubi",
			errString: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dc := &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ServerType:    tt.args.serverType,
					ServerVersion: tt.args.serverVersion,
					ServerImage:   tt.args.serverImage,
				},
			}
			got, err := makeImage(dc, imageRegistry)
			if got != tt.want {
				t.Errorf("makeImage() = %v, want %v", got, tt.want)
			}
			if err == nil {
				if tt.errString != "" {
					t.Errorf("makeImage() err = %v, want %v", err, tt.errString)
				}
			} else {
				if err.Error() != tt.errString {
					t.Errorf("makeImage() err = %v, want %v", err, tt.errString)
				}
			}
		})
	}
}

func TestTolerations(t *testing.T) {
	tolerations := []corev1.Toleration{
		{
			Key:      "cassandra-node",
			Operator: corev1.TolerationOpExists,
			Value:    "true",
			Effect:   corev1.TaintEffectNoExecute,
		},
		{
			Key:      "search-node",
			Operator: corev1.TolerationOpExists,
			Value:    "true",
			Effect:   corev1.TaintEffectNoSchedule,
		},
	}

	dc := &api.CassandraDatacenter{
		Namespace: "test",
		Name:      "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "3.11.10",
			Racks: []api.Rack{
				{
					Name: "rack1",
				},
			},
			Tolerations: tolerations,
		},
	}

	spec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)

	assert.NoError(t, err, "failed to build PodTemplateSpec")
	// using ElementsMatch instead of Equal because we do not really care about ordering.
	assert.ElementsMatch(t, tolerations, spec.Spec.Tolerations, "tolerations do not match")

	// Now verify that we cannot override the tolerations with the PodTemplateSpec property
	dc = &api.CassandraDatacenter{
		Namespace: "test",
		Name:      "test",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "test",
			ServerType:    "cassandra",
			ServerVersion: "3.11.10",
			Tolerations:   tolerations,
			Racks: []api.Rack{
				{
					Name: "rack1",
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Tolerations: []corev1.Toleration{
						{
							Key:      "cassandra-node",
							Operator: corev1.TolerationOpExists,
							Value:    "false",
							Effect:   corev1.TaintEffectNoSchedule,
						},
					},
				},
			},
		},
	}

	spec, err = buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)

	assert.NoError(t, err, "failed to build PodTemplateSpec")
	// using ElementsMatch instead of Equal because we do not really care about ordering.
	assert.ElementsMatch(t, tolerations, spec.Spec.Tolerations, "tolerations do not match")
}

func TestPorts(t *testing.T) {
	assert := assert.New(t)

	tests := []struct {
		dc        *api.CassandraDatacenter
		openPorts []int32
		notOpen   []int32
	}{
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob",
					ServerType:    "cassandra",
					ServerVersion: "3.11.14",
				},
			},
			openPorts: []int32{8080, 9000, 9042, 7000, 9160},
			notOpen:   []int32{8609, 9142},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob",
					ServerType:    "cassandra",
					ServerVersion: "4.0.7",
				},
			},
			openPorts: []int32{8080, 9000, 9042, 9103, 7000},
			notOpen:   []int32{8609, 9160, 9142},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob-override",
					ServerType:    "cassandra",
					ServerVersion: "4.1.2",
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Name: "cassandra",
									Ports: []corev1.ContainerPort{
										{
											Name:          "mgmt-api-http",
											ContainerPort: 8081,
										},
									},
								},
							},
						},
					},
				},
			},
			openPorts: []int32{8081, 9000, 9042, 7000},
			notOpen:   []int32{8080, 8609, 9160, 9142, 9103},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob",
					ServerType:    "dse",
					ServerVersion: "6.8.31",
				},
			},
			openPorts: []int32{8080, 8609, 9000, 9042, 9160, 7000},
			notOpen:   []int32{9142, 9103},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob",
					ServerType:    "cassandra",
					ServerVersion: "4.0.7",
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Name: "cassandra",
									Ports: []corev1.ContainerPort{
										{
											Name:          "metrics",
											ContainerPort: 9004,
										},
									},
								},
							},
						},
					},
				},
			},
			openPorts: []int32{8080, 9004, 9042, 9103, 7000},
			notOpen:   []int32{8609, 9000, 9160, 9142},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ReadOnlyRootFilesystem: new(false),
					ClusterName:            "bob",
					ServerType:             "cassandra",
					ServerVersion:          "4.0.7",
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Name: "cassandra",
									Env: []corev1.EnvVar{{
										Name:  "MGMT_API_DISABLE_MCAC",
										Value: "false",
									}},
								},
							},
						},
					},
				},
			},
			openPorts: []int32{8080, 9000, 9042, 9103, 7000},
			notOpen:   []int32{8609, 9160, 9142},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ReadOnlyRootFilesystem: new(false),
					ClusterName:            "bob",
					ServerType:             "cassandra",
					ServerVersion:          "4.0.7",
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Name: "cassandra",
									Env: []corev1.EnvVar{{
										Name:  "MGMT_API_DISABLE_MCAC",
										Value: "true",
									}},
								},
							},
						},
					},
				},
			},
			openPorts: []int32{8080, 9000, 9042, 7000},
			notOpen:   []int32{8609, 9160, 9142, 9103},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ReadOnlyRootFilesystem: new(true),
					ClusterName:            "bob",
					ServerType:             "cassandra",
					ServerVersion:          "4.0.7",
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Name: "cassandra",
								},
							},
						},
					},
				},
			},
			openPorts: []int32{8080, 9000, 9042, 7000},
			notOpen:   []int32{8609, 9160, 9142, 9103},
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob",
					ServerType:    "cassandra",
					ServerVersion: "4.0.7",
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Name: "cassandra",
									Ports: []corev1.ContainerPort{
										{
											Name:          "tls-native",
											ContainerPort: 9142,
										},
									},
								},
							},
						},
					},
				},
			},
			openPorts: []int32{8080, 7000, 9042, 9103, 9142},
			notOpen:   []int32{8609, 9160},
		},
	}

	for _, test := range tests {
		podTemplateSpec := test.dc.Spec.PodTemplateSpec.DeepCopy()
		if podTemplateSpec == nil {
			podTemplateSpec = &corev1.PodTemplateSpec{}
		}
		assert.NoError(buildContainers(test.dc, podTemplateSpec, imageRegistry))
		cassandraContainer := findContainer(podTemplateSpec.Spec.Containers, CassandraContainerName)
		assert.NotNil(cassandraContainer)
		containerPorts := make([]int32, len(cassandraContainer.Ports))
		for i := 0; i < len(cassandraContainer.Ports); i++ {
			containerPorts[i] = cassandraContainer.Ports[i].ContainerPort
		}

		for _, port := range test.openPorts {
			assert.Containsf(containerPorts, port, "missing port %d", port)
		}

		for _, port := range test.notOpen {
			assert.NotContainsf(containerPorts, port, "unwanted port %d", port)
		}
	}
}

func TestServiceAccountPrecedence(t *testing.T) {
	assert := assert.New(t)

	tests := []struct {
		dc          *api.CassandraDatacenter
		accountName string
	}{
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:        "bob",
					ServerType:         "cassandra",
					ServerVersion:      "4.0.9",
					ServiceAccountName: "san",
					Racks: []api.Rack{
						{
							Name: "r1",
						},
					},
				},
			},
			accountName: "san",
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:              "bob",
					ServerType:               "cassandra",
					ServerVersion:            "4.0.9",
					DeprecatedServiceAccount: "sa",
					Racks: []api.Rack{
						{
							Name: "r1",
						},
					},
				},
			},
			accountName: "sa",
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:   "bob",
					ServerType:    "cassandra",
					ServerVersion: "4.0.9",
					Racks: []api.Rack{
						{
							Name: "r1",
						},
					},
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							ServiceAccountName: "pdssa",
						},
					},
				},
			},
			accountName: "pdssa",
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:              "bob",
					ServerType:               "cassandra",
					ServerVersion:            "4.0.9",
					ServiceAccountName:       "san",
					DeprecatedServiceAccount: "sa",
					Racks: []api.Rack{
						{
							Name: "r1",
						},
					},
				},
			},
			accountName: "san",
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:              "bob",
					ServerType:               "cassandra",
					ServerVersion:            "4.0.9",
					ServiceAccountName:       "san",
					DeprecatedServiceAccount: "sa",
					Racks: []api.Rack{
						{
							Name: "r1",
						},
					},
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							ServiceAccountName: "pdssa",
						},
					},
				},
			},
			accountName: "san",
		},
		{
			dc: &api.CassandraDatacenter{
				Spec: api.CassandraDatacenterSpec{
					ClusterName:              "bob",
					ServerType:               "cassandra",
					ServerVersion:            "4.0.9",
					DeprecatedServiceAccount: "sa",
					Racks: []api.Rack{
						{
							Name: "r1",
						},
					},
					PodTemplateSpec: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							ServiceAccountName: "pdssa",
						},
					},
				},
			},
			accountName: "sa",
		},
	}

	for _, test := range tests {
		pds, err := buildPodTemplateSpec(test.dc, test.dc.Spec.Racks[0], false, imageRegistry)
		assert.NoError(err)
		assert.Equal(test.accountName, pds.Spec.ServiceAccountName)
	}
}

func TestReadOnlyRootFilesystemVolumeChanges(t *testing.T) {
	assert := assert.New(t)
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:            "bob",
			ServerType:             "cassandra",
			ServerVersion:          "4.1.5",
			ReadOnlyRootFilesystem: new(true),
			Racks: []api.Rack{
				{
					Name: "r1",
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "failed to build PodTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(initContainers, "No init containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(initContainers, 2, "Unexpected number of init containers returned")
	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal(ServerConfigContainerName, initContainers[1].Name)

	assert.True(reflect.DeepEqual(initContainers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config-base",
				MountPath: "/cassandra-base-config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	assert.Equal(initContainers[0].Args[1], "cp -rf /etc/cassandra/* /cassandra-base-config/")

	assert.True(reflect.DeepEqual(initContainers[1].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config",
				MountPath: "/config",
			},
			{
				Name:      "server-config-base",
				MountPath: "/cassandra-base-config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(containers, "No containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(containers, 2, "Unexpected number of containers containers returned")
	assert.Equal("cassandra", containers[0].Name)
	assert.Equal(new(true), containers[0].SecurityContext.ReadOnlyRootFilesystem)

	assert.True(reflect.DeepEqual(containers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "tmp",
				MountPath: "/tmp",
			},
			{
				Name:      "etc-cassandra",
				MountPath: "/etc/cassandra",
			},
			{
				Name:      "server-logs",
				MountPath: "/var/log/cassandra",
			},
			{
				Name:      "server-data",
				MountPath: "/var/lib/cassandra",
			},
			{
				Name:      "server-config",
				MountPath: "/config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the cassandra container: %v", containers[0].VolumeMounts))

	// TODO Verify MCAC is disabled since it will fail with ReadOnlyRootFilesystem
	mcacDisabled := corev1.EnvVar{Name: "MGMT_API_DISABLE_MCAC", Value: "true"}
	assert.True(envVarsContains(containers[0].Env, mcacDisabled))
}

func TestReadOnlyRootFilesystemVolumeChangesHCD(t *testing.T) {
	assert := assert.New(t)
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:            "bob",
			ServerType:             "hcd",
			ServerVersion:          "1.0.0",
			ReadOnlyRootFilesystem: new(true),
			Racks: []api.Rack{
				{
					Name: "r1",
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "failed to build PodTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(initContainers, "No init containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(initContainers, 2, "Unexpected number of init containers returned")
	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal(ServerConfigContainerName, initContainers[1].Name)

	assert.True(reflect.DeepEqual(initContainers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config-base",
				MountPath: "/cassandra-base-config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	assert.Equal(initContainers[0].Args[1], "cp -rf /opt/hcd/resources/cassandra/conf/* /cassandra-base-config/")

	assert.True(reflect.DeepEqual(initContainers[1].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config",
				MountPath: "/config",
			},
			{
				Name:      "server-config-base",
				MountPath: "/cassandra-base-config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(containers, "No containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(containers, 2, "Unexpected number of containers containers returned")
	assert.Equal("cassandra", containers[0].Name)
	assert.Equal(new(true), containers[0].SecurityContext.ReadOnlyRootFilesystem)

	assert.True(reflect.DeepEqual(containers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "tmp",
				MountPath: "/tmp",
			},
			{
				Name:      "etc-cassandra",
				MountPath: "/opt/hcd/resources/cassandra/conf",
			},
			{
				Name:      "server-logs",
				MountPath: "/var/log/cassandra",
			},
			{
				Name:      "server-data",
				MountPath: "/var/lib/cassandra",
			},
			{
				Name:      "server-config",
				MountPath: "/config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the cassandra container: %v", containers[0].VolumeMounts))

	mcacDisabled := corev1.EnvVar{Name: "MGMT_API_DISABLE_MCAC", Value: "true"}
	assert.True(envVarsContains(containers[0].Env, mcacDisabled))
}

func TestReadOnlyRootFilesystemVolumeChangesDSE(t *testing.T) {
	assert := assert.New(t)
	dc := &api.CassandraDatacenter{
		Spec: api.CassandraDatacenterSpec{
			ClusterName:            "bob",
			ServerType:             "dse",
			ServerVersion:          "6.9.2",
			ReadOnlyRootFilesystem: new(true),
			Racks: []api.Rack{
				{
					Name: "r1",
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "failed to build PodTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(initContainers, "No init containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(initContainers, 2, "Unexpected number of init containers returned")
	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal(ServerConfigContainerName, initContainers[1].Name)

	assert.True(reflect.DeepEqual(initContainers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config",
				MountPath: "/config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	assert.True(reflect.DeepEqual(initContainers[1].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config",
				MountPath: "/config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(containers, "No containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(containers, 2, "Unexpected number of containers containers returned")
	assert.Equal("cassandra", containers[0].Name)
	assert.Equal(new(true), containers[0].SecurityContext.ReadOnlyRootFilesystem)

	assert.True(reflect.DeepEqual(containers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "tmp",
				MountPath: "/tmp",
			},
			{
				Name:      "etc-cassandra",
				MountPath: "/opt/dse/resources/cassandra/conf",
			},
			{
				Name:      "dse-conf",
				MountPath: "/opt/dse/resources/dse/conf",
			},
			{
				Name:      "spark-conf",
				MountPath: "/opt/dse/resources/spark/conf",
			},
			{
				Name:      "collectd-conf",
				MountPath: "/opt/dse/resources/dse/collectd/etc/collectd",
			},
			{
				Name:      "server-logs",
				MountPath: "/var/log/cassandra",
			},
			{
				Name:      "server-data",
				MountPath: "/var/lib/cassandra",
			},
			{
				Name:      "server-config",
				MountPath: "/config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the cassandra container: %v", containers[0].VolumeMounts))

	// Test that cassandra-base-config isn't here

	mcacDisabled := corev1.EnvVar{Name: "MGMT_API_DISABLE_MCAC", Value: "true"}
	assert.True(envVarsContains(containers[0].Env, mcacDisabled))
}

func TestReadOnlyRootFilesystemVolumeChangesDSEWithClient(t *testing.T) {
	assert := assert.New(t)
	dc := &api.CassandraDatacenter{
		Annotations: map[string]string{
			api.UseClientBuilderAnnotation: "true",
		},
		Spec: api.CassandraDatacenterSpec{
			ClusterName:            "bob",
			ServerType:             "dse",
			ServerVersion:          "6.9.2",
			ReadOnlyRootFilesystem: new(true),
			Racks: []api.Rack{
				{
					Name: "r1",
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "failed to build PodTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers
	assert.NotNil(initContainers, "No init containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(initContainers, 2, "Unexpected number of init containers returned")
	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal(ServerConfigContainerName, initContainers[1].Name)

	assert.True(reflect.DeepEqual(initContainers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config-base",
				MountPath: "/cassandra-base-config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	assert.Equal(initContainers[0].Args[1], "cp -rf /opt/dse/resources/cassandra/conf/* /cassandra-base-config/")

	assert.True(reflect.DeepEqual(initContainers[1].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "server-config",
				MountPath: "/config",
			},
			{
				Name:      "server-config-base",
				MountPath: "/cassandra-base-config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the base config container: %v", initContainers[0].VolumeMounts))

	containers := podTemplateSpec.Spec.Containers
	assert.NotNil(containers, "No containers were found")
	assert.NoError(err, "Unexpected error encountered")

	assert.Len(containers, 2, "Unexpected number of containers containers returned")
	assert.Equal("cassandra", containers[0].Name)
	assert.Equal(new(true), containers[0].SecurityContext.ReadOnlyRootFilesystem)

	assert.True(reflect.DeepEqual(containers[0].VolumeMounts,
		[]corev1.VolumeMount{
			{
				Name:      "tmp",
				MountPath: "/tmp",
			},
			{
				Name:      "etc-cassandra",
				MountPath: "/opt/dse/resources/cassandra/conf",
			},
			{
				Name:      "dse-conf",
				MountPath: "/opt/dse/resources/dse/conf",
			},
			{
				Name:      "server-logs",
				MountPath: "/var/log/cassandra",
			},
			{
				Name:      "server-data",
				MountPath: "/var/lib/cassandra",
			},
			{
				Name:      "server-config",
				MountPath: "/config",
			},
		}), fmt.Sprintf("Unexpected volume mounts for the cassandra container: %v", containers[0].VolumeMounts))

	// Test that cassandra-base-config isn't here

	mcacDisabled := corev1.EnvVar{Name: "MGMT_API_DISABLE_MCAC", Value: "true"}
	assert.True(envVarsContains(containers[0].Env, mcacDisabled))
}

func TestReadOnlyRootFilesystemWithSecurityContext(t *testing.T) {
	assert := assert.New(t)
	dc := &api.CassandraDatacenter{
		Annotations: map[string]string{
			api.UseClientBuilderAnnotation: "true",
		},
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "bob",
			ServerType:    "dse",
			ServerVersion: "6.9.2",
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					InitContainers: []corev1.Container{
						{
							Name: ServerBaseConfigContainerName,
							SecurityContext: &corev1.SecurityContext{
								Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
							},
						},
						{
							Name: ServerConfigContainerName,
							SecurityContext: &corev1.SecurityContext{
								Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
							},
						},
					},
					Containers: []corev1.Container{
						{
							Name: CassandraContainerName,
							SecurityContext: &corev1.SecurityContext{
								Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
							},
						},
						{
							Name: SystemLoggerContainerName,
							SecurityContext: &corev1.SecurityContext{
								Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
							},
						},
					},
				},
			},
			ReadOnlyRootFilesystem: new(true),
			Racks: []api.Rack{
				{
					Name: "r1",
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "failed to build PodTemplateSpec")

	initContainers := podTemplateSpec.Spec.InitContainers
	assert.Len(initContainers, 2, "Unexpected number of init containers returned")

	containers := podTemplateSpec.Spec.Containers
	assert.Len(containers, 2, "Unexpected number of containers returned")

	// The cassandra container should get readOnlyRootFilesystem from the top-level field, but also retain the
	// capabilities from the podTemplateSpec.
	assert.Equal(CassandraContainerName, containers[0].Name)
	assert.Equal(containers[0].SecurityContext, &corev1.SecurityContext{
		ReadOnlyRootFilesystem:   new(true),
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	})

	// Other containers should just get the podTemplateSpec contents.
	assert.Equal(ServerBaseConfigContainerName, initContainers[0].Name)
	assert.Equal(initContainers[0].SecurityContext, &corev1.SecurityContext{
		ReadOnlyRootFilesystem:   new(true),
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	})

	assert.Equal(ServerConfigContainerName, initContainers[1].Name)
	assert.Equal(initContainers[1].SecurityContext, &corev1.SecurityContext{
		ReadOnlyRootFilesystem:   new(true),
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	})

	assert.Equal(SystemLoggerContainerName, containers[1].Name)
	assert.Equal(containers[1].SecurityContext, &corev1.SecurityContext{
		ReadOnlyRootFilesystem:   new(true),
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	})
}

func TestPodTemplateSpecAdditionalVolumeMount(t *testing.T) {
	assert := assert.New(t)
	dc := &api.CassandraDatacenter{
		Name: "dc1",
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "pleasenobob",
			ServerType:    "cassandra",
			ServerVersion: "5.0.6",
			StorageConfig: api.StorageConfig{
				AdditionalVolumes: api.AdditionalVolumesSlice{
					{
						Name:      "management-api-client-certs",
						MountPath: "/management-api-client-certs",
						VolumeSource: &corev1.VolumeSource{
							Secret: &corev1.SecretVolumeSource{
								SecretName: "mgmt-api-client-credentials",
							},
						},
					},
				},
			},
			PodTemplateSpec: &corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: CassandraContainerName,
						},
						{
							Name: SystemLoggerContainerName,
							VolumeMounts: []corev1.VolumeMount{
								{
									MountPath: "/management-api-certs",
									Name:      "management-api-client-certs",
								},
							},
						},
					},
				},
			},
			ReadOnlyRootFilesystem: new(true),
			Racks: []api.Rack{
				{
					Name: "r1",
				},
			},
		},
	}

	podTemplateSpec, err := buildPodTemplateSpec(dc, dc.Spec.Racks[0], false, imageRegistry)
	assert.NoError(err, "failed to build PodTemplateSpec")

	assert.Equal("management-api-client-certs", podTemplateSpec.Spec.Containers[0].VolumeMounts[0].Name)
	assert.Equal("management-api-client-certs", podTemplateSpec.Spec.Containers[1].VolumeMounts[0].Name)
	assert.Equal("/management-api-client-certs", podTemplateSpec.Spec.Containers[0].VolumeMounts[0].MountPath)
	assert.Equal("/management-api-certs", podTemplateSpec.Spec.Containers[1].VolumeMounts[0].MountPath)
}
