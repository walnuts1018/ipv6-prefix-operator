// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package metrics configures the OpenTelemetry metric pipeline and exposes the
// operator's instruments. The controller-runtime metrics server is disabled;
// the OTel exporter selected by OTEL_METRICS_EXPORTER is the only endpoint.
package metrics

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	otelprometheus "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
)

const instrumentationName = "github.com/walnuts1018/ipv6-prefix-operator"

var (
	provider        *sdkmetric.MeterProvider
	handler         http.Handler
	activePrefixes  metric.Int64Gauge
	prefixChanges   metric.Int64Counter
	reconcileErrors metric.Int64Counter
)

// Setup configures the meter provider from standard OpenTelemetry environment
// variables.
func Setup(ctx context.Context, serviceName string) error {
	exporterName := strings.ToLower(strings.TrimSpace(os.Getenv("OTEL_METRICS_EXPORTER")))
	if exporterName == "" {
		exporterName = "none"
	}
	if strings.Contains(exporterName, ",") {
		return fmt.Errorf("OTEL_METRICS_EXPORTER must select exactly one exporter: %q", exporterName)
	}

	var reader sdkmetric.Reader
	switch exporterName {
	case "none":
	case "prometheus":
		registry := prometheus.NewRegistry()
		exporter, err := otelprometheus.New(otelprometheus.WithRegisterer(registry), otelprometheus.WithoutScopeInfo())
		if err != nil {
			return fmt.Errorf("create Prometheus metric exporter: %w", err)
		}
		reader, handler = exporter, promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
	case "otlp":
		exporter, err := newOTLPExporter(ctx)
		if err != nil {
			return fmt.Errorf("create OTLP metric exporter: %w", err)
		}
		interval, err := exportInterval()
		if err != nil {
			return err
		}
		reader = sdkmetric.NewPeriodicReader(exporter, sdkmetric.WithInterval(interval))
	default:
		return fmt.Errorf("unsupported OTEL_METRICS_EXPORTER %q", exporterName)
	}

	opts := []sdkmetric.Option{sdkmetric.WithResource(metricResource(serviceName))}
	if reader != nil {
		opts = append(opts, sdkmetric.WithReader(reader))
	}
	provider = sdkmetric.NewMeterProvider(opts...)
	otel.SetMeterProvider(provider)

	meter := provider.Meter(instrumentationName)
	var err error
	if activePrefixes, err = meter.Int64Gauge(
		"ipv6_prefix_operator_active_prefixes",
		metric.WithDescription("Number of prefixes currently served, by state."),
	); err != nil {
		return fmt.Errorf("create active prefixes gauge: %w", err)
	}
	if prefixChanges, err = meter.Int64Counter(
		"ipv6_prefix_operator_prefix_changes_total",
		metric.WithDescription("Total number of observed active prefix changes."),
	); err != nil {
		return fmt.Errorf("create prefix changes counter: %w", err)
	}
	if reconcileErrors, err = meter.Int64Counter(
		"ipv6_prefix_operator_reconcile_errors_total",
		metric.WithDescription("Total number of reconcile errors."),
	); err != nil {
		return fmt.Errorf("create reconcile errors counter: %w", err)
	}
	return nil
}

// RecordActivePrefixes records how many prefixes are active and draining for a
// DynamicPrefix.
func RecordActivePrefixes(ctx context.Context, dynamicPrefix string, active, draining int64) {
	if activePrefixes == nil {
		return
	}
	activePrefixes.Record(ctx, active, metric.WithAttributes(
		attribute.String("dynamic_prefix", dynamicPrefix),
		attribute.String("state", "active"),
	))
	activePrefixes.Record(ctx, draining, metric.WithAttributes(
		attribute.String("dynamic_prefix", dynamicPrefix),
		attribute.String("state", "draining"),
	))
}

// PrefixChanged increments the prefix change counter.
func PrefixChanged(ctx context.Context, dynamicPrefix string) {
	if prefixChanges == nil {
		return
	}
	prefixChanges.Add(ctx, 1, metric.WithAttributes(attribute.String("dynamic_prefix", dynamicPrefix)))
}

// ReconcileError increments the reconcile error counter.
func ReconcileError(ctx context.Context, controller string) {
	if reconcileErrors == nil {
		return
	}
	reconcileErrors.Add(ctx, 1, metric.WithAttributes(attribute.String("controller", controller)))
}

func newOTLPExporter(ctx context.Context) (sdkmetric.Exporter, error) {
	protocol := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"))
	if protocol == "" {
		protocol = strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"))
	}
	switch protocol {
	case "", "grpc":
		return otlpmetricgrpc.New(ctx)
	case "http/protobuf":
		return otlpmetrichttp.New(ctx)
	default:
		return nil, fmt.Errorf("unsupported OTLP metrics protocol %q", protocol)
	}
}

func metricResource(serviceName string) *resource.Resource {
	base := resource.NewWithAttributes(semconv.SchemaURL, semconv.ServiceName(serviceName))
	merged, err := resource.Merge(base, resource.Default())
	if err != nil {
		return base
	}
	return merged
}

func exportInterval() (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv("OTEL_METRIC_EXPORT_INTERVAL"))
	if value == "" {
		return 60 * time.Second, nil
	}
	ms, err := strconv.ParseInt(value, 10, 64)
	if err != nil || ms <= 0 {
		return 0, fmt.Errorf("invalid OTEL_METRIC_EXPORT_INTERVAL %q", value)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// Handler returns the Prometheus handler when the prometheus exporter is
// configured.
func Handler() http.Handler { return handler }

// Shutdown flushes and stops the meter provider.
func Shutdown(ctx context.Context) error {
	if provider == nil {
		return nil
	}
	return provider.Shutdown(ctx)
}

// Serve exposes the Prometheus exporter on the OTel Prometheus host and port
// environment variables until ctx is canceled.
func Serve(ctx context.Context) error {
	if handler == nil {
		return nil
	}
	host := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_PROMETHEUS_HOST"))
	if host == "" {
		host = "localhost"
	}
	port := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_PROMETHEUS_PORT"))
	if port == "" {
		port = "9464"
	}
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()
	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}
