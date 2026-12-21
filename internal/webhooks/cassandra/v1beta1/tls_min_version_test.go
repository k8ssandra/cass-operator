// Copyright DataStax, Inc.
// Please see the included license file for details.

package v1beta1

import (
	"testing"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func tlsMinVersionDc(serverType, version, config string) *api.CassandraDatacenter {
	dc := &api.CassandraDatacenter{
		ObjectMeta: metav1.ObjectMeta{Name: "dc1"},
		Spec: api.CassandraDatacenterSpec{
			ClusterName:   "cluster1",
			ServerType:    serverType,
			ServerVersion: "5.0.6",
			ManagementApiAuth: api.ManagementApiAuthConfig{
				Manual: &api.ManagementApiAuthManualConfig{
					ClientSecretName: "client",
					ServerSecretName: "server",
					TLSMinVersion:    version,
				},
			},
		},
	}
	if config != "" {
		dc.Spec.Config = []byte(config)
	}
	return dc
}

func TestValidateManagementApiTLSMinVersion(t *testing.T) {
	dc := tlsMinVersionDc("cassandra", api.ManagementApiTLSVersion13, "")
	require.NoError(t, ValidateSingleDatacenter(dc))

	dc.Spec.ManagementApiAuth.Insecure = &api.ManagementApiAuthInsecureConfig{}
	err := ValidateSingleDatacenter(dc)
	require.Error(t, err)
	require.Contains(t, err.Error(), "tlsMinVersion with managementApiAuth.insecure")

	dc.Spec.ManagementApiAuth.Manual.TLSMinVersion = ""
	require.NoError(t, ValidateManagementApiTLSMinVersion(dc))
}

func TestValidateTLSMinVersionConfig(t *testing.T) {
	const tls13Both = `{"cassandra-yaml": {
		"server_encryption_options": {"internode_encryption": "all", "protocol": "TLSv1.3"},
		"client_encryption_options": {"enabled": true, "protocol": "TLSv1.3"}}}`

	tests := []struct {
		name       string
		serverType string
		version    string
		config     string
		want       []string
	}{
		{
			name:       "restricted with protocol",
			serverType: "cassandra",
			version:    "1.3",
			config:     tls13Both,
		},
		{
			name:       "restricted with accepted_protocols",
			serverType: "hcd",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"server_encryption_options": {"internode_encryption": "dc", "accepted_protocols": ["TLSv1.3"]},
				"client_encryption_options": {"optional": true, "accepted_protocols": ["TLSv1.3"]}}}`,
		},
		{
			name:       "both sections allow TLS 1.2",
			serverType: "cassandra",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"server_encryption_options": {"internode_encryption": "all"},
				"client_encryption_options": {"enabled": true, "protocol": "TLS"}}}`,
			want: []string{
				"server_encryption_options still allows TLS 1.2",
				"client_encryption_options still allows TLS 1.2",
			},
		},
		{
			name:       "accepted_protocols includes TLS 1.2 and overrides protocol",
			serverType: "cassandra",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"client_encryption_options": {"enabled": true, "protocol": "TLSv1.3", "accepted_protocols": ["TLSv1.3", "TLSv1.2"]}}}`,
			want: []string{"client_encryption_options still allows TLS 1.2"},
		},
		{
			name:       "cipher suites without TLS 1.3 suites",
			serverType: "cassandra",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"server_encryption_options": {"internode_encryption": "all", "protocol": "TLSv1.3",
					"cipher_suites": ["TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384"]}}}`,
			want: []string{"server_encryption_options cipher_suites has no TLS 1.3 cipher suites"},
		},
		{
			name:       "cipher suites with a TLS 1.3 suite",
			serverType: "cassandra",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"server_encryption_options": {"internode_encryption": "all", "protocol": "TLSv1.3",
					"cipher_suites": ["TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", "TLS_AES_256_GCM_SHA384"]}}}`,
		},
		{
			name:       "encryption disabled",
			serverType: "cassandra",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"server_encryption_options": {"internode_encryption": "none"},
				"client_encryption_options": {"enabled": false}}}`,
		},
		{
			name:       "no cassandra-yaml",
			serverType: "cassandra",
			version:    "1.3",
			config:     `{"jvm-server-options": {"max_heap_size": "512m"}}`,
		},
		{
			name:       "tlsMinVersion 1.2",
			serverType: "cassandra",
			version:    "1.2",
			config: `{"cassandra-yaml": {
				"client_encryption_options": {"enabled": true}}}`,
		},
		{
			name:       "other server types are skipped",
			serverType: "dse",
			version:    "1.3",
			config: `{"cassandra-yaml": {
				"client_encryption_options": {"enabled": true}}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			warnings := ValidateTLSMinVersionConfig(tlsMinVersionDc(tt.serverType, tt.version, tt.config))
			require.Len(t, warnings, len(tt.want), "warnings: %v", warnings)
			for i, want := range tt.want {
				require.Contains(t, warnings[i], want)
			}
		})
	}
}

func TestValidateCreateReturnsTLSMinVersionWarnings(t *testing.T) {
	dc := tlsMinVersionDc("cassandra", api.ManagementApiTLSVersion13,
		`{"cassandra-yaml": {"client_encryption_options": {"enabled": true}}}`)

	warnings, err := (&CassandraDatacenterCustomValidator{}).ValidateCreate(t.Context(), dc)
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "client_encryption_options still allows TLS 1.2")
}
