package tools

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

//go:embed default_workbench_skill.md
var defaultWorkbenchSkillMD string

const maxRemoteSkillBytes = 512 * 1024 // 512 KB cap for SKILL.md

var validSkillName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

var allowedSkillHosts = map[string]bool{
	"raw.githubusercontent.com":  true,
	"github.com":                 true,
	"gist.githubusercontent.com": true,
}

// SkillMeta tracks installation metadata and enable/disable state in registry.json.
type SkillMeta struct {
	Enabled     bool   `json:"enabled"`
	SourceURL   string `json:"sourceUrl,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	InstalledAt string `json:"installedAt,omitempty"`
	BuiltIn     bool   `json:"builtIn,omitempty"`
}

// SkillInfo is returned when listing local skills.
type SkillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	BuiltIn     bool   `json:"builtIn,omitempty"`
	SourceURL   string `json:"sourceUrl,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	Path        string `json:"path"`
}

// RemoteSkillPreview holds fetched remote SKILL.md metadata before user confirmation.
type RemoteSkillPreview struct {
	OK          bool   `json:"ok"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	ResolvedURL string `json:"resolvedUrl,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Content     string `json:"content,omitempty"`
	Error       string `json:"error,omitempty"`
}

func jsonTextResult(v any) mcp.CallToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcp.ErrorResult(fmt.Sprintf("JSON 序列化失败: %v", err))
	}
	return mcp.TextResult(string(b))
}

// SkillsDir returns the local directory storing unified plugin skills (~/.local/share/workbench/skills).
func SkillsDir(cfg *config.AppConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.RootDir) != "" {
		return filepath.Join(cfg.RootDir, "skills")
	}
	return filepath.Join(config.DefaultRuntimeDir(), "skills")
}

func skillRegistryPath(cfg *config.AppConfig) string {
	return filepath.Join(SkillsDir(cfg), "registry.json")
}

func loadSkillRegistry(cfg *config.AppConfig) map[string]SkillMeta {
	reg := map[string]SkillMeta{}
	raw, err := os.ReadFile(skillRegistryPath(cfg))
	if err != nil {
		return reg
	}
	_ = json.Unmarshal(raw, &reg)
	if reg == nil {
		return map[string]SkillMeta{}
	}
	return reg
}

func saveSkillRegistry(cfg *config.AppConfig, reg map[string]SkillMeta) error {
	dir := SkillsDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := skillRegistryPath(cfg) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, skillRegistryPath(cfg))
}

// EnsureDefaultSkills seeds the built-in Workbench plugin skill on first initialization
// so users get a working skill set out of the box without polluting Gemini's own skill store.
func EnsureDefaultSkills(cfg *config.AppConfig) {
	if cfg == nil || strings.TrimSpace(defaultWorkbenchSkillMD) == "" {
		return
	}
	if _, err := os.Stat(skillRegistryPath(cfg)); err == nil {
		return
	}
	skillDir := filepath.Join(SkillsDir(cfg), "workbench")
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if _, err := os.Stat(skillFile); err == nil {
		return
	}
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return
	}
	if err := os.WriteFile(skillFile, []byte(defaultWorkbenchSkillMD), 0o600); err != nil {
		return
	}
	sum := sha256.Sum256([]byte(defaultWorkbenchSkillMD))
	reg := loadSkillRegistry(cfg)
	reg["workbench"] = SkillMeta{
		Enabled:     true,
		SHA256:      hex.EncodeToString(sum[:]),
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		BuiltIn:     true,
	}
	_ = saveSkillRegistry(cfg, reg)
}

// EnabledSkillIndexSummary builds a compact, zero-pollution index of enabled plugin skills
// for dynamic injection into the MCP tool description.
func EnabledSkillIndexSummary(cfg *config.AppConfig) string {
	EnsureDefaultSkills(cfg)
	skills, err := ListLocalSkills(cfg, false)
	if err != nil || len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(" [插件内置技能集合（命中对应场景时请先调用 skill_read 读取完整指令，不污染客户端自身列表）：")
	for i, s := range skills {
		if i > 0 {
			b.WriteString("；")
		}
		desc := strings.TrimSpace(s.Description)
		if runes := []rune(desc); len(runes) > 80 {
			desc = string(runes[:80]) + "..."
		}
		if desc != "" {
			b.WriteString(s.Name + "(" + desc + ")")
		} else {
			b.WriteString(s.Name)
		}
		if i >= 11 {
			b.WriteString(" 等")
			break
		}
	}
	b.WriteString("]")
	return b.String()
}

