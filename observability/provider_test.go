package observability

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestNormalizeEndpoint 验证 OTLP 地址校验和 traces 路径补齐。
func TestNormalizeEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://localhost:3000/api/public/otel":                "http://localhost:3000/api/public/otel/v1/traces",
		"http://localhost:3000/api/public/otel/":               "http://localhost:3000/api/public/otel/v1/traces",
		"https://cloud.langfuse.com/api/public/otel/v1/traces": "https://cloud.langfuse.com/api/public/otel/v1/traces",
		"http://localhost:4318":                                "http://localhost:4318/v1/traces",
	}
	for input, want := range cases {
		t.Run(input, func(t *testing.T) {
			got, err := normalizeEndpoint(input)
			if err != nil {
				t.Fatalf("normalizeEndpoint() error = %v", err)
			}
			if got != want {
				t.Fatalf("normalizeEndpoint() = %q, want %q", got, want)
			}
		})
	}
}

// TestNormalizeEndpointRejectsInvalidURL 验证非法 OTLP 地址返回错误。
func TestNormalizeEndpointRejectsInvalidURL(t *testing.T) {
	cases := []string{
		"",
		"localhost:3000",
		"ftp://localhost:3000/api/public/otel",
		"http://localhost:3000/api/public/otel?token=secret",
	}
	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			if _, err := normalizeEndpoint(input); err == nil {
				t.Fatalf("normalizeEndpoint(%q) error = nil", input)
			}
		})
	}
}

// TestNewExportsToLangfuseOTLPEndpoint 验证 Provider 使用 Langfuse traces
// 路径、Basic 认证和 ingestion 版本头发送 OTLP 请求。
func TestNewExportsToLangfuseOTLPEndpoint(t *testing.T) {
	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		request *http.Request,
	) {
		requests <- request
		writer.Header().Set("Content-Type", "application/x-protobuf")
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	provider, err := New(ctx, Config{
		Endpoint:       server.URL + "/api/public/otel",
		PublicKey:      "pk-lf-test",
		SecretKey:      "sk-lf-test",
		ServiceName:    "egent-test",
		CaptureContent: true,
		SampleRatio:    1,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() {
		_ = provider.Shutdown(context.Background())
	}()

	_, span := provider.tracerProvider.Tracer("test").Start(ctx, "export test")
	span.End()
	if err := provider.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush() error = %v", err)
	}

	select {
	case request := <-requests:
		if request.URL.Path != "/api/public/otel/v1/traces" {
			t.Fatalf("request path = %q", request.URL.Path)
		}
		wantAuthorization := "Basic " + base64.StdEncoding.EncodeToString(
			[]byte("pk-lf-test:sk-lf-test"),
		)
		if got := request.Header.Get("Authorization"); got != wantAuthorization {
			t.Fatalf("Authorization = %q, want %q", got, wantAuthorization)
		}
		if got := request.Header.Get("x-langfuse-ingestion-version"); got != "4" {
			t.Fatalf("ingestion version = %q, want 4", got)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for OTLP request")
	}
}
