package tools

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

type patchEdit struct {
	OldText    string
	NewText    string
	ReplaceAll bool
}

func parsePatchEdits(op string, args map[string]any) ([]patchEdit, error) {
	rawEdits, hasEdits := args["edits"]
	_, hasOld := args["oldText"]
	_, hasNew := args["newText"]
	_, hasReplaceAll := args["replaceAll"]

	if hasEdits && rawEdits != nil {
		if hasOld || hasNew || hasReplaceAll {
			return nil, fmt.Errorf("操作 %s 不能同时传 edits 和 oldText/newText/replaceAll", op)
		}
		arr, ok := rawEdits.([]any)
		if !ok || len(arr) == 0 {
			return nil, fmt.Errorf("操作 %s 的参数 edits 必须是非空数组", op)
		}
		out := make([]patchEdit, 0, len(arr))
		for idx, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("edits[%d] 必须是对象", idx)
			}
			if err := rejectUnknownKeys(op, m, "oldText", "newText", "replaceAll"); err != nil {
				return nil, fmt.Errorf("edits[%d]: %v", idx, err)
			}
			oldText, err := requireNonEmptyString(op, m, "oldText")
			if err != nil {
				return nil, fmt.Errorf("edits[%d]: %v", idx, err)
			}
			newText, err := requireString(op, m, "newText")
			if err != nil {
				return nil, fmt.Errorf("edits[%d]: %v", idx, err)
			}
			replaceAll, err := optionalBool(op, m, "replaceAll")
			if err != nil {
				return nil, fmt.Errorf("edits[%d]: %v", idx, err)
			}
			out = append(out, patchEdit{
				OldText:    oldText,
				NewText:    newText,
				ReplaceAll: replaceAll,
			})
		}
		return out, nil
	}

	oldText, err := requireNonEmptyString(op, args, "oldText")
	if err != nil {
		return nil, err
	}
	newText, err := requireString(op, args, "newText")
	if err != nil {
		return nil, err
	}
	replaceAll, err := optionalBool(op, args, "replaceAll")
	if err != nil {
		return nil, err
	}
	return []patchEdit{{
		OldText:    oldText,
		NewText:    newText,
		ReplaceAll: replaceAll,
	}}, nil
}

type grepMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type foundFile struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size int64  `json:"size,omitempty"`
}

var defaultSkipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	".idea":        true,
}

