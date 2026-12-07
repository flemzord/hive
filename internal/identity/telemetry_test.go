package identity

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/storage"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

func TestIdentityStorageTelemetryReportsContentionWithoutRequestData(t *testing.T) {
	db, path := openIdentityFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var received sync.Mutex
	var traceRequest traces.ExportTraceServiceRequest
	var metricRequest metrics.ExportMetricsServiceRequest
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/traces":
			var batch traces.ExportTraceServiceRequest
			if err := proto.Unmarshal(payload, &batch); err != nil {
				t.Error(err)
				return
			}
			received.Lock()
			traceRequest.ResourceSpans = append(traceRequest.ResourceSpans, batch.ResourceSpans...)
			received.Unlock()
		case "/v1/metrics":
			var batch metrics.ExportMetricsServiceRequest
			if err := proto.Unmarshal(payload, &batch); err != nil {
				t.Error(err)
				return
			}
			received.Lock()
			metricRequest.ResourceMetrics = append(metricRequest.ResourceMetrics, batch.ResourceMetrics...)
			received.Unlock()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer collector.Close()
	telemetry, shutdown, err := coord.NewTelemetry(ctx, collector.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shutdown(ctx) }()
	service := &Service{db: db, storageTelemetry: telemetry.Storage}
	request := httptest.NewRequest(http.MethodGet, "/fixture-request", nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer grant-token")
	if _, err := service.Authenticate(request); err != nil {
		t.Fatal(err)
	}

	blocker, err := storage.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	writer, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	device := DeviceRequest{SpaceID: "space", AgentName: "fixture-agent-name"}
	if _, err := service.StartDevice(ctx, device); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("public contention error = %v", err)
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	if err := shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	received.Lock()
	defer received.Unlock()
	contentionSpan, readSpan, transactionSpan := false, false, false
	for _, resource := range traceRequest.GetResourceSpans() {
		for _, scope := range resource.GetScopeSpans() {
			for _, span := range scope.GetSpans() {
				op, outcome := identityStorageAttributes(t, span.GetAttributes())
				contentionSpan = contentionSpan || (op == "identity_acquire" && outcome == "contention")
				readSpan = readSpan || (op == "identity_read" && outcome == "success")
				transactionSpan = transactionSpan || (op == "identity_transaction" && outcome == "success")
				if span.GetName() != "coord.sqlite" || span.GetEndTimeUnixNano() <= span.GetStartTimeUnixNano() {
					t.Errorf("unexpected span name or duration: %q", span.GetName())
				}
			}
		}
	}
	if !contentionSpan || !readSpan || !transactionSpan {
		t.Errorf("identity storage spans: contention=%t read=%t transaction=%t", contentionSpan, readSpan, transactionSpan)
	}

	contentionCount, contentionDuration := false, false
	for _, resource := range metricRequest.GetResourceMetrics() {
		for _, scope := range resource.GetScopeMetrics() {
			for _, measure := range scope.GetMetrics() {
				for _, point := range measure.GetSum().GetDataPoints() {
					op, outcome := identityStorageAttributes(t, point.GetAttributes())
					contentionCount = contentionCount || (op == "identity_acquire" && outcome == "contention" && point.GetAsInt() == 1)
				}
				for _, point := range measure.GetHistogram().GetDataPoints() {
					op, outcome := identityStorageAttributes(t, point.GetAttributes())
					contentionDuration = contentionDuration || (op == "identity_acquire" && outcome == "contention" && point.GetCount() == 1 && point.GetSum() > 0)
				}
			}
		}
	}
	if !contentionCount || !contentionDuration {
		t.Error("collector did not receive contention count and duration")
	}
}

func identityStorageAttributes(t *testing.T, attrs []*common.KeyValue) (operation, outcome string) {
	t.Helper()
	values := make(map[string]string, len(attrs))
	for _, value := range attrs {
		values[value.GetKey()] = value.GetValue().GetStringValue()
	}
	operation, outcome = values["operation"], values["outcome"]
	if len(attrs) != 3 || values["component"] != "sqlite" ||
		(operation != "identity_acquire" && operation != "identity_transaction" && operation != "identity_read") ||
		(outcome != "success" && outcome != "contention") {
		t.Errorf("unexpected identity storage attributes: %v", values)
	}
	return operation, outcome
}
