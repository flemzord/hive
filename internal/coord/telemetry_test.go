package coord

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestBrowserTelemetryRecordsMeasuredDuration(t *testing.T) {
	recorded := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorded))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	meter := mp.Meter("test")
	count, _ := meter.Int64Counter("test.count")
	duration, _ := meter.Float64Histogram("test.duration")
	instrument := &Telemetry{tracer: tp.Tracer("test"), count: count, duration: duration}
	instrument.RecordBrowser(t.Context(), "copy_timeline", "local_error", 125*time.Millisecond)
	spans := recorded.Ended()
	if len(spans) != 1 || spans[0].Name() != "coord.browser" ||
		spans[0].EndTime().Sub(spans[0].StartTime()) != 125*time.Millisecond {
		t.Fatal("expected browser span with the measured duration")
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	foundCount, foundDuration := false, false
	for _, scope := range data.ScopeMetrics {
		for _, measure := range scope.Metrics {
			switch values := measure.Data.(type) {
			case metricdata.Sum[int64]:
				foundCount = len(values.DataPoints) == 1 && values.DataPoints[0].Value == 1
			case metricdata.Histogram[float64]:
				foundDuration = len(values.DataPoints) == 1 && values.DataPoints[0].Sum == 0.125
			}
		}
	}
	if !foundCount || !foundDuration {
		t.Fatal("expected browser count and measured duration")
	}
}

func TestTelemetryRecordsRouteWithoutRequestData(t *testing.T) {
	recorded := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorded))
	mp := sdkmetric.NewMeterProvider()
	meter := mp.Meter("test")
	count, _ := meter.Int64Counter("test.count")
	duration, _ := meter.Float64Histogram("test.duration")
	instrument := &Telemetry{tracer: tp.Tracer("test"), count: count, duration: duration}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/threads/{id}/entries", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	r := httptest.NewRequest(http.MethodPost, "/v1/threads/fixture-id/entries?note=fixture-query",
		strings.NewReader("fixture-body"))
	r.Header.Set("Authorization", "Bearer fixture-credential")
	instrument.HTTP(mux).ServeHTTP(httptest.NewRecorder(), r)
	spans := recorded.Ended()
	if len(spans) != 1 || !slices.ContainsFunc(spans[0].Attributes(), func(a attribute.KeyValue) bool {
		return string(a.Key) == "operation" && a.Value.AsString() == "POST /v1/threads/{id}/entries"
	}) {
		t.Fatal("expected a safe operation identifier for the route")
	}
	for _, attribute := range spans[0].Attributes() {
		if strings.Contains(attribute.Value.Emit(), "fixture-") {
			t.Fatal("trace contains a request-specific fixture value")
		}
	}
}

func TestStorageTelemetryClassifiesFailureWithoutErrorText(t *testing.T) {
	recorded := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorded))
	meter := sdkmetric.NewMeterProvider().Meter("test")
	count, _ := meter.Int64Counter("test.count")
	duration, _ := meter.Float64Histogram("test.duration")
	instrument := &Telemetry{tracer: tp.Tracer("test"), count: count, duration: duration}
	instrument.Storage(t.Context(), "acquire", time.Millisecond, fmt.Errorf("private location: %w", context.DeadlineExceeded))
	spans := recorded.Ended()
	if len(spans) != 1 || spans[0].Name() != "coord.sqlite" {
		t.Fatal("expected a storage span")
	}
	if !slices.Contains(spans[0].Attributes(), attribute.String("outcome", "timeout")) {
		t.Fatal("expected a bounded timeout outcome")
	}
	for _, attr := range spans[0].Attributes() {
		if strings.Contains(attr.Value.Emit(), "private location") {
			t.Fatal("trace exposes the storage error text")
		}
	}
}
