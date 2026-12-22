package cdc

import (
	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
)

// GetCassandraDatacenter gets a minimal CassandraDatacenter object.
func GetCassandraDatacenter(name string, namespace string) cassdcapi.CassandraDatacenter {
	return cassdcapi.CassandraDatacenter{
		Name:      name,
		Namespace: namespace,
		Spec: cassdcapi.CassandraDatacenterSpec{
			Size:          1,
			ServerVersion: "4.0.1",
			ServerType:    "cassandra",
		},
	}
}
