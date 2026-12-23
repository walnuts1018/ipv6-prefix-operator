// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package logger_test

import (
	"context"
	"log/slog"
	"testing"

	console "github.com/phsym/console-slog"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/logger"
)

func TestNew(t *testing.T) {
	tests := []struct {
		name     string
		logLevel string
		logType  string
		wantJSON bool
		// minLevel is the lowest level the handler must accept.
		minLevel slog.Level
	}{
		{name: "debug json", logLevel: "debug", logType: "json", wantJSON: true, minLevel: slog.LevelDebug},
		{name: "info text", logLevel: "info", logType: "text", wantJSON: false, minLevel: slog.LevelInfo},
		{name: "invalid level falls back to info", logLevel: "verbose", logType: "json", wantJSON: true, minLevel: slog.LevelInfo},
		{name: "invalid type falls back to json", logLevel: "info", logType: "xml", wantJSON: true, minLevel: slog.LevelInfo},
		{name: "case insensitive", logLevel: "DEBUG", logType: "JSON", wantJSON: true, minLevel: slog.LevelDebug},
		{name: "warn", logLevel: "warn", logType: "json", wantJSON: true, minLevel: slog.LevelWarn},
		{name: "error", logLevel: "error", logType: "json", wantJSON: true, minLevel: slog.LevelError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := logger.New(tt.logLevel, tt.logType)
			handler := l.Handler()

			if tt.wantJSON {
				if _, ok := handler.(*slog.JSONHandler); !ok {
					t.Fatalf("handler type = %T, want *slog.JSONHandler", handler)
				}
			} else if _, ok := handler.(*console.Handler); !ok {
				t.Fatalf("handler type = %T, want *console.Handler", handler)
			}

			ctx := context.Background()
			for _, level := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
				want := level >= tt.minLevel
				if got := handler.Enabled(ctx, level); got != want {
					t.Errorf("Enabled(%v) = %t, want %t", level, got, want)
				}
			}
		})
	}
}

func TestSetupInstallsGlobalLogger(t *testing.T) {
	original := slog.Default()
	t.Cleanup(func() { slog.SetDefault(original) })

	// controller-runtime's SetLogger only takes effect on the first call, so
	// this test installs exactly one logger and inspects it at debug level.
	l := logger.Setup("debug", "json")
	if got := slog.Default(); got != l {
		t.Fatalf("slog.Default() = %p, want logger returned by Setup %p", got, l)
	}
	if !ctrl.Log.Enabled() {
		t.Error("ctrl.Log.Enabled() = false at debug level, want true")
	}
	if !ctrl.Log.V(1).Enabled() {
		t.Error("ctrl.Log.V(1).Enabled() = false at debug level, want true")
	}

	// Setup does not enable contextual logging in klog, so klog.Background()
	// still returns klog's fallback logger. It must stay usable after Setup.
	klogLogger := klog.Background()
	if klogLogger.GetSink() == nil {
		t.Fatal("klog.Background().GetSink() = nil, want a usable logger")
	}
	if child := klogLogger.WithValues("component", "logger-test"); child.GetSink() == nil {
		t.Error("klog.Background().WithValues(...).GetSink() = nil, want a usable logger")
	}
}
