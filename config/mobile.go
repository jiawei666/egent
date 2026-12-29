package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// LegacyMobileEndpoint 供没有本地隧道配置的手动网关兼容旧入口。
const LegacyMobileEndpoint = "https://egent-api.yuanjiawei.me"

// LoadMobile 只加载手机访问设置，不创建配置模板，也不要求提供模型凭据。
func LoadMobile(version string) (Mobile, error) {
	path, err := ConfigFile()
	if err != nil {
		return Mobile{}, err
	}
	settings, _, err := loadSettings(version, path, false)
	if err != nil {
		return Mobile{}, err
	}
	return settings.mobile(), nil
}

func (s fileSettings) mobile() Mobile {
	if s.Mobile == nil {
		s.Mobile = &fileMobileSettings{}
	}
	return Mobile{
		Name:         pickString(env("EGENT_MOBILE_NAME", ""), s.Mobile.Name, ""),
		Endpoint:     pickString(env("EGENT_MOBILE_ENDPOINT", ""), s.Mobile.Endpoint, ""),
		TunnelConfig: pickString(env("EGENT_MOBILE_TUNNEL_CONFIG", ""), s.Mobile.TunnelConfig, ""),
	}
}

// 系统主机名可能包含很长的域名后缀。自动取名时只保留配对协议能显示的部分。
func defaultMobileName(host string) string {
	name := []rune(strings.TrimSpace(host))
	if len(name) == 0 || !utf8.ValidString(host) || strings.IndexFunc(string(name), func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return "Egent"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return strings.TrimSpace(string(name))
}

// Resolve 在启动手机访问时补全默认值，按网关端口确定唯一公开入口。
func (m Mobile) Resolve(port int) (Mobile, error) {
	m.Name = strings.TrimSpace(m.Name)
	m.Endpoint = strings.TrimSpace(m.Endpoint)
	useDefaults := m.Name == "" && m.Endpoint == ""
	if m.Name == "" {
		host, err := os.Hostname()
		if err != nil {
			return Mobile{}, fmt.Errorf("mobile.name: %w", err)
		}
		m.Name = defaultMobileName(host)
	}
	if m.Name == "" || !utf8.ValidString(m.Name) || utf8.RuneCountInString(m.Name) > 64 ||
		strings.IndexFunc(m.Name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return Mobile{}, fmt.Errorf("mobile.name 须为 1 到 64 个可打印字符")
	}

	path := strings.TrimSpace(m.TunnelConfig)
	defaultPath := path == ""
	if defaultPath {
		path = "~/.cloudflared/egent-mobile.yml"
	}
	path = expandUserPath(path)
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		return Mobile{}, fmt.Errorf("mobile.tunnel_config 无法展开用户主目录")
	}
	var err error
	m.TunnelConfig, err = filepath.Abs(path)
	if err != nil {
		return Mobile{}, fmt.Errorf("mobile.tunnel_config: %w", err)
	}
	if m.Endpoint != "" {
		m.Endpoint, err = mobileEndpoint(m.Endpoint)
	} else {
		m.Endpoint, err = tunnelEndpoint(m.TunnelConfig, port)
		if errors.Is(err, os.ErrNotExist) && defaultPath {
			m.Endpoint, err = LegacyMobileEndpoint, nil
		}
	}
	if err != nil {
		return Mobile{}, err
	}
	m.LegacyQR = useDefaults && m.Endpoint == LegacyMobileEndpoint
	return m, nil
}

var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
var numericLabel = regexp.MustCompile(`^([0-9]+|0[xX][a-fA-F0-9]*)$`)

// 直接校验原始字符，避免 URL 解码或大小写转换把非法字符变成合法域名。
func mobileEndpoint(raw string) (string, error) {
	scheme, host, ok := strings.Cut(raw, "://")
	invalid := errors.New("mobile.endpoint 须为 https:// 加 ASCII 多段域名，不含凭据、端口、路径、查询或片段")
	if !ok || !strings.EqualFold(scheme, "https") || len(scheme) != len("https") || len(host) > 253 {
		return "", invalid
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", invalid
	}
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return "", invalid
		}
	}
	// 排除数字顶级域，避免客户端将简写 IPv4 地址解析成回环地址。
	if numericLabel.MatchString(labels[len(labels)-1]) {
		return "", invalid
	}
	return "https://" + strings.ToLower(host), nil
}

func tunnelEndpoint(path string, port int) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("mobile.tunnel_config: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("mobile.tunnel_config %s 必须是普通文件", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("mobile.tunnel_config: %w", err)
	}
	defer file.Close()
	var tunnel struct {
		Ingress []struct {
			Hostname string `yaml:"hostname"`
			Service  string `yaml:"service"`
			Path     string `yaml:"path"`
		} `yaml:"ingress"`
	}
	decoder := yaml.NewDecoder(file)
	if err := decoder.Decode(&tunnel); err != nil {
		return "", fmt.Errorf("解析 mobile.tunnel_config %s 失败: %w", path, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("mobile.tunnel_config %s 只允许一份 YAML 文档", path)
	}
	service := fmt.Sprintf("http://127.0.0.1:%d", port)
	var endpoint string
	for _, rule := range tunnel.Ingress {
		if rule.Service != service || rule.Path != "" || rule.Hostname == "" || strings.Contains(rule.Hostname, "*") {
			continue
		}
		candidate, err := mobileEndpoint("https://" + rule.Hostname)
		if err != nil {
			return "", fmt.Errorf("%s 的 ingress.hostname 无效: %w", path, err)
		}
		if endpoint != "" && endpoint != candidate {
			return "", fmt.Errorf("%s 中多个域名指向 %s，请指定 mobile.endpoint", path, service)
		}
		endpoint = candidate
	}
	if endpoint == "" {
		return "", fmt.Errorf("%s 中没有指向 %s 的无路径限制、非通配符域名，请指定 mobile.endpoint", path, service)
	}
	return endpoint, nil
}
