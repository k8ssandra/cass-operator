package cdc

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var serdeTestConfig = `
{
	"cassandra-env-sh":{
		"initial_heap_size": "800M",
		"additional-jvm-opts":[
			"-Ddse.system_distributed_replication_dc_names=dc1"
		]
	},
	"cassandra-yaml": {
	  "authenticator": "PasswordAuthenticator"
	},
	"unknownfields": {
		"unknown1": true
	}
}
`

// Tests that Unmarhsalling works as expected.
func Test_UnmarshallConfig(t *testing.T) {
	c := configData{}
	err := json.Unmarshal([]byte(serdeTestConfig), &c)
	require.NoError(t, err)
	assert.NotNil(t, c.CassandraYaml)
	assert.Contains(t, c.CassandraYaml, "authenticator")
	assert.NotNil(t, c.CassEnvSh)
	assert.NotNil(t, c.CassEnvSh.AddtnlJVMOptions)
	assert.Contains(t, *c.CassEnvSh.AddtnlJVMOptions, "-Ddse.system_distributed_replication_dc_names=dc1")
	assert.Contains(t, c.UnknownFields["unknownfields"], "unknown1")
}

// Tests that Marshalling works as expected.
func Test_MarshallConfig(t *testing.T) {
	c := configData{
		CassEnvSh: &cassEnvSh{
			AddtnlJVMOptions: &[]string{"-Ddse.system_distributed_replication_dc_names=dc1"},
			UnknownFields: map[string]any{
				"initial_heap_size": "800M",
			},
		},
		CassandraYaml: map[string]any{
			"authenticator": "PasswordAuthenticator",
		},
		UnknownFields: map[string]any{
			"unknownfields": map[string]any{
				"unknown1": true,
			},
		},
	}
	jsonConfig, err := json.Marshal(&c)
	require.NoError(t, err)
	// Have to marshall everything back to a map[string]interface{} to avoid issues with line breaks etc.
	actual := make(map[string]any)
	err = json.Unmarshal(jsonConfig, &actual)
	require.NoError(t, err)

	expected := make(map[string]any)
	err = json.Unmarshal([]byte(serdeTestConfig), &expected)
	require.NoError(t, err)
	assert.Equal(t, expected, actual)
}
