package config

import "testing"

// TestLoadObservabilityConfigResolution 验证链路追踪配置的三层来源与两条额外
// 规则：非法值拒绝、Langfuse 密钥必须成对。
//
// 采样率、端点、密钥、服务名、内容采集是同一次加载里一起生效的字段，拆成四个
// 测试会让「默认值—覆盖—拒绝」这条链断成四段，也看不到「只给半个密钥仍然
// 报错」这类跨字段规则所处的位置。
func TestLoadObservabilityConfigResolution(t *testing.T) {
	// 一层：未配置时保持关闭，端点与采样率取默认值。
	clearObservabilityEnvironment(t)
	got, err := loadObservabilityConfig(fileObservabilitySettings{})
	if err != nil {
		t.Fatalf("loadObservabilityConfig(fileObservabilitySettings{}) error = %v", err)
	}
	assertObservability(t, got, Observability{
		Endpoint:    "http://localhost:3377/api/public/otel",
		ServiceName: "egent",
		SampleRatio: 1,
	})

	// 二层：环境变量整体覆盖。
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TRACE_ENABLED", "true")
	t.Setenv("EGENT_TRACE_OTLP_ENDPOINT", "http://langfuse.internal:3000/api/public/otel")
	t.Setenv("EGENT_TRACE_PUBLIC_KEY", "pk-lf-test")
	t.Setenv("EGENT_TRACE_SECRET_KEY", "sk-lf-test")
	t.Setenv("EGENT_TRACE_SERVICE_NAME", "egent-test")
	t.Setenv("EGENT_TRACE_CAPTURE_CONTENT", "true")
	t.Setenv("EGENT_TRACE_SAMPLE_RATE", "0.25")
	got, err = loadObservabilityConfig(fileObservabilitySettings{})
	if err != nil {
		t.Fatalf("loadObservabilityConfig(fileObservabilitySettings{}) error = %v", err)
	}
	assertObservability(t, got, Observability{
		Enabled:        true,
		Endpoint:       "http://langfuse.internal:3000/api/public/otel",
		PublicKey:      "pk-lf-test",
		SecretKey:      "sk-lf-test",
		ServiceName:    "egent-test",
		CaptureContent: true,
		SampleRatio:    0.25,
	})

	// 三层：非法值拒绝。
	for name, value := range map[string]string{
		"EGENT_TRACE_ENABLED":         "sometimes",
		"EGENT_TRACE_CAPTURE_CONTENT": "yes-please",
		"EGENT_TRACE_SAMPLE_RATE":     "1.1",
	} {
		t.Run(name, func(t *testing.T) {
			clearObservabilityEnvironment(t)
			t.Setenv(name, value)
			if _, err := loadObservabilityConfig(fileObservabilitySettings{}); err == nil {
				t.Fatalf(
					"loadObservabilityConfig(fileObservabilitySettings{}) error = nil for %s=%s",
					name,
					value,
				)
			}
		})
	}

	// 四层：跨字段规则——只给公开密钥算配置不完整。
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TRACE_PUBLIC_KEY", "pk-lf-test")
	if _, err := loadObservabilityConfig(fileObservabilitySettings{}); err == nil {
		t.Fatal("loadObservabilityConfig(fileObservabilitySettings{}) error = nil with only public key")
	}
}

// assertObservability 逐字段比对追踪配置，失败信息带上字段名。
func assertObservability(t *testing.T, got Observability, want Observability) {
	t.Helper()
	if got.Enabled != want.Enabled {
		t.Fatalf("Enabled = %t, want %t", got.Enabled, want.Enabled)
	}
	if got.Endpoint != want.Endpoint {
		t.Fatalf("Endpoint = %q, want %q", got.Endpoint, want.Endpoint)
	}
	if got.PublicKey != want.PublicKey || got.SecretKey != want.SecretKey {
		t.Fatalf(
			"keys = %q/%q, want %q/%q",
			got.PublicKey,
			got.SecretKey,
			want.PublicKey,
			want.SecretKey,
		)
	}
	if got.ServiceName != want.ServiceName {
		t.Fatalf("ServiceName = %q, want %q", got.ServiceName, want.ServiceName)
	}
	if got.CaptureContent != want.CaptureContent {
		t.Fatalf("CaptureContent = %t, want %t", got.CaptureContent, want.CaptureContent)
	}
	if got.SampleRatio != want.SampleRatio {
		t.Fatalf("SampleRatio = %v, want %v", got.SampleRatio, want.SampleRatio)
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
