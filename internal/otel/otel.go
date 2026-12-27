// Package otel sets up distributed tracing for the indexing and API pipeline:
// RPC call -> indexer -> store write -> API handler. Tracing is opt-in and
// lightweight: with no exporter configured, spans are created and dropped
// with no network calls and no effect on behaviour, so existing tests and
// deployments are unaffected. Setting OTEL_EXPORTER_OTLP_ENDPOINT turns on
// an OTLP/HTTP exporter that ships spans to a collector.
package otel

import (
	"context"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// Tracer is the tracer every package in the pipeline pulls spans from.
var Tracer trace.Tracer = otel.Tracer("tuitio-backend")

// Init configures the global tracer provider for serviceName. It returns a
// shutdown func to flush and release exporter resources on process exit.
// With OTEL_EXPORTER_OTLP_ENDPOINT unset, the provider has no span processor,
// so Start/End still work but nothing is exported or buffered.
func Init(ctx context.Context, serviceName string) (shutdown func(context.Context) error, err error) {
	res, err := resource.Merge(resource.Default(),
		resource.NewSchemaless(semconv.ServiceName(serviceName)))
	if err != nil {
		return nil, err
	}

	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}

	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint != "" {
		exporter, err := otlptracehttp.New(ctx)
		if err != nil {
			return nil, err
		}
		opts = append(opts, sdktrace.WithBatcher(exporter))
	}

	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)
	Tracer = otel.Tracer("tuitio-backend")

	return tp.Shutdown, nil
}
