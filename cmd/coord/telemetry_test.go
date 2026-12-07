package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestTelemetryRecordsFixedLabelsWithoutInput(t *testing.T) {
	record := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(record))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	oldTracer, oldMeter := otel.GetTracerProvider(), otel.GetMeterProvider()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	t.Cleanup(func() {
		otel.SetTracerProvider(oldTracer)
		otel.SetMeterProvider(oldMeter)
	})
	const privateValue = "input-for-test-only"
	_, _, _ = invoke(t, http.DefaultClient, testCLIEnv{}, "", "entries", "post", "--unknown", privateValue)
	spans := record.Ended()
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	if len(spans) != 1 || spans[0].Name() != "coord.cli" || len(metrics.ScopeMetrics) == 0 {
		t.Fatalf("span count %d and meter scope count %d", len(spans), len(metrics.ScopeMetrics))
	}
	labels := fmt.Sprint(spans[0].Attributes(), metrics)
	if !strings.Contains(labels, "entries.post") || !strings.Contains(labels, "error") || strings.Contains(labels, privateValue) {
		t.Fatal("telemetry lacks expected labels or contains user input")
	}
}
