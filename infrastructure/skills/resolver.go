package skills

import (
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
)

// Resolver 按会话工作目录解析技能目录。
//
// 会话可以在启动目录之外创建，项目级技能要和 AGENTS.md 一样跟随会话目录，
// 而不是固定在启动目录。扫描结果按目录缓存：技能集合在进程内保持稳定，
// 同一目录的清单注入和正文加载共用一个目录，不重复读盘。
type Resolver struct {
	// fallbackDirectory 是调用方没有提供工作目录时使用的目录。
	fallbackDirectory string
	// homeDirectory 是用户级技能根目录的父目录，为空时跳过用户级技能。
	homeDirectory string
	// mu 保护 byDirectory 的并发读写。
	mu sync.RWMutex
	// byDirectory 按规范后的绝对目录缓存扫描结果。
	byDirectory map[string]*Catalog
}

// NewResolver 创建按工作目录解析技能的解析器。
//
// options.WorkingDirectory 是缺省目录，通常在进程启动时确定。
func NewResolver(options Options) *Resolver {
	return &Resolver{
		fallbackDirectory: strings.TrimSpace(options.WorkingDirectory),
		homeDirectory:     strings.TrimSpace(options.HomeDirectory),
		byDirectory:       make(map[string]*Catalog),
	}
}

// Catalog 返回该工作目录下可用的技能。
//
// 目录为空时回退到解析器的缺省目录；目录无法解析时记录告警并返回空目录，
// 让调用方不必为可选功能增加分支。
func (r *Resolver) Catalog(workingDirectory string) *Catalog {
	if r == nil {
		return nil
	}
	key := canonicalDirectory(workingDirectory)
	if key == "" {
		key = canonicalDirectory(r.fallbackDirectory)
	}

	r.mu.RLock()
	cached, ok := r.byDirectory[key]
	r.mu.RUnlock()
	if ok {
		return cached
	}

	catalog, err := Load(Options{WorkingDirectory: key, HomeDirectory: r.homeDirectory})
	if err != nil {
		slog.Warn("resolve skills for directory", "directory", key, "error", err)
		catalog = emptyCatalog()
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// 并发请求同一目录时只保留先写入的结果，后来的请求复用同一份扫描。
	if existing, ok := r.byDirectory[key]; ok {
		return existing
	}
	r.byDirectory[key] = catalog
	return catalog
}

// emptyCatalog 返回没有技能的目录，供目录不可用时替代扫描结果。
func emptyCatalog() *Catalog {
	return &Catalog{byName: make(map[string]Skill)}
}

// canonicalDirectory 把工作目录规范成缓存键。
//
// 相对路径按进程当前目录解析，避免同一目录因写法不同重复扫描。
func canonicalDirectory(directory string) string {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return ""
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return filepath.Clean(directory)
	}
	return filepath.Clean(absolute)
}
