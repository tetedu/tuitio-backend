package telemetry_test

import (
	"context"
	"os"
	"testing"

	"go.opentelemetry.io/otel"

	"github.com/tetedu/tuitio-backend/internal/telemetry"
)

func TestSetupNoopWhenNoEndpoint(t *testing.T) {
	os.Unsetenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	shutdown, err := telemetry.Setup(context.Background(), "test")
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer func() { _ = shutdown(context.Background()) }()

	// With no endpoint, Tracer() must return a working (noop) tracer.
	tracer := telemetry.Tracer("test-component")
	_, span := tracer.Start(context.Background(), "test.span")
	span.End()

	// The global provider must be set (noop rather than nil).
	if otel.GetTracerProvider() == nil {
		t.Fatal("expected non-nil tracer provider after Setup")
	}
}

func TestTracerDefaultName(t *testing.T) {
	os.Unsetenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	shutdown, _ := telemetry.Setup(context.Background(), "test")
	defer func() { _ = shutdown(context.Background()) }()

	// Calling Tracer() with no component must not panic.
	tracer := telemetry.Tracer()
	if tracer == nil {
		t.Fatal("Tracer() returned nil")
	}
}
