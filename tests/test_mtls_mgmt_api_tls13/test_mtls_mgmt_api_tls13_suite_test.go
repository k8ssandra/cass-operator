// Copyright DataStax, Inc.
// Please see the included license file for details.

package test_mtls_mgmt_api_tls13

import (
	"fmt"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/k8ssandra/cass-operator/tests/kustomize"
	ginkgo_util "github.com/k8ssandra/cass-operator/tests/util/ginkgo"
	"github.com/k8ssandra/cass-operator/tests/util/kubectl"
)

var (
	testName   = "test mtls mgmt api tls 1.3 only"
	namespace  = "test-mtls-mgmt-api-tls13"
	dcName     = "dc1"
	podName    = "cluster1-dc1-r1-sts-0"
	dcYaml     = "../testdata/oss-one-node-dc-with-mtls-tls13.yaml"
	dcResource = fmt.Sprintf("CassandraDatacenter/%s", dcName)
	dcLabel    = fmt.Sprintf("cassandra.datastax.com/datacenter=%s", dcName)
	ns         = ginkgo_util.NewWrapper(testName, namespace)
)

func TestLifecycle(t *testing.T) {
	ginkgo_util.RunTestLifecycle(t, testName, ns)
}

func curlLiveness(tlsArgs ...string) kubectl.KCmd {
	args := []string{
		"-c", "cassandra", "--",
		"curl", "-s", "-k", "-o", "/dev/null", "--show-error", "--fail", "-m", "10",
		"--cert", "/management-api-certs/tls.crt",
		"--key", "/management-api-certs/tls.key",
		"--cacert", "/management-api-certs/ca.crt",
	}
	args = append(args, tlsArgs...)
	args = append(args, "https://localhost:8080/api/v0/probes/liveness")
	return kubectl.ExecOnPod(podName, args...)
}

var _ = Describe(testName, func() {
	Context("when in a new cluster", func() {
		Specify("the operator manages a datacenter whose mgmt api accepts only TLS 1.3", func() {
			By("deploy cass-operator with kustomize")
			err := kustomize.Deploy(namespace)
			Expect(err).ToNot(HaveOccurred())

			ns.WaitForOperatorReady()

			step := "creating mtls secrets"
			k := kubectl.ApplyFiles(
				"../testdata/mtls-certs-server.yaml",
				"../testdata/mtls-certs-client.yaml",
			).InNamespace(namespace)
			ns.ExecAndLog(step, k)

			step = "creating a datacenter resource with 1 rack/1 node and tlsMinVersion 1.3"
			testFile, err := ginkgo_util.CreateTestFile(dcYaml)
			Expect(err).ToNot(HaveOccurred())

			k = kubectl.ApplyFiles(testFile)
			ns.ExecAndLog(step, k)

			// Readiness depends on the --tlsv1.3 probes and on the operator's TLS 1.3 client calls
			ns.WaitForDatacenterReadyWithTimeouts(dcName, 600, 120)

			step = "verifying the probes require TLS 1.3"
			json := "jsonpath={.spec.containers[?(@.name=='cassandra')].livenessProbe.exec.command}"
			k = kubectl.Get("pod/" + podName).FormatOutput(json)
			Expect(ns.OutputAndLog(step, k)).To(ContainSubstring(`"--tlsv1.3"`))

			step = "verifying MGMT_API_TLS_MIN_VERSION is set"
			json = "jsonpath={.spec.containers[?(@.name=='cassandra')].env[?(@.name=='MGMT_API_TLS_MIN_VERSION')].value}"
			k = kubectl.Get("pod/" + podName).FormatOutput(json)
			ns.WaitForOutputAndLog(step, k, "1.3", 30)

			step = "a TLS 1.2 client is refused by the mgmt api"
			ns.ExecAndLogAndExpectErrorString(step, curlLiveness("--tlsv1.2", "--tls-max", "1.2"), "curl: (35)")

			step = "a TLS 1.3 client is accepted by the mgmt api"
			ns.ExecAndLog(step, curlLiveness("--tlsv1.3"))

			step = "scale up to 2 nodes"
			k = kubectl.PatchMerge(dcResource, `{"spec": {"size": 2}}`)
			ns.ExecAndLog(step, k)

			ns.WaitForDatacenterOperatorProgress(dcName, "Updating", 30)
			ns.WaitForDatacenterReady(dcName)

			step = "deleting the dc"
			k = kubectl.DeleteFromFiles(testFile)
			ns.ExecAndLog(step, k)

			step = "checking that the dc no longer exists"
			json = "jsonpath={.items}"
			k = kubectl.Get("CassandraDatacenter").
				WithLabel(dcLabel).
				FormatOutput(json)
			ns.WaitForOutputAndLog(step, k, "[]", 300)
		})
	})
})
