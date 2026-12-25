// Package telemetry configures OpenTelemetry tracing for the Tuitio backend.
//
// Call Setup at process start and defer the returned shutdown function. If
// OTEL_EXPORTER_OTLP_ENDPOINT is set the pipeline ships spans over gRPC to
// that collector; otherwise it falls back to a noop tracer so the binary works
// without any collector configured.
//
// Instrumented call sites use Tracer() to obtain a tracer and start spans:
//
//	ctx, span := telemetry.Tracer().Start(ctx, "component.operation")
//	defer span.End()
package telemetry

import (
	"context"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

const serviceName = "tuitio-backend"

// Setup initialises the global OpenTelemetry tracer. It returns a shutdown
// function that must be called before the process exits so buffered spans are
// flushed. If OTEL_EXPORTER_OTLP_ENDPOINT is not set a noop provider is used.
func Setup(ctx context.Context, serviceVersion string) (shutdown func(context.Context) error, err error) {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		// No collector configured: register a noop provider so instrumented
		// code compiles and runs without any tracing infrastructure.
		otel.SetTracerProvider(noop.NewTracerProvider())
		return func(context.Context) error { return nil }, nil
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceNameKey.String(serviceName),
			semconv.ServiceVersionKey.String(serviceVersion),
		),
	)
	if err != nil {
		return nil, err
	}

	exporter, err := otlptracegrpc.New(ctx,
		otlptracegrpc.WithEndpoint(endpoint),
		otlptracegrpc.WithInsecure(),
	)
	if err != nil {
		return nil, err
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return func(ctx context.Context) error {
		shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return tp.Shutdown(shutCtx)
	}, nil
}

// Tracer returns the package-level tracer for the given component name.
func Tracer(component ...string) trace.Tracer {
	name := serviceName
	if len(component) > 0 && component[0] != "" {
		name = component[0]
	}
	return otel.Tracer(name)
}
