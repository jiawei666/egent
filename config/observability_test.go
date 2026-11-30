package config

import "testing"

// TestLoadObservabilityConfigDefaults 验证链路追踪未配置时保持关闭。
func TestLoadObservabilityConfigDefaults(t *testing.T) {
	clearObservabilityEnvironment(t)

	got, err := loadObservabilityConfig(fileObservabilitySettings{})
	if err != nil {
		t.Fatalf("loadObservabilityConfig(fileObservabilitySettings{}) error = %v", err)
	}
	if got.Enabled {
		t.Fatal("Enabled = true, want false")
	}
	if got.Endpoint != "http://localhost:3377/api/public/otel" {
		t.Fatalf("Endpoint = %q", got.Endpoint)
	}
	if got.ServiceName != "egent" {
		t.Fatalf("ServiceName = %q, want egent", got.ServiceName)
	}
	if got.CaptureContent {
		t.Fatal("CaptureContent = true, want false")
	}
	if got.SampleRatio != 1 {
		t.Fatalf("SampleRatio = %v, want 1", got.SampleRatio)
	}
}

// TestLoadObservabilityConfigOverrides 验证链路追踪环境变量覆盖默认值。
func TestLoadObservabilityConfigOverrides(t *testing.T) {
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TRACE_ENABLED", "true")
	t.Setenv("EGENT_TRACE_OTLP_ENDPOINT", "http://langfuse.internal:3000/api/public/otel")
	t.Setenv("EGENT_TRACE_PUBLIC_KEY", "pk-lf-test")
	t.Setenv("EGENT_TRACE_SECRET_KEY", "sk-lf-test")
	t.Setenv("EGENT_TRACE_SERVICE_NAME", "egent-test")
	t.Setenv("EGENT_TRACE_CAPTURE_CONTENT", "true")
	t.Setenv("EGENT_TRACE_SAMPLE_RATE", "0.25")

	got, err := loadObservabilityConfig(fileObservabilitySettings{})
	if err != nil {
		t.Fatalf("loadObservabilityConfig(fileObservabilitySettings{}) error = %v", err)
	}
	if !got.Enabled {
		t.Fatal("Enabled = false, want true")
	}
	if got.Endpoint != "http://langfuse.internal:3000/api/public/otel" {
		t.Fatalf("Endpoint = %q", got.Endpoint)
	}
	if got.PublicKey != "pk-lf-test" || got.SecretKey != "sk-lf-test" {
		t.Fatalf(
			"keys = %q/%q, want pk-lf-test/sk-lf-test",
			got.PublicKey,
			got.SecretKey,
		)
	}
	if got.ServiceName != "egent-test" {
		t.Fatalf("ServiceName = %q, want egent-test", got.ServiceName)
	}
	if !got.CaptureContent {
		t.Fatal("CaptureContent = false, want true")
	}
	if got.SampleRatio != 0.25 {
		t.Fatalf("SampleRatio = %v, want 0.25", got.SampleRatio)
	}
}

// TestLoadObservabilityConfigRejectsInvalidValues 验证非法追踪配置返回错误。
func TestLoadObservabilityConfigRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"EGENT_TRACE_ENABLED":         "sometimes",
		"EGENT_TRACE_CAPTURE_CONTENT": "yes-please",
		"EGENT_TRACE_SAMPLE_RATE":     "1.1",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			clearObservabilityEnvironment(t)
			t.Setenv(name, value)
			if _, err := loadObservabilityConfig(fileObservabilitySettings{}); err == nil {
				t.Fatalf("loadObservabilityConfig(fileObservabilitySettings{}) error = nil for %s=%s", name, value)
			}
		})
	}
}

// TestLoadObservabilityConfigRequiresCredentialPair 验证 Langfuse 密钥必须成对配置。
func TestLoadObservabilityConfigRequiresCredentialPair(t *testing.T) {
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TRACE_PUBLIC_KEY", "pk-lf-test")
	if _, err := loadObservabilityConfig(fileObservabilitySettings{}); err == nil {
		t.Fatal("loadObservabilityConfig(fileObservabilitySettings{}) error = nil with only public key")
	}
}

// clearObservabilityEnvironment 清理测试涉及的追踪环境变量。
func clearObservabilityEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"EGENT_TRACE_ENABLED",
		"EGENT_TRACE_OTLP_ENDPOINT",
		"EGENT_TRACE_PUBLIC_KEY",
		"EGENT_TRACE_SECRET_KEY",
		"EGENT_TRACE_SERVICE_NAME",
		"EGENT_TRACE_CAPTURE_CONTENT",
		"EGENT_TRACE_SAMPLE_RATE",
	} {
		t.Setenv(name, "")
	}
}