func sanitizeSkillName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !validSkillName.MatchString(name) || strings.Contains(name, "..") {
		return "", fmt.Errorf("无效的 Skill 名称 %q（仅允许字母、数字、点、下划线和连字符）", name)
	}
	return name, nil
}

// ParseSkillFrontmatter extracts name and description from YAML frontmatter if present.
func ParseSkillFrontmatter(content string) (name, description string) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "---") {
		return "", ""
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 3 {
		return "", ""
	}
	for i := 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "---" {
			break
		}
		if idx := strings.IndexByte(line, ':'); idx > 0 {
			k := strings.ToLower(strings.TrimSpace(line[:idx]))
			v := strings.TrimSpace(line[idx+1:])
			v = strings.Trim(v, `"'`)
			switch k {
			case "name":
				name = v
			case "description":
				description = v
			}
		}
	}
	return name, description
}

// NormalizeGitHubRawURL validates an HTTPS URL against allowed hosts and converts github.com/blob URLs to raw.
func NormalizeGitHubRawURL(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("仅支持 https:// 开头的公开 GitHub/Gist 链接")
	}
	host := strings.ToLower(u.Hostname())
	if !allowedSkillHosts[host] {
		return "", fmt.Errorf("为防止未知来源投毒，在线导入仅支持 GitHub/Gist 域名（当前: %s）", host)
	}
	if host == "github.com" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 5 && parts[2] == "blob" {
			rawPath := "/" + parts[0] + "/" + parts[1] + "/" + strings.Join(parts[3:], "/")
			return "https://raw.githubusercontent.com" + rawPath, nil
		}
		return "", errors.New("请提供指向具体 SKILL.md 文件的 GitHub 链接（如 .../blob/main/.../SKILL.md 或 raw.githubusercontent.com 链接）")
	}
	return u.String(), nil
}

// PreviewRemoteSkill fetches a remote SKILL.md from an allowlisted GitHub URL without writing to disk.
func PreviewRemoteSkill(ctx context.Context, rawURL string) RemoteSkillPreview {
	resolved, err := NormalizeGitHubRawURL(rawURL)
	if err != nil {
		return RemoteSkillPreview{OK: false, Error: err.Error()}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, resolved, nil)
	if err != nil {
		return RemoteSkillPreview{OK: false, Error: err.Error()}
	}
	req.Header.Set("User-Agent", "Workbench-SkillHub/0.5")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return RemoteSkillPreview{OK: false, Error: fmt.Sprintf("下载失败: %v", err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return RemoteSkillPreview{OK: false, Error: fmt.Sprintf("远端返回 HTTP %d", resp.StatusCode)}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteSkillBytes+1))
	if err != nil {
		return RemoteSkillPreview{OK: false, Error: fmt.Sprintf("读取内容失败: %v", err)}
	}
	if len(data) > maxRemoteSkillBytes {
		return RemoteSkillPreview{OK: false, Error: "远端 SKILL.md 超过 512KB 安全上限"}
	}
	content := string(data)
	if strings.TrimSpace(content) == "" {
		return RemoteSkillPreview{OK: false, Error: "远端文件内容为空"}
	}

	name, desc := ParseSkillFrontmatter(content)
	if name == "" {
		u, _ := url.Parse(resolved)
		if u != nil {
			parent := filepath.Base(filepath.Dir(u.Path))
			if parent != "." && parent != "/" {
				name = parent
			}
		}
	}
	sum := sha256.Sum256(data)
	return RemoteSkillPreview{
		OK:          true,
		Name:        name,
		Description: desc,
		ResolvedURL: resolved,
		SHA256:      hex.EncodeToString(sum[:]),
		Content:     content,
	}
}

