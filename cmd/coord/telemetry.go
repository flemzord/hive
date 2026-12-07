package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func startTelemetry(ctx context.Context, endpoint string) func() {
	collector, invalid := newClient(endpoint, http.DefaultClient)
	if invalid != nil {
		return func() {}
	}
	// Export failures must not expose exporter diagnostics or change a CLI result.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {}))
	traces, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(collector.origin.String()+"/v1/traces"),
		otlptracehttp.WithHTTPClient(&collector.http))
	if err != nil {
		return func() {}
	}
	metrics, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpointURL(collector.origin.String()+"/v1/metrics"),
		otlpmetrichttp.WithHTTPClient(&collector.http))
	if err != nil {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		_ = traces.Shutdown(cancelled)
		return func() {}
	}
	res := resource.NewSchemaless(attribute.String("service.name", "slack-agent-cli"))
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(traces))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metrics)))
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	return func() {
		deadline, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var wait sync.WaitGroup
		wait.Go(func() { _ = tp.Shutdown(deadline) })
		wait.Go(func() { _ = mp.Shutdown(deadline) })
		wait.Wait()
	}
}

func observeOperation(ctx context.Context, args []string) (context.Context, func(int)) {
	started := time.Now()
	ctx, span := otel.Tracer("coord.cli").Start(ctx, "coord.cli")
	meter := otel.Meter("coord.cli")
	duration, durationErr := meter.Float64Histogram("coord.operation.duration", metric.WithUnit("s"))
	count, countErr := meter.Int64Counter("coord.operation.total")
	operation := operationLabel(args)
	return ctx, func(exit int) {
		outcome := "success"
		if exit != 0 {
			outcome = "error"
		}
		values := []attribute.KeyValue{
			attribute.String("component", "cli"), attribute.String("operation", operation),
			attribute.String("outcome", outcome),
		}
		span.SetAttributes(values...)
		span.End()
		if errors.Join(durationErr, countErr) == nil {
			options := metric.WithAttributes(values...)
			duration.Record(ctx, time.Since(started).Seconds(), options)
			count.Add(ctx, 1, options)
		}
	}
}

func operationLabel(args []string) string {
	if len(args) == 1 && args[0] == "version" {
		return "version"
	}
	if len(args) < 2 {
		return "invalid"
	}
	action := args[0] + " " + args[1]
	if _, ok := operations[action]; ok || action == "auth start" || action == "auth finish" {
		return strings.ReplaceAll(action, " ", ".")
	}
	return "invalid"
}
