package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/webhook"

	"github.com/k8ssandra/cass-operator/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestSetupWebhookServerWithoutCertPath(t *testing.T) {
	require := require.New(t)

	webhookServer, webhookCertWatcher, err := setupWebhookServer("", "tls.crt", "tls.key", nil)
	require.NoError(err)
	require.Nil(webhookCertWatcher)

	defaultServer, ok := webhookServer.(*webhook.DefaultServer)
	require.True(ok, "expected default webhook server implementation, got %T", webhookServer)
	require.Equal(-1, defaultServer.Options.Port)
	require.NoError(webhookServer.Start(t.Context()))
}

func TestSetupWebhookServerWithCertPath(t *testing.T) {
	require := require.New(t)

	tmpDir := t.TempDir()
	keyPEM, certPEM, err := utils.GetNewCAandKey("cassandradatacenter-webhook-service", "test")
	require.NoError(err)

	require.NoError(os.WriteFile(filepath.Join(tmpDir, "tls.crt"), []byte(certPEM), 0o600))
	require.NoError(os.WriteFile(filepath.Join(tmpDir, "tls.key"), []byte(keyPEM), 0o600))

	webhookServer, webhookCertWatcher, err := setupWebhookServer(tmpDir, "tls.crt", "tls.key", []func(*tls.Config){})
	require.NoError(err)
	require.NotNil(webhookCertWatcher)

	defaultServer, ok := webhookServer.(*webhook.DefaultServer)
	require.True(ok, "expected default webhook server implementation, got %T", webhookServer)
	require.GreaterOrEqual(defaultServer.Options.Port, 0)
	require.Len(defaultServer.Options.TLSOpts, 1)
}

func TestTLSMinVersionOption(t *testing.T) {
	tests := []struct {
		name    string
		want    uint16
		wantErr bool
	}{
		{name: "VersionTLS12", want: tls.VersionTLS12},
		{name: "VersionTLS13", want: tls.VersionTLS13},
		{name: "VersionTLS11", wantErr: true},
		{name: "1.3", wantErr: true},
		{name: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)
			opt, err := tlsMinVersionOption(tt.name)
			if tt.wantErr {
				require.Error(err)
				return
			}
			require.NoError(err)
			cfg := &tls.Config{}
			opt(cfg)
			require.Equal(tt.want, cfg.MinVersion)
		})
	}
}

func TestTLSMinVersionOptionRefusesOlderClients(t *testing.T) {
	require := require.New(t)

	opt, err := tlsMinVersionOption("VersionTLS13")
	require.NoError(err)

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	server.TLS = &tls.Config{}
	opt(server.TLS)
	server.StartTLS()
	defer server.Close()

	clientWithMax := func(maxVersion uint16) *http.Client {
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.MaxVersion = maxVersion
		return &http.Client{Transport: transport}
	}

	_, err = clientWithMax(tls.VersionTLS12).Get(server.URL)
	require.Error(err)
	require.Contains(err.Error(), "protocol version")

	resp, err := clientWithMax(tls.VersionTLS13).Get(server.URL)
	require.NoError(err)
	require.NoError(resp.Body.Close())
	require.Equal(http.StatusOK, resp.StatusCode)
}
