// Copyright DataStax, Inc.
// Please see the included license file for details.

package httphelper

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	api "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func manualProviderWithTLSMinVersion(version string) *ManualManagementApiSecurityProvider {
	return &ManualManagementApiSecurityProvider{
		Namespace: "test",
		Config: &api.ManagementApiAuthManualConfig{
			ClientSecretName: "client",
			ServerSecretName: "server",
			TLSMinVersion:    version,
		},
	}
}

func clientSecretFake(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "client", Namespace: "test"},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			"ca.crt":  helperLoadBytes(t, "ca.crt"),
			"tls.crt": helperLoadBytes(t, "client.crt"),
			"tls.key": helperLoadBytes(t, "client.key"),
		},
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(secret).Build()
}

func TestManualBuildHttpClientTLSMinVersion(t *testing.T) {
	tests := []struct {
		version string
		want    uint16
	}{
		{version: "", want: tls.VersionTLS12},
		{version: api.ManagementApiTLSVersion12, want: tls.VersionTLS12},
		{version: api.ManagementApiTLSVersion13, want: tls.VersionTLS13},
	}

	for _, tt := range tests {
		t.Run("version "+tt.version, func(t *testing.T) {
			kube := clientSecretFake(t)
			built, err := manualProviderWithTLSMinVersion(tt.version).BuildHttpClient(t.Context(), kube, kube, nil)
			require.NoError(t, err)
			tlsConfig := built.(*http.Client).Transport.(*http.Transport).TLSClientConfig
			require.Equal(t, tt.want, tlsConfig.MinVersion)
		})
	}
}

func TestManualBuildHttpClientTLS13RefusesTLS12Server(t *testing.T) {
	server := startMTLSServer(t, 0, tls.VersionTLS12)
	kube := clientSecretFake(t)

	defaultClient, err := manualProviderWithTLSMinVersion("").BuildHttpClient(t.Context(), kube, kube, nil)
	require.NoError(t, err)
	resp, err := defaultClient.Do(newGet(t, server.URL))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	tls13Client, err := manualProviderWithTLSMinVersion(api.ManagementApiTLSVersion13).BuildHttpClient(t.Context(), kube, kube, nil)
	require.NoError(t, err)
	_, err = tls13Client.Do(newGet(t, server.URL))
	require.Error(t, err)
	require.Contains(t, err.Error(), "protocol version")
}

func newGet(t *testing.T, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	return req
}

func cassandraPodTemplate() *corev1.PodTemplateSpec {
	return &corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "cassandra"}},
		},
	}
}

func envValue(container corev1.Container, name string) (string, bool) {
	for _, env := range container.Env {
		if env.Name == name {
			return env.Value, true
		}
	}
	return "", false
}

func TestManualAddServerSecurityTLSMinVersion(t *testing.T) {
	tests := []struct {
		version       string
		wantEnv       bool
		wantTLS13Flag bool
	}{
		{version: "", wantEnv: false, wantTLS13Flag: false},
		{version: api.ManagementApiTLSVersion12, wantEnv: true, wantTLS13Flag: false},
		{version: api.ManagementApiTLSVersion13, wantEnv: true, wantTLS13Flag: true},
	}

	for _, tt := range tests {
		t.Run("version "+tt.version, func(t *testing.T) {
			provider := manualProviderWithTLSMinVersion(tt.version)
			pod := cassandraPodTemplate()
			require.NoError(t, provider.AddServerSecurity(pod))
			cass := pod.Spec.Containers[0]

			value, found := envValue(cass, "MGMT_API_TLS_MIN_VERSION")
			require.Equal(t, tt.wantEnv, found)
			if tt.wantEnv {
				require.Equal(t, tt.version, value)
			}
			_, found = envValue(cass, "MGMT_API_TLS_CERT_FILE")
			require.True(t, found)

			for _, cmd := range [][]string{
				cass.LivenessProbe.Exec.Command,
				cass.ReadinessProbe.Exec.Command,
				provider.BuildMgmtApiPostAction(NodeDrainEndpoint, DefaultTimeout, 8080).Command,
			} {
				require.Equal(t, tt.wantTLS13Flag, slices.Contains(cmd, "--tlsv1.3"), "command: %v", cmd)
				require.Contains(t, cmd[len(cmd)-1], "https://localhost:")
			}
		})
	}
}

// An operator upgrade must not change the pod template of a datacenter that does not set tlsMinVersion.
func TestManualAddServerSecurityUnchangedWithoutTLSMinVersion(t *testing.T) {
	pod := cassandraPodTemplate()
	require.NoError(t, manualProviderWithTLSMinVersion("").AddServerSecurity(pod))
	cass := pod.Spec.Containers[0]

	require.Equal(t, []string{"MGMT_API_TLS_CA_CERT_FILE", "MGMT_API_TLS_CERT_FILE", "MGMT_API_TLS_KEY_FILE"},
		[]string{cass.Env[0].Name, cass.Env[1].Name, cass.Env[2].Name})
	require.Len(t, cass.Env, 3)
	require.Equal(t, []string{
		"curl", "-X", "GET", "-s", "-k",
		"--cert", tlsCrt, "--key", tlsKey, "--cacert", caCertPath,
		"-m", "10", "-o", "/dev/null", "--show-error", "--fail",
		"https://localhost:8080" + LivenessEndpoint,
	}, cass.LivenessProbe.Exec.Command)
}

func startMTLSServer(t *testing.T, minVersion, maxVersion uint16) *httptest.Server {
	t.Helper()
	serverCert, err := tls.X509KeyPair(helperLoadBytes(t, "server.crt"), helperLoadBytes(t, "server.key"))
	require.NoError(t, err)
	caPool := x509.NewCertPool()
	require.True(t, caPool.AppendCertsFromPEM(helperLoadBytes(t, "ca.crt")))

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	server.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caPool,
		MinVersion:   minVersion,
		MaxVersion:   maxVersion,
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

// Covers a rolling restart in either direction: the operator client switches at once, while pods still run the
// previous template (Management API accepting TLS 1.2 and 1.3, or already TLS 1.3 only).
func TestManualBuildHttpClientDuringTLSMinVersionRoll(t *testing.T) {
	tests := []struct {
		name          string
		clientVersion string
		serverMin     uint16
	}{
		{name: "enabling 1.3, pod not yet restarted", clientVersion: api.ManagementApiTLSVersion13, serverMin: tls.VersionTLS12},
		{name: "enabling 1.3, pod restarted", clientVersion: api.ManagementApiTLSVersion13, serverMin: tls.VersionTLS13},
		{name: "disabling 1.3, pod not yet restarted", clientVersion: "", serverMin: tls.VersionTLS13},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := startMTLSServer(t, tt.serverMin, 0)
			kube := clientSecretFake(t)
			httpClient, err := manualProviderWithTLSMinVersion(tt.clientVersion).BuildHttpClient(t.Context(), kube, kube, nil)
			require.NoError(t, err)
			resp, err := httpClient.Do(newGet(t, server.URL))
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Equal(t, uint16(tls.VersionTLS13), resp.TLS.Version)
		})
	}
}