// InstallLocalSkill writes a SKILL.md to ~/.local/share/workbench/skills/<name>/SKILL.md and updates registry.json.
func InstallLocalSkill(cfg *config.AppConfig, name, content, sourceURL string, overwrite bool) (SkillInfo, error) {
	if strings.TrimSpace(content) == "" {
		return SkillInfo{}, errors.New("Skill 内容不能为空")
	}
	parsedName, parsedDesc := ParseSkillFrontmatter(content)
	if strings.TrimSpace(name) == "" {
		name = parsedName
	}
	cleanName, err := sanitizeSkillName(name)
	if err != nil {
		return SkillInfo{}, err
	}

	skillDir := filepath.Join(SkillsDir(cfg), cleanName)
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if !overwrite {
		if _, err := os.Stat(skillFile); err == nil {
			return SkillInfo{}, fmt.Errorf("Skill %q 已存在（如需覆盖请设置 overwrite=true）", cleanName)
		}
	}
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return SkillInfo{}, err
	}
	if err := os.WriteFile(skillFile, []byte(content), 0o600); err != nil {
		return SkillInfo{}, err
	}

	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	now := time.Now().UTC().Format(time.RFC3339)

	reg := loadSkillRegistry(cfg)
	reg[cleanName] = SkillMeta{
		Enabled:     true,
		SourceURL:   sourceURL,
		SHA256:      sha,
		InstalledAt: now,
	}
	if err := saveSkillRegistry(cfg, reg); err != nil {
		return SkillInfo{}, err
	}

	return SkillInfo{
		Name:        cleanName,
		Description: parsedDesc,
		Enabled:     true,
		SourceURL:   sourceURL,
		SHA256:      sha,
		UpdatedAt:   now,
		Path:        skillFile,
	}, nil
}

