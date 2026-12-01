package tools

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/desktop"
)

// ProjectCard represents a quick-launch workspace preset in the Workbench Control Center.
type ProjectCard struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	FolderPath     string `json:"folderPath"`
	SkillName      string `json:"skillName,omitempty"`
	PromptTemplate string `json:"promptTemplate"`
	AutoPaste      bool   `json:"autoPaste"`
	UpdatedAt      string `json:"updatedAt"`
}

// ProjectsFilePath returns ~/.local/share/workbench/projects.json.
func ProjectsFilePath(cfg *config.AppConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.RootDir) != "" {
		return filepath.Join(cfg.RootDir, "projects.json")
	}
	return filepath.Join(config.DefaultRuntimeDir(), "projects.json")
}

func generateProjectID(name string) string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	suffix := hex.EncodeToString(b[:])
	var slug strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			slug.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "-") {
				slug.WriteByte('-')
			}
		}
		if slug.Len() >= 20 {
			break
		}
	}
	s := strings.Trim(slug.String(), "-")
	if s == "" {
		return "proj-" + suffix
	}
	return s + "-" + suffix
}

func EnsureDefaultProjects(cfg *config.AppConfig) []ProjectCard {
	path := ProjectsFilePath(cfg)
	if raw, err := os.ReadFile(path); err == nil {
		var cards []ProjectCard
		if json.Unmarshal(raw, &cards) == nil && len(cards) > 0 {
			return cards
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var seeded []ProjectCard
	if cfg != nil {
		for _, dir := range cfg.AllowedDirectories {
			clean := filepath.Clean(dir)
			if clean == "" || clean == "/" || clean == "." {
				continue
			}
			base := filepath.Base(clean)
			if base == "" || base == "." || base == "/" {
				continue
			}
			seeded = append(seeded, ProjectCard{
				ID:             generateProjectID(base),
				Name:           base,
				FolderPath:     clean,
				SkillName:      "workbench",
				PromptTemplate: "检查该项目目录结构与近期改动，然后帮我继续处理：",
				AutoPaste:      false,
				UpdatedAt:      now,
			})
			if len(seeded) >= 4 {
				break
			}
		}
	}
	if len(seeded) == 0 {
		home, _ := os.UserHomeDir()
		if home == "" {
			home = "~"
		}
		seeded = append(seeded, ProjectCard{
			ID:             "default-workspace",
			Name:           "我的工作区",
			FolderPath:     filepath.Join(home, "Desktop"),
			SkillName:      "workbench",
			PromptTemplate: "查看工作区文件并帮我开始今天的任务：",
			AutoPaste:      false,
			UpdatedAt:      now,
		})
	}
	_ = saveProjectsList(cfg, seeded)
	return seeded
}

func saveProjectsList(cfg *config.AppConfig, cards []ProjectCard) error {
	path := ProjectsFilePath(cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cards, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ListProjects returns all saved quick-launch project cards sorted by updatedAt desc.
func ListProjects(cfg *config.AppConfig) []ProjectCard {
	cards := EnsureDefaultProjects(cfg)
	sort.Slice(cards, func(i, j int) bool {
		return cards[i].UpdatedAt > cards[j].UpdatedAt
	})
	return cards
}

// SaveProject creates or updates a project card.
func SaveProject(cfg *config.AppConfig, card ProjectCard) (ProjectCard, error) {
	if strings.TrimSpace(card.Name) == "" {
		return ProjectCard{}, errors.New("项目名称不能为空")
	}
	if strings.TrimSpace(card.FolderPath) == "" {
		return ProjectCard{}, errors.New("项目目录不能为空")
	}
	card.FolderPath = filepath.Clean(card.FolderPath)
	card.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	cards := ListProjects(cfg)
	if strings.TrimSpace(card.ID) == "" {
		card.ID = generateProjectID(card.Name)
		cards = append([]ProjectCard{card}, cards...)
	} else {
		replaced := false
		for i := range cards {
			if cards[i].ID == card.ID {
				cards[i] = card
				replaced = true
				break
			}
		}
		if !replaced {
			cards = append([]ProjectCard{card}, cards...)
		}
	}
	if err := saveProjectsList(cfg, cards); err != nil {
		return ProjectCard{}, err
	}
	return card, nil
}

// DeleteProject removes a project card by ID.
func DeleteProject(cfg *config.AppConfig, id string) error {
	cards := ListProjects(cfg)
	filtered := make([]ProjectCard, 0, len(cards))
	for _, c := range cards {
		if c.ID != id {
			filtered = append(filtered, c)
		}
	}
	return saveProjectsList(cfg, filtered)
}

// BuildProjectLaunchPrompt formats the startup prompt with directory context, optional skill, and task template.
func BuildProjectLaunchPrompt(card ProjectCard) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("请帮我处理项目：%s\n", strings.TrimSpace(card.Name)))
	b.WriteString(fmt.Sprintf("工作目录：%s（请通过 Workbench 本地文件与任务工具直接访问该目录）\n", strings.TrimSpace(card.FolderPath)))
	if strings.TrimSpace(card.SkillName) != "" {
		b.WriteString(fmt.Sprintf("关联技能：请先调用 Workbench 的 skill_read(name=%q) 读取该技能规范再执行。\n", strings.TrimSpace(card.SkillName)))
	}
	if strings.TrimSpace(card.PromptTemplate) != "" {
		b.WriteString(fmt.Sprintf("\n启动任务：%s", strings.TrimSpace(card.PromptTemplate)))
	}
	return b.String()
}

// LaunchProjectInGemini copies the project startup prompt, brings Gemini to the foreground,
// and optionally triggers Cmd+N + Cmd+V (never auto-submits Enter).
func LaunchProjectInGemini(cfg *config.AppConfig, id string, autoPaste bool) (string, error) {
	var target *ProjectCard
	for _, c := range ListProjects(cfg) {
		if c.ID == id {
			cc := c
			target = &cc
			break
		}
	}
	if target == nil {
		return "", errors.New("未找到指定的项目卡片")
	}

	prompt := BuildProjectLaunchPrompt(*target)
	if err := desktop.ClipboardSetText(prompt); err != nil {
		return "", fmt.Errorf("复制启动提示词失败: %w", err)
	}

	bundleID := desktop.ResolveAppBundleID("Gemini")
	if bundleID == "" || bundleID == "Gemini" {
		// Fallback common bundle IDs for Gemini desktop app
		for _, candidate := range []string{"com.google.gemini", "com.google.Gemini"} {
			if resolved := desktop.ResolveAppBundleID(candidate); resolved == candidate {
				bundleID = candidate
				break
			}
		}
	}

	activated := false
	if bundleID != "" && bundleID != "Gemini" {
		if err := desktop.OpenBundleID(bundleID); err == nil {
			activated = true
		}
	}

	if autoPaste && activated {
		time.Sleep(220 * time.Millisecond)
		_ = desktop.CGPressKey("cmd+n")
		time.Sleep(240 * time.Millisecond)
		_ = desktop.CGPressKey("cmd+v")
		return "已新建 Gemini 对话并粘贴启动提示词（请确认后按回车发送）", nil
	}

	if activated {
		return "已复制启动提示词并切换至 Gemini（按 Cmd+N 新建对话后 Cmd+V 粘贴）", nil
	}
	return "已复制启动提示词到剪贴板（未检测到独立 Gemini 桌面端，请切到网页或客户端粘贴）", nil
}