func readFileLineSlice(safeFile string, startLine, endLine int, maxBytes int64) (string, error) {
	f, err := os.Open(safeFile)
	if err != nil {
		return "", err
	}
	defer f.Close()

	if maxBytes <= 0 {
		maxBytes = 262144
	}

	reader := bufio.NewReader(f)
	var body strings.Builder
	totalLines := 0
	firstIncluded := 0
	lastIncluded := 0
	truncated := false

	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			totalLines++
			if totalLines >= startLine && (endLine == 0 || totalLines <= endLine) {
				clean := strings.TrimRight(line, "\r\n")
				formatted := fmt.Sprintf("%d: %s\n", totalLines, clean)
				if !truncated {
					if int64(body.Len()+len(formatted)) > maxBytes {
						truncated = true
					} else {
						if firstIncluded == 0 {
							firstIncluded = totalLines
						}
						lastIncluded = totalLines
						body.WriteString(formatted)
					}
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}

	if totalLines == 0 {
		return "# empty file (0 lines)", nil
	}
	if firstIncluded == 0 {
		return fmt.Sprintf("# no lines in range %d-%d (total %d lines)", startLine, endLine, totalLines), nil
	}

	header := fmt.Sprintf("# lines %d-%d / %d", firstIncluded, lastIncluded, totalLines)
	if truncated {
		header += " (truncated at maxReadBytes)"
	}
	return header + "\n" + strings.TrimSuffix(body.String(), "\n"), nil
}

func (d *Dispatcher) patchFile(filePath string, edits []patchEdit) mcp.CallToolResult {
	start := time.Now()
	args := map[string]any{
		"filePath":   filePath,
		"editCount":  len(edits),
		"fullAccess": d.cfg.Permissions.FullAccess,
	}

	if !filepath.IsAbs(filePath) {
		msg := "需要绝对路径"
		d.audit.Log("patch_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	if len(edits) == 0 {
		msg := "patch_file 至少需要一个编辑项"
		d.audit.Log("patch_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	var (
		safeFile string
		err      error
	)
	if d.cfg.Permissions.FullAccess {
		safeFile, err = config.ResolveFullAccessPath(filePath)
	} else {
		safeFile, err = config.ResolveAllowedPath(filePath, d.cfg.WritableDirectories)
	}
	if err != nil {
		d.audit.Log("patch_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	info, err := os.Lstat(safeFile)
	if err != nil {
		d.audit.Log("patch_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	if !info.Mode().IsRegular() {
		msg := fmt.Sprintf("目标不是普通文件: %s", filePath)
		d.audit.Log("patch_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	if info.Size() > d.cfg.MaxReadBytes {
		msg := fmt.Sprintf("文件超出编辑大小上限 (%d > %d bytes)", info.Size(), d.cfg.MaxReadBytes)
		d.audit.Log("patch_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	raw, err := os.ReadFile(safeFile)
	if err != nil {
		d.audit.Log("patch_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	content := string(raw)
	linesBefore := countLines(content)
	totalReplacements := 0

	for idx, ed := range edits {
		if ed.OldText == "" {
			msg := fmt.Sprintf("第 %d 处编辑的 oldText 不能为空", idx+1)
			d.audit.Log("patch_file", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		count := strings.Count(content, ed.OldText)
		if count == 0 {
			hint := findNearestLineHint(content, ed.OldText)
			msg := fmt.Sprintf("第 %d 处编辑未找到精确匹配的 oldText。%s", idx+1, hint)
			d.audit.Log("patch_file", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		if count > 1 && !ed.ReplaceAll {
			matchLines := findMatchLineNumbers(content, ed.OldText, 5)
			msg := fmt.Sprintf("第 %d 处编辑命中 %d 处（行号: %s），请补充更多上下文使其唯一，或设置 replaceAll=true", idx+1, count, matchLines)
			d.audit.Log("patch_file", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		if ed.ReplaceAll {
			content = strings.ReplaceAll(content, ed.OldText, ed.NewText)
			totalReplacements += count
		} else {
			content = strings.Replace(content, ed.OldText, ed.NewText, 1)
			totalReplacements++
		}
	}

	if int64(len(content)) > d.cfg.MaxReadBytes {
		msg := fmt.Sprintf("编辑后文件超出写入大小上限 (%d > %d bytes)", len(content), d.cfg.MaxReadBytes)
		d.audit.Log("patch_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	parent := filepath.Dir(safeFile)
	temp := filepath.Join(parent, ".workbench-"+newUUID())
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		d.audit.Log("patch_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(temp)
		errToLog := writeErr
		if errToLog == nil {
			errToLog = closeErr
		}
		d.audit.Log("patch_file", args, false, start, errToLog.Error())
		return mcp.ErrorResult(errToLog.Error())
	}
	defer func() { _ = os.Remove(temp) }()

	if err := os.Rename(temp, safeFile); err != nil {
		d.audit.Log("patch_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	linesAfter := countLines(content)
	args["replacements"] = totalReplacements
	args["bytesAfter"] = len(content)
	d.audit.Log("patch_file", args, true, start, "")

	res, _ := json.Marshal(map[string]any{
		"ok":           true,
		"filePath":     safeFile,
		"replacements": totalReplacements,
		"linesBefore":  linesBefore,
		"linesAfter":   linesAfter,
		"bytesAfter":   len(content),
	})
	return mcp.TextResult(string(res))
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n") + 1
	if strings.HasSuffix(s, "\n") {
		n--
	}
	return n
}

func findMatchLineNumbers(content, sub string, maxShow int) string {
	var nums []string
	offset := 0
	for len(nums) < maxShow {
		idx := strings.Index(content[offset:], sub)
		if idx < 0 {
			break
		}
		absIdx := offset + idx
		lineNum := strings.Count(content[:absIdx], "\n") + 1
		nums = append(nums, fmt.Sprintf("%d", lineNum))
		offset = absIdx + len(sub)
	}
	return strings.Join(nums, ", ")
}

func findNearestLineHint(content, oldText string) string {
	var anchor string
	for _, l := range strings.Split(oldText, "\n") {
		if trimmed := strings.TrimSpace(l); trimmed != "" {
			anchor = trimmed
			break
		}
	}
	if anchor == "" {
		return "请先用 read_allowed_file(startLine,endLine) 核对目标内容。"
	}
	lines := strings.Split(content, "\n")
	for i, l := range lines {
		if strings.Contains(l, anchor) {
			snippet := strings.TrimSpace(l)
			if len(snippet) > 120 {
				snippet = snippet[:120] + "..."
			}
			return fmt.Sprintf("近似行位于第 %d 行：%q（可用 read_allowed_file 核对前后行）", i+1, snippet)
		}
	}
	return "文件中未找到首行关键词，请先用 grep_files 或 read_allowed_file 确认内容。"
}

func (d *Dispatcher) grepFiles(rootPath, query string, isRegex, caseInsensitive bool, filePattern string, maxResults int) mcp.CallToolResult {
	start := time.Now()
	if maxResults <= 0 {
		maxResults = 50
	}
	if maxResults > 200 {
		maxResults = 200
	}
	args := map[string]any{
		"directoryPath":   rootPath,
		"isRegex":         isRegex,
		"caseInsensitive": caseInsensitive,
		"filePattern":     filePattern,
		"maxResults":      maxResults,
		"fullAccess":      d.cfg.Permissions.FullAccess,
	}

	var (
		safeRoot string
		err      error
	)
	if d.cfg.Permissions.FullAccess {
		safeRoot, err = config.ResolveFullAccessPath(rootPath)
	} else {
		allowed := append(append([]string{}, d.cfg.AllowedDirectories...), d.cfg.WritableDirectories...)
		safeRoot, err = config.ResolveAllowedPath(rootPath, allowed)
	}
	if err != nil {
		d.audit.Log("grep_files", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	var re *regexp.Regexp
	needle := query
	if isRegex {
		pat := query
		if caseInsensitive {
			pat = "(?i)" + pat
		}
		re, err = regexp.Compile(pat)
		if err != nil {
			msg := fmt.Sprintf("正则表达式无效: %v", err)
			d.audit.Log("grep_files", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
	} else if caseInsensitive {
		needle = strings.ToLower(query)
	}

	const maxSearchFileBytes = 2 * 1024 * 1024
	const maxLineChars = 240
	matches := make([]grepMatch, 0, min(maxResults, 32))
	truncated := false
	errStop := fmt.Errorf("limit reached")

	searchSingleFile := func(fullPath, displayPath string) error {
		info, statErr := os.Stat(fullPath)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxSearchFileBytes {
			return nil
		}
		f, openErr := os.Open(fullPath)
		if openErr != nil {
			return nil
		}
		defer f.Close()

		// Quick binary check on first 512 bytes.
		var head [512]byte
		n, _ := f.Read(head[:])
		if bytes.IndexByte(head[:n], 0) >= 0 {
			return nil
		}
		if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
			return nil
		}

		reader := bufio.NewReader(f)
		lineNum := 0
		for {
			line, readErr := reader.ReadString('\n')
			if len(line) > 0 {
				lineNum++
				clean := strings.TrimRight(line, "\r\n")
				var matched bool
				if re != nil {
					matched = re.MatchString(clean)
				} else if caseInsensitive {
					matched = strings.Contains(strings.ToLower(clean), needle)
				} else {
					matched = strings.Contains(clean, needle)
				}
				if matched {
					if len(matches) >= maxResults {
						truncated = true
						return errStop
					}
					text := clean
					if runes := []rune(text); len(runes) > maxLineChars {
						text = string(runes[:maxLineChars]) + "..."
					}
					matches = append(matches, grepMatch{
						Path: displayPath,
						Line: lineNum,
						Text: text,
					})
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				break
			}
		}
		return nil
	}

	rootInfo, statErr := os.Stat(safeRoot)
	if statErr != nil {
		d.audit.Log("grep_files", args, false, start, statErr.Error())
		return mcp.ErrorResult(statErr.Error())
	}

	if !rootInfo.IsDir() {
		_ = searchSingleFile(safeRoot, filepath.Base(safeRoot))
	} else {
		_ = filepath.WalkDir(safeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if entry.IsDir() {
				if path != safeRoot && defaultSkipDirs[entry.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if filePattern != "" {
				ok, matchErr := filepath.Match(filePattern, entry.Name())
				if matchErr != nil || !ok {
					return nil
				}
			}
			rel, relErr := filepath.Rel(safeRoot, path)
			if relErr != nil {
				rel = path
			}
			return searchSingleFile(path, rel)
		})
	}

	args["count"] = len(matches)
	args["truncated"] = truncated
	d.audit.Log("grep_files", args, true, start, "")

	res, _ := json.Marshal(map[string]any{
		"root":      safeRoot,
		"matches":   matches,
		"count":     len(matches),
		"truncated": truncated,
	})
	return mcp.TextResult(string(res))
}

func (d *Dispatcher) findFiles(rootPath, pattern string, maxResults, maxDepth int) mcp.CallToolResult {
	start := time.Now()
	if maxResults <= 0 {
		maxResults = 100
	}
	if maxResults > 500 {
		maxResults = 500
	}
	if maxDepth <= 0 {
		maxDepth = 10
	}
	args := map[string]any{
		"directoryPath": rootPath,
		"pattern":       pattern,
		"maxResults":    maxResults,
		"maxDepth":      maxDepth,
		"fullAccess":    d.cfg.Permissions.FullAccess,
	}

	var (
		safeRoot string
		err      error
	)
	if d.cfg.Permissions.FullAccess {
		safeRoot, err = config.ResolveFullAccessPath(rootPath)
	} else {
		allowed := append(append([]string{}, d.cfg.AllowedDirectories...), d.cfg.WritableDirectories...)
		safeRoot, err = config.ResolveAllowedPath(rootPath, allowed)
	}
	if err != nil {
		d.audit.Log("find_files", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	info, err := os.Stat(safeRoot)
	if err != nil {
		d.audit.Log("find_files", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	if !info.IsDir() {
		msg := fmt.Sprintf("目标不是目录: %s", rootPath)
		d.audit.Log("find_files", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	if pattern != "" {
		if _, matchErr := filepath.Match(pattern, "probe"); matchErr != nil {
			msg := fmt.Sprintf("glob pattern 无效: %v", matchErr)
			d.audit.Log("find_files", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
	}

	files := make([]foundFile, 0, min(maxResults, 32))
	truncated := false
	errStop := fmt.Errorf("limit reached")

	_ = filepath.WalkDir(safeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if path == safeRoot {
			return nil
		}
		rel, relErr := filepath.Rel(safeRoot, path)
		if relErr != nil {
			return nil
		}
		depth := strings.Count(filepath.ToSlash(rel), "/") + 1
		if entry.IsDir() {
			if defaultSkipDirs[entry.Name()] || depth > maxDepth {
				return filepath.SkipDir
			}
			if pattern != "" {
				if ok, _ := filepath.Match(pattern, entry.Name()); !ok {
					return nil
				}
			}
			if len(files) >= maxResults {
				truncated = true
				return errStop
			}
			files = append(files, foundFile{Path: rel, Type: "directory"})
			return nil
		}
		if depth > maxDepth {
			return nil
		}
		if pattern != "" {
			if ok, _ := filepath.Match(pattern, entry.Name()); !ok {
				return nil
			}
		}
		if len(files) >= maxResults {
			truncated = true
			return errStop
		}
		var size int64
		if fi, infoErr := entry.Info(); infoErr == nil {
			size = fi.Size()
		}
		files = append(files, foundFile{Path: rel, Type: "file", Size: size})
		return nil
	})

	args["count"] = len(files)
	args["truncated"] = truncated
	d.audit.Log("find_files", args, true, start, "")

	res, _ := json.Marshal(map[string]any{
		"root":      safeRoot,
		"files":     files,
		"count":     len(files),
		"truncated": truncated,
	})
	return mcp.TextResult(string(res))
}