// ListLocalSkills lists all skills in ~/.local/share/workbench/skills/.
func ListLocalSkills(cfg *config.AppConfig, includeDisabled bool) ([]SkillInfo, error) {
	EnsureDefaultSkills(cfg)
	dir := SkillsDir(cfg)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SkillInfo{}, nil
		}
		return nil, err
	}
	reg := loadSkillRegistry(cfg)
	out := make([]SkillInfo, 0, len(entries))

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skillFile := filepath.Join(dir, e.Name(), "SKILL.md")
		raw, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}
		meta, hasMeta := reg[e.Name()]
		enabled := true
		if hasMeta {
			enabled = meta.Enabled
		}
		if !includeDisabled && !enabled {
			continue
		}
		_, desc := ParseSkillFrontmatter(string(raw))
		sha := meta.SHA256
		if sha == "" {
			sum := sha256.Sum256(raw)
			sha = hex.EncodeToString(sum[:])
		}
		updatedAt := meta.InstalledAt
		if updatedAt == "" {
			if st, err := os.Stat(skillFile); err == nil {
				updatedAt = st.ModTime().UTC().Format(time.RFC3339)
			}
		}
		out = append(out, SkillInfo{
			Name:        e.Name(),
			Description: desc,
			Enabled:     enabled,
			BuiltIn:     meta.BuiltIn,
			SourceURL:   meta.SourceURL,
			SHA256:      sha,
			UpdatedAt:   updatedAt,
			Path:        skillFile,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BuiltIn != out[j].BuiltIn {
			return out[i].BuiltIn
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// ReadLocalSkill reads the SKILL.md text for a local skill.
func ReadLocalSkill(cfg *config.AppConfig, name string) (string, SkillInfo, error) {
	EnsureDefaultSkills(cfg)
	cleanName, err := sanitizeSkillName(name)
	if err != nil {
		return "", SkillInfo{}, err
	}
	skillFile := filepath.Join(SkillsDir(cfg), cleanName, "SKILL.md")
	raw, err := os.ReadFile(skillFile)
	if err != nil {
		return "", SkillInfo{}, err
	}
	reg := loadSkillRegistry(cfg)
	meta, hasMeta := reg[cleanName]
	enabled := true
	if hasMeta {
		enabled = meta.Enabled
	}
	_, desc := ParseSkillFrontmatter(string(raw))
	return string(raw), SkillInfo{
		Name:        cleanName,
		Description: desc,
		Enabled:     enabled,
		BuiltIn:     meta.BuiltIn,
		SourceURL:   meta.SourceURL,
		SHA256:      meta.SHA256,
		UpdatedAt:   meta.InstalledAt,
		Path:        skillFile,
	}, nil
}

// ToggleLocalSkill enables or disables a skill in registry.json.
func ToggleLocalSkill(cfg *config.AppConfig, name string, enabled bool) error {
	cleanName, err := sanitizeSkillName(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(SkillsDir(cfg), cleanName, "SKILL.md")); err != nil {
		return fmt.Errorf("未找到 Skill: %s", cleanName)
	}
	reg := loadSkillRegistry(cfg)
	meta := reg[cleanName]
	meta.Enabled = enabled
	reg[cleanName] = meta
	return saveSkillRegistry(cfg, reg)
}

// DeleteLocalSkill removes a local skill folder and its registry entry.
func DeleteLocalSkill(cfg *config.AppConfig, name string) error {
	cleanName, err := sanitizeSkillName(name)
	if err != nil {
		return err
	}
	skillDir := filepath.Join(SkillsDir(cfg), cleanName)
	if err := os.RemoveAll(skillDir); err != nil {
		return err
	}
	reg := loadSkillRegistry(cfg)
	delete(reg, cleanName)
	return saveSkillRegistry(cfg, reg)
}

func (d *Dispatcher) skillList(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	includeDisabled, err := optionalBool("skill_list", args, "includeDisabled")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	items, err := ListLocalSkills(d.cfg, includeDisabled)
	if err != nil {
		d.audit.Log("skill_list", map[string]any{}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("读取 Skill 列表失败: %v", err))
	}
	d.audit.Log("skill_list", map[string]any{"count": len(items)}, true, start, "")
	return jsonTextResult(map[string]any{
		"skills": items,
		"count":  len(items),
		"dir":    SkillsDir(d.cfg),
	})
}

func (d *Dispatcher) skillRead(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	name, err := requireNonEmptyString("skill_read", args, "name")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	content, info, err := ReadLocalSkill(d.cfg, name)
	if err != nil {
		d.audit.Log("skill_read", map[string]any{"name": name}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("读取 Skill %q 失败: %v", name, err))
	}
	if !info.Enabled {
		msg := fmt.Sprintf("Skill %q 当前已在控制中心禁用，请先启用后再读取。", name)
		d.audit.Log("skill_read", map[string]any{"name": name}, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	d.audit.Log("skill_read", map[string]any{"name": info.Name}, true, start, "")
	return jsonTextResult(map[string]any{
		"name":        info.Name,
		"description": info.Description,
		"sourceUrl":   info.SourceURL,
		"sha256":      info.SHA256,
		"content":     content,
	})
}

func (d *Dispatcher) skillInstall(ctx context.Context, args map[string]any) mcp.CallToolResult {
	start := time.Now()
	name, _, err := optionalString("skill_install", args, "name")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	rawURL, _, err := optionalString("skill_install", args, "url")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	content, _, err := optionalString("skill_install", args, "text")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	overwrite, err := optionalBool("skill_install", args, "overwrite")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}

	sourceURL := ""
	if strings.TrimSpace(rawURL) != "" {
		prev := PreviewRemoteSkill(ctx, rawURL)
		if !prev.OK {
			d.audit.Log("skill_install", map[string]any{"url": rawURL}, false, start, prev.Error)
			return mcp.ErrorResult(prev.Error)
		}
		content = prev.Content
		sourceURL = prev.ResolvedURL
		if strings.TrimSpace(name) == "" {
			name = prev.Name
		}
	}
	info, err := InstallLocalSkill(d.cfg, name, content, sourceURL, overwrite)
	if err != nil {
		d.audit.Log("skill_install", map[string]any{"name": name, "sourceUrl": sourceURL}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("安装 Skill 失败: %v", err))
	}
	d.audit.Log("skill_install", map[string]any{"name": info.Name, "sourceUrl": sourceURL}, true, start, "")
	return jsonTextResult(map[string]any{
		"ok":    true,
		"skill": info,
	})
}

func (d *Dispatcher) skillToggle(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	name, err := requireNonEmptyString("skill_toggle", args, "name")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	rawEnabled, exists := args["enabled"]
	if !exists || rawEnabled == nil {
		return mcp.ErrorResult("操作 skill_toggle 缺少必需布尔参数 enabled")
	}
	enabled, ok := rawEnabled.(bool)
	if !ok {
		return mcp.ErrorResult("操作 skill_toggle 的参数 enabled 必须是布尔值")
	}
	if err := ToggleLocalSkill(d.cfg, name, enabled); err != nil {
		d.audit.Log("skill_toggle", map[string]any{"name": name}, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	d.audit.Log("skill_toggle", map[string]any{"name": name, "enabled": enabled}, true, start, "")
	return jsonTextResult(map[string]any{"ok": true, "name": name, "enabled": enabled})
}

func (d *Dispatcher) skillDelete(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	name, err := requireNonEmptyString("skill_delete", args, "name")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	if err := DeleteLocalSkill(d.cfg, name); err != nil {
		d.audit.Log("skill_delete", map[string]any{"name": name}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("删除 Skill %q 失败: %v", name, err))
	}
	d.audit.Log("skill_delete", map[string]any{"name": name}, true, start, "")
	return jsonTextResult(map[string]any{"ok": true, "deleted": name})
}
