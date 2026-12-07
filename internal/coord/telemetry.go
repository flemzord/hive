package coord

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type Telemetry struct {
	tracer   trace.Tracer
	duration metric.Float64Histogram
	count    metric.Int64Counter
}

func NewTelemetry(ctx context.Context, endpoint string) (*Telemetry, func(context.Context) error, error) {
	res := resource.NewSchemaless(attribute.String("service.name", "slack-agent"))
	traceOptions := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	metricOptions := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if endpoint != "" {
		client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		traces, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint+"/v1/traces"), otlptracehttp.WithHTTPClient(client))
		if err != nil {
			return nil, nil, errors.New("initialisation de l’export de traces impossible")
		}
		metrics, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(endpoint+"/v1/metrics"), otlpmetrichttp.WithHTTPClient(client))
		if err != nil {
			_ = traces.Shutdown(ctx)
			return nil, nil, errors.New("initialisation de l’export de métriques impossible")
		}
		traceOptions = append(traceOptions, sdktrace.WithBatcher(traces))
		metricOptions = append(metricOptions, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metrics)))
	}
	tp, mp := sdktrace.NewTracerProvider(traceOptions...), sdkmetric.NewMeterProvider(metricOptions...)
	meter := mp.Meter("coord")
	duration, _ := meter.Float64Histogram("coord.operation.duration", metric.WithUnit("s"))
	count, _ := meter.Int64Counter("coord.operation.total")
	t := &Telemetry{tracer: tp.Tracer("coord"), duration: duration, count: count}
	return t, func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

type responseStatus struct {
	http.ResponseWriter
	status int
}

func (w *responseStatus) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (t *Telemetry) HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		component := "web"
		if len(r.URL.Path) >= 4 && r.URL.Path[:4] == "/v1/" {
			component = "api"
		}
		ctx, span := t.tracer.Start(r.Context(), "coord."+component)
		defer span.End()
		status := &responseStatus{ResponseWriter: w}
		request := r.WithContext(ctx)
		next.ServeHTTP(status, request)
		outcome := "2xx"
		if status.status >= 300 {
			outcome = strconv.Itoa(status.status/100) + "xx"
		}
		values := []attribute.KeyValue{
			attribute.String("component", component), attribute.String("outcome", outcome),
			attribute.String("operation", cmp.Or(request.Pattern, "unmatched")),
		}
		span.SetAttributes(values...)
		t.observe(ctx, start, values)
	})
}

// RecordBrowser receives only validated operation, outcome and duration fields.
func (t *Telemetry) RecordBrowser(ctx context.Context, operation, outcome string, duration time.Duration) {
	end := time.Now()
	start := end.Add(-duration)
	values := []attribute.KeyValue{
		attribute.String("component", "browser"),
		attribute.String("operation", operation),
		attribute.String("outcome", outcome),
	}
	ctx, span := t.tracer.Start(ctx, "coord.browser", trace.WithNewRoot(), trace.WithTimestamp(start), trace.WithAttributes(values...))
	t.observeDuration(ctx, duration, values)
	span.End(trace.WithTimestamp(end))
}

type querySpanKey struct{}

func (t *Telemetry) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	ctx, span := t.tracer.Start(ctx, "coord.postgresql")
	return context.WithValue(ctx, querySpanKey{}, querySpan{span, time.Now()})
}

type querySpan struct {
	trace.Span
	start time.Time
}

func (t *Telemetry) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	query, ok := ctx.Value(querySpanKey{}).(querySpan)
	if !ok {
		return
	}
	outcome := "success"
	if data.Err != nil {
		outcome = "error"
	}
	values := []attribute.KeyValue{attribute.String("component", "postgresql"), attribute.String("outcome", outcome)}
	query.SetAttributes(values...)
	t.observe(ctx, query.start, values)
	query.End()
}

func (t *Telemetry) observe(ctx context.Context, start time.Time, values []attribute.KeyValue) {
	t.observeDuration(ctx, time.Since(start), values)
}

func (t *Telemetry) observeDuration(ctx context.Context, duration time.Duration, values []attribute.KeyValue) {
	opt := metric.WithAttributes(values...)
	t.duration.Record(ctx, duration.Seconds(), opt)
	t.count.Add(ctx, 1, opt)
}
