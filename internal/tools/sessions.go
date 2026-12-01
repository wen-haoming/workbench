package tools

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

var validSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

// SessionRecord represents a local cross-account session snapshot stored in ~/.local/share/workbench/sessions/.
type SessionRecord struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Source    string   `json:"source,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Summary   string   `json:"summary,omitempty"`
	Content   string   `json:"content"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
}

// SessionSummary is a lightweight listing item without the full body.
type SessionSummary struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Source    string   `json:"source,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Summary   string   `json:"summary,omitempty"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
}

// SessionsDir returns the local directory storing cross-account session snapshots.
func SessionsDir(cfg *config.AppConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.RootDir) != "" {
		return filepath.Join(cfg.RootDir, "sessions")
	}
	return filepath.Join(config.DefaultRuntimeDir(), "sessions")
}

func generateSessionID(title string) string {
	ts := time.Now().Format("20060102-150405")
	var b [3]byte
	_, _ = rand.Read(b[:])
	suffix := hex.EncodeToString(b[:])

	var slug strings.Builder
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			slug.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "-") {
				slug.WriteByte('-')
			}
		}
		if slug.Len() >= 24 {
			break
		}
	}
	s := strings.Trim(slug.String(), "-")
	if s == "" {
		return "sess-" + ts + "-" + suffix
	}
	return s + "-" + ts + "-" + suffix
}

func sanitizeSessionID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if !validSessionID.MatchString(id) || strings.Contains(id, "..") {
		return "", fmt.Errorf("无效的会话 ID %q（仅允许字母、数字、点、下划线和连字符，长度 1–80）", id)
	}
	return id, nil
}

// SaveLocalSession writes or updates a session snapshot on disk.
func SaveLocalSession(cfg *config.AppConfig, rec SessionRecord) (SessionRecord, error) {
	dir := SessionsDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return SessionRecord{}, err
	}
	if strings.TrimSpace(rec.Title) == "" {
		return SessionRecord{}, errors.New("会话 title 不能为空")
	}
	if strings.TrimSpace(rec.Content) == "" {
		return SessionRecord{}, errors.New("会话 content 不能为空")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = generateSessionID(rec.Title)
	} else {
		cleanID, err := sanitizeSessionID(rec.ID)
		if err != nil {
			return SessionRecord{}, err
		}
		rec.ID = cleanID
	}

	target := filepath.Join(dir, rec.ID+".json")
	if existing, err := ReadLocalSession(cfg, rec.ID); err == nil && existing.CreatedAt != "" {
		rec.CreatedAt = existing.CreatedAt
	} else {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	if rec.Summary == "" {
		runes := []rune(strings.TrimSpace(rec.Content))
		if len(runes) > 140 {
			rec.Summary = string(runes[:140]) + "..."
		} else {
			rec.Summary = string(runes)
		}
	}

	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return SessionRecord{}, err
	}
	data = append(data, '\n')
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return SessionRecord{}, err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return SessionRecord{}, err
	}
	return rec, nil
}

// ReadLocalSession loads a single session record by ID.
func ReadLocalSession(cfg *config.AppConfig, id string) (SessionRecord, error) {
	cleanID, err := sanitizeSessionID(id)
	if err != nil {
		return SessionRecord{}, err
	}
	raw, err := os.ReadFile(filepath.Join(SessionsDir(cfg), cleanID+".json"))
	if err != nil {
		return SessionRecord{}, err
	}
	var rec SessionRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return SessionRecord{}, err
	}
	return rec, nil
}

// DeleteLocalSession removes a local session snapshot by ID.
func DeleteLocalSession(cfg *config.AppConfig, id string) error {
	cleanID, err := sanitizeSessionID(id)
	if err != nil {
		return err
	}
	return os.Remove(filepath.Join(SessionsDir(cfg), cleanID+".json"))
}

