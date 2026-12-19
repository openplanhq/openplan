// Package web_test keeps the Helm chart's web server in step with the image's.
// The chart's web-configmap.yaml replaces this directory's nginx.conf in a
// pod, and a copy drifts silently: a security header dropped from one stops
// reaching browsers with nothing failing.
package web_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	imageConfig = "nginx.conf"
	chartConfig = "../helm/openplan/templates/web-configmap.yaml"
	hsts        = "Strict-Transport-Security"
)

// The chart sends what the image sends, and HSTS on top.
func TestChartWebServerSendsTheImagesSecurityHeaders(t *testing.T) {
	chart := map[string]string{}
	for name, value := range addHeaders(t, chartConfig) {
		if name != hsts {
			chart[name] = value
		}
	}

	assert.Equal(t, addHeaders(t, imageConfig), chart)
}

// Only the chart's server is always behind TLS; the image's serves Compose
// over plain HTTP.
func TestOnlyTheChartWebServerSendsHSTS(t *testing.T) {
	assert.NotContains(t, addHeaders(t, imageConfig), hsts)
	assert.Contains(t, addHeaders(t, chartConfig), hsts)
}

// Both servers have the browser revalidate the page every route falls back
// to, so an upgrade never leaves it naming assets the new image lacks.
func TestBothWebServersRevalidateIndexHTML(t *testing.T) {
	for _, path := range []string{imageConfig, chartConfig} {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		assert.Regexp(t, revalidateIndex, string(raw), path)
	}
}

var revalidateIndex = regexp.MustCompile(`location = /index\.html \{\s*expires -1;\s*\}`)

var addHeader = regexp.MustCompile(`(?m)^\s*add_header\s+(\S+)\s+(.+);$`)

// addHeaders is each add_header in the file at path, by header name.
func addHeaders(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	headers := map[string]string{}
	for _, match := range addHeader.FindAllStringSubmatch(string(raw), -1) {
		headers[match[1]] = strings.TrimSpace(match[2])
	}
	require.NotEmpty(t, headers, "%s sets no header", path)
	return headers
}
