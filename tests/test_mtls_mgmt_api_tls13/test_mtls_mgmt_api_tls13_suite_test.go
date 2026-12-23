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
	pods       = []string{"cluster1-dc1-r1-sts-0", "cluster1-dc1-r1-sts-1"}
	dcYaml     = "../testdata/oss-two-node-dc-with-mtls.yaml"
	dcResource = fmt.Sprintf("CassandraDatacenter/%s", dcName)
	dcLabel    = fmt.Sprintf("cassandra.datastax.com/datacenter=%s", dcName)
	ns         = ginkgo_util.NewWrapper(testName, namespace)
)

// TODO: drop MGMT_API_JAVA_OPTS once the tested Management API image supports MGMT_API_TLS_ACCEPTED_PROTOCOLS
// (k8ssandra/management-api-for-apache-cassandra#849), so this test covers that variable instead.
const enableTLS13Patch = `{"spec": {
	"managementApiAuth": {"manual": {"tlsMinVersion": "1.3"}},
	"podTemplateSpec": {"spec": {"containers": [{"name": "cassandra",
		"env": [{"name": "MGMT_API_JAVA_OPTS", "value": "-Djdk.tls.client.protocols=TLSv1.3"}]}]}}}}`

const disableTLS13Patch = `{"spec": {
	"managementApiAuth": {"manual": {"tlsMinVersion": null}},
	"podTemplateSpec": null}}`

func TestLifecycle(t *testing.T) {
	ginkgo_util.RunTestLifecycle(t, testName, ns)
}

func curlLiveness(pod string, tlsArgs ...string) kubectl.KCmd {
	args := []string{
		"-c", "cassandra", "--",
		"curl", "-s", "-k", "-o", "/dev/null", "--show-error", "--fail", "-m", "10",
		"--cert", "/management-api-certs/tls.crt",
		"--key", "/management-api-certs/tls.key",
		"--cacert", "/management-api-certs/ca.crt",
	}
	args = append(args, tlsArgs...)
	args = append(args, "https://localhost:8080/api/v0/probes/liveness")
	return kubectl.ExecOnPod(pod, args...)
}

func cassandraContainerField(pod, field string) kubectl.KCmd {
	json := fmt.Sprintf("jsonpath={.spec.containers[?(@.name=='cassandra')].%s}", field)
	return kubectl.Get("pod/" + pod).FormatOutput(json)
}

func waitForRollingRestart() {
	ns.WaitForDatacenterOperatorProgress(dcName, "Updating", 60)
	ns.WaitForDatacenterReadyWithTimeouts(dcName, 900, 120)
}

var _ = Describe(testName, func() {
	Context("when in a new cluster", func() {
		Specify("the operator restricts an existing datacenter's mgmt api to TLS 1.3 and back", func() {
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

			step = "creating a datacenter resource with 1 rack/2 nodes without tlsMinVersion"
			testFile, err := ginkgo_util.CreateTestFile(dcYaml)
			Expect(err).ToNot(HaveOccurred())

			k = kubectl.ApplyFiles(testFile)
			ns.ExecAndLog(step, k)

			ns.WaitForDatacenterReadyWithTimeouts(dcName, 900, 120)

			for _, pod := range pods {
				step = "without tlsMinVersion the probe does not force TLS 1.3 on " + pod
				Expect(ns.OutputAndLog(step, cassandraContainerField(pod, "livenessProbe.exec.command"))).ToNot(ContainSubstring("--tlsv1.3"))

				step = "without tlsMinVersion a TLS 1.2 client is accepted by " + pod
				ns.ExecAndLog(step, curlLiveness(pod, "--tlsv1.2", "--tls-max", "1.2"))
			}

			// The operator's client switches to TLS 1.3 before the pods restart, so the rolling restart runs
			// with the client at TLS 1.3 against pods still on the previous template.
			step = "setting tlsMinVersion 1.3 on the running datacenter"
			ns.ExecAndLog(step, kubectl.PatchMerge(dcResource, enableTLS13Patch))
			waitForRollingRestart()

			for _, pod := range pods {
				step = "the probe requires TLS 1.3 on " + pod
				Expect(ns.OutputAndLog(step, cassandraContainerField(pod, "livenessProbe.exec.command"))).To(ContainSubstring(`"--tlsv1.3"`))

				step = "MGMT_API_TLS_ACCEPTED_PROTOCOLS is set on " + pod
				ns.WaitForOutputAndLog(step, cassandraContainerField(pod, "env[?(@.name=='MGMT_API_TLS_ACCEPTED_PROTOCOLS')].value"), "TLSv1.3", 30)

				step = "a TLS 1.2 client is refused by " + pod
				ns.ExecAndLogAndExpectErrorString(step, curlLiveness(pod, "--tlsv1.2", "--tls-max", "1.2"), "curl: (35)")

				step = "a TLS 1.3 client is accepted by " + pod
				ns.ExecAndLog(step, curlLiveness(pod, "--tlsv1.3"))
			}

			step = "removing tlsMinVersion from the running datacenter"
			ns.ExecAndLog(step, kubectl.PatchMerge(dcResource, disableTLS13Patch))
			waitForRollingRestart()

			for _, pod := range pods {
				step = "after removing tlsMinVersion a TLS 1.2 client is accepted again by " + pod
				ns.ExecAndLog(step, curlLiveness(pod, "--tlsv1.2", "--tls-max", "1.2"))
			}

			step = "deleting the dc"
			k = kubectl.DeleteFromFiles(testFile)
			ns.ExecAndLog(step, k)

			step = "checking that the dc no longer exists"
			json := "jsonpath={.items}"
			k = kubectl.Get("CassandraDatacenter").
				WithLabel(dcLabel).
				FormatOutput(json)
			ns.WaitForOutputAndLog(step, k, "[]", 300)
		})
	})
})