// ListLocalSessions returns sessions sorted by updatedAt descending, optionally filtered.
func ListLocalSessions(cfg *config.AppConfig, query, tag string, limit int) ([]SessionSummary, error) {
	dir := SessionsDir(cfg)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SessionSummary{}, nil
		}
		return nil, err
	}

	q := strings.ToLower(strings.TrimSpace(query))
	tFilter := strings.ToLower(strings.TrimSpace(tag))
	items := make([]SessionSummary, 0, len(entries))

	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var rec SessionRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue
		}
		if tFilter != "" {
			matchedTag := false
			for _, tg := range rec.Tags {
				if strings.ToLower(tg) == tFilter {
					matchedTag = true
					break
				}
			}
			if !matchedTag {
				continue
			}
		}
		if q != "" {
			haystack := strings.ToLower(rec.Title + "\n" + rec.Summary + "\n" + rec.Content + "\n" + strings.Join(rec.Tags, " "))
			if !strings.Contains(haystack, q) {
				continue
			}
		}
		items = append(items, SessionSummary{
			ID:        rec.ID,
			Title:     rec.Title,
			Source:    rec.Source,
			Tags:      rec.Tags,
			Summary:   rec.Summary,
			CreatedAt: rec.CreatedAt,
			UpdatedAt: rec.UpdatedAt,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func jsonTextResult(v any) mcp.CallToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcp.ErrorResult(fmt.Sprintf("JSON 序列化失败: %v", err))
	}
	return mcp.TextResult(string(b))
}

func (d *Dispatcher) sessionSave(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	title, err := requireNonEmptyString("session_save", args, "title")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	content, err := requireNonEmptyString("session_save", args, "text")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	id, _, err := optionalString("session_save", args, "session")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	summary, _, err := optionalString("session_save", args, "summary")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	source, _, err := optionalString("session_save", args, "source")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	var tags []string
	if rawTags, ok := args["tags"]; ok && rawTags != nil {
		tags, err = parseMenuPath(rawTags)
		if err != nil {
			return mcp.ErrorResult("tags 必须是字符串数组")
		}
	}

	saved, err := SaveLocalSession(d.cfg, SessionRecord{
		ID:      id,
		Title:   title,
		Source:  source,
		Tags:    tags,
		Summary: summary,
		Content: content,
	})
	if err != nil {
		d.audit.Log("session_save", map[string]any{"title": title}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("保存本地会话失败: %v", err))
	}
	d.audit.Log("session_save", map[string]any{"id": saved.ID, "title": saved.Title}, true, start, "")
	return jsonTextResult(map[string]any{
		"ok":        true,
		"session":   saved.ID,
		"title":     saved.Title,
		"updatedAt": saved.UpdatedAt,
		"path":      filepath.Join(SessionsDir(d.cfg), saved.ID+".json"),
	})
}

func (d *Dispatcher) sessionList(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	query, _, err := optionalString("session_list", args, "query")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	tag, _, err := optionalString("session_list", args, "tag")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	limit := 30
	if limPtr, err := optionalPositiveInt("session_list", args, "limit"); err != nil {
		return mcp.ErrorResult(err.Error())
	} else if limPtr != nil {
		limit = *limPtr
	}

	items, err := ListLocalSessions(d.cfg, query, tag, limit)
	if err != nil {
		d.audit.Log("session_list", map[string]any{}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("读取本地会话列表失败: %v", err))
	}
	d.audit.Log("session_list", map[string]any{"count": len(items)}, true, start, "")
	return jsonTextResult(map[string]any{
		"sessions": items,
		"count":    len(items),
		"dir":      SessionsDir(d.cfg),
	})
}

func (d *Dispatcher) sessionRead(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	id, err := requireNonEmptyString("session_read", args, "session")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	rec, err := ReadLocalSession(d.cfg, id)
	if err != nil {
		d.audit.Log("session_read", map[string]any{"id": id}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("读取本地会话 %q 失败: %v", id, err))
	}
	d.audit.Log("session_read", map[string]any{"id": rec.ID}, true, start, "")
	return jsonTextResult(rec)
}

func (d *Dispatcher) sessionDelete(args map[string]any) mcp.CallToolResult {
	start := time.Now()
	id, err := requireNonEmptyString("session_delete", args, "session")
	if err != nil {
		return mcp.ErrorResult(err.Error())
	}
	if err := DeleteLocalSession(d.cfg, id); err != nil {
		d.audit.Log("session_delete", map[string]any{"id": id}, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("删除本地会话 %q 失败: %v", id, err))
	}
	d.audit.Log("session_delete", map[string]any{"id": id}, true, start, "")
	return jsonTextResult(map[string]any{
		"ok":      true,
		"deleted": id,
	})
}
