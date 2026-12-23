// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package metrics_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/metrics"
)

// setup runs metrics.Setup with the given exporter and registers Shutdown for
// the end of the test. Setup mutates package-level state, so these tests must
// never run in parallel.
func setup(t *testing.T, exporterName string) context.Context {
	t.Helper()
	t.Setenv("OTEL_METRICS_EXPORTER", exporterName)
	ctx := context.Background()
	if err := metrics.Setup(ctx, "ipv6-prefix-operator-test"); err != nil {
		t.Fatalf("Setup() with OTEL_METRICS_EXPORTER=%q error = %v", exporterName, err)
	}
	t.Cleanup(func() {
		if err := metrics.Shutdown(context.Background()); err != nil {
			t.Errorf("Shutdown() error = %v", err)
		}
	})
	return ctx
}

func TestSetupPrometheusExportsRecordedMetrics(t *testing.T) {
	ctx := setup(t, "prometheus")

	metrics.RecordActivePrefixes(ctx, "dp-test", 2, 1)
	metrics.PrefixChanged(ctx, "dp-test")
	metrics.ReconcileError(ctx, "dynamicprefix")

	handler := metrics.Handler()
	if handler == nil {
		t.Fatal("Handler() = nil after prometheus setup")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		"ipv6_prefix_operator_active_prefixes",
		"ipv6_prefix_operator_prefix_changes_total",
		"ipv6_prefix_operator_reconcile_errors_total",
		`dynamic_prefix="dp-test"`,
		`state="active"`,
		`state="draining"`,
		`controller="dynamicprefix"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output does not contain %q:\n%s", want, body)
		}
	}
}

func TestSetupWithoutExporter(t *testing.T) {
	ctx := setup(t, "none")

	// Recording must be safe when no exporter is configured.
	metrics.RecordActivePrefixes(ctx, "dp-test", 1, 0)
	metrics.PrefixChanged(ctx, "dp-test")
	metrics.ReconcileError(ctx, "dynamicprefix")
}

func TestSetupRejectsInvalidExporter(t *testing.T) {
	for _, exporterName := range []string{"invalid", "prometheus,otlp"} {
		t.Run(exporterName, func(t *testing.T) {
			t.Setenv("OTEL_METRICS_EXPORTER", exporterName)
			err := metrics.Setup(context.Background(), "ipv6-prefix-operator-test")
			if err == nil {
				t.Fatalf("Setup() with OTEL_METRICS_EXPORTER=%q returned nil error", exporterName)
			}
			if !strings.Contains(err.Error(), "OTEL_METRICS_EXPORTER") {
				t.Errorf("Setup() error = %v, want it to mention OTEL_METRICS_EXPORTER", err)
			}
		})
	}
}

func TestShutdown(t *testing.T) {
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	ctx := context.Background()
	if err := metrics.Setup(ctx, "ipv6-prefix-operator-test"); err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	// No cleanup here: a second Shutdown of the same provider returns an error,
	// so this test shuts the provider down exactly once.
	if err := metrics.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
}
