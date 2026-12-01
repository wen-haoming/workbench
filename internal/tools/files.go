package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/mcp"
)

type fileEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size,omitempty"`
	Path string `json:"path"`
}

func (d *Dispatcher) listAllowedFiles(directoryPath string) mcp.CallToolResult {
	start := time.Now()
	args := map[string]any{"directoryPath": directoryPath, "fullAccess": d.cfg.Permissions.FullAccess}

	var (
		safeDir string
		err     error
	)
	if d.cfg.Permissions.FullAccess {
		safeDir, err = config.ResolveFullAccessPath(directoryPath)
	} else {
		allowed := append(append([]string{}, d.cfg.AllowedDirectories...), d.cfg.WritableDirectories...)
		safeDir, err = config.ResolveAllowedPath(directoryPath, allowed)
	}
	if err != nil {
		d.audit.Log("list_allowed_files", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	dirEntries, err := os.ReadDir(safeDir)
	if err != nil {
		d.audit.Log("list_allowed_files", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	entries := make([]fileEntry, 0, len(dirEntries))
	for _, entry := range dirEntries {
		kind := "file"
		var size int64
		if entry.IsDir() {
			kind = "directory"
		} else if info, infoErr := entry.Info(); infoErr == nil {
			size = info.Size()
		}
		entries = append(entries, fileEntry{
			Name: entry.Name(),
			Type: kind,
			Size: size,
			Path: filepath.Join(safeDir, entry.Name()),
		})
	}

	raw, _ := json.Marshal(entries)
	d.audit.Log("list_allowed_files", args, true, start, "")
	return mcp.TextResult(string(raw))
}

func (d *Dispatcher) readAllowedFile(filePath string, startLine, endLine *int, withLineNumbers bool) mcp.CallToolResult {
	start := time.Now()
	args := map[string]any{
		"filePath":        filePath,
		"fullAccess":      d.cfg.Permissions.FullAccess,
		"withLineNumbers": withLineNumbers,
	}
	if startLine != nil {
		args["startLine"] = *startLine
	}
	if endLine != nil {
		args["endLine"] = *endLine
	}

	if startLine != nil && endLine != nil && *endLine < *startLine {
		msg := fmt.Sprintf("endLine (%d) 不能小于 startLine (%d)", *endLine, *startLine)
		d.audit.Log("read_allowed_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	var (
		safeFile string
		err      error
	)
	if d.cfg.Permissions.FullAccess {
		safeFile, err = config.ResolveFullAccessPath(filePath)
	} else {
		allowed := append(append([]string{}, d.cfg.AllowedDirectories...), d.cfg.WritableDirectories...)
		safeFile, err = config.ResolveAllowedPath(filePath, allowed)
	}
	if err != nil {
		d.audit.Log("read_allowed_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	info, err := os.Stat(safeFile)
	if err != nil {
		d.audit.Log("read_allowed_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	if !info.Mode().IsRegular() {
		msg := fmt.Sprintf("目标不是普通文件: %s", filePath)
		d.audit.Log("read_allowed_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	// Fast path: backwards-compatible full raw read when no slice/line-number options are requested.
	if startLine == nil && endLine == nil && !withLineNumbers {
		if info.Size() > d.cfg.MaxReadBytes {
			msg := fmt.Sprintf("文件超出读取上限 (%d > %d bytes)，请传 startLine/endLine 分段读取", info.Size(), d.cfg.MaxReadBytes)
			d.audit.Log("read_allowed_file", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		data, err := os.ReadFile(safeFile)
		if err != nil {
			d.audit.Log("read_allowed_file", args, false, start, err.Error())
			return mcp.ErrorResult(err.Error())
		}
		d.audit.Log("read_allowed_file", args, true, start, "")
		return mcp.TextResult(string(data))
	}

	// Sliced / line-numbered streaming read (supports reading windows of large files safely).
	sLine := 1
	if startLine != nil {
		sLine = *startLine
	}
	eLine := 0
	if endLine != nil {
		eLine = *endLine
	}
	out, err := readFileLineSlice(safeFile, sLine, eLine, d.cfg.MaxReadBytes)
	if err != nil {
		d.audit.Log("read_allowed_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	d.audit.Log("read_allowed_file", args, true, start, "")
	return mcp.TextResult(out)
}

func (d *Dispatcher) writeAllowedFile(filePath, text string, overwrite bool) mcp.CallToolResult {
	start := time.Now()
	size := int64(len(text))
	args := map[string]any{"filePath": filePath, "overwrite": overwrite, "size": size, "fullAccess": d.cfg.Permissions.FullAccess}

	if !filepath.IsAbs(filePath) {
		msg := "需要绝对路径"
		d.audit.Log("write_allowed_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	if size > d.cfg.MaxReadBytes {
		msg := "文本超出写入大小上限"
		d.audit.Log("write_allowed_file", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	var (
		parent string
		err    error
	)
	if d.cfg.Permissions.FullAccess {
		parent, err = config.ResolveFullAccessPath(filepath.Dir(filePath))
	} else {
		parent, err = config.ResolveAllowedPath(filepath.Dir(filePath), d.cfg.WritableDirectories)
	}
	if err != nil {
		d.audit.Log("write_allowed_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	target := filepath.Join(parent, filepath.Base(filePath))
	existing, statErr := os.Lstat(target)
	if statErr == nil {
		if !overwrite || !existing.Mode().IsRegular() {
			msg := "路径已存在。只能覆盖普通文件，并且需要 overwrite=true"
			d.audit.Log("write_allowed_file", args, false, start, msg)
			return mcp.ErrorResult(msg)
		}
	} else if !os.IsNotExist(statErr) {
		d.audit.Log("write_allowed_file", args, false, start, statErr.Error())
		return mcp.ErrorResult(statErr.Error())
	}

	mode := os.FileMode(0o600)
	if statErr == nil {
		mode = existing.Mode().Perm()
	}

	temp := filepath.Join(parent, ".workbench-"+newUUID())
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		d.audit.Log("write_allowed_file", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	_, writeErr := f.WriteString(text)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(temp)
		errToLog := writeErr
		if errToLog == nil {
			errToLog = closeErr
		}
		d.audit.Log("write_allowed_file", args, false, start, errToLog.Error())
		return mcp.ErrorResult(errToLog.Error())
	}

	defer func() { _ = os.Remove(temp) }()

	if overwrite && statErr == nil {
		if err := os.Rename(temp, target); err != nil {
			d.audit.Log("write_allowed_file", args, false, start, err.Error())
			return mcp.ErrorResult(err.Error())
		}
	} else {
		if err := os.Link(temp, target); err != nil {
			if _, checkErr := os.Lstat(target); os.IsNotExist(checkErr) {
				if renameErr := os.Rename(temp, target); renameErr != nil {
					d.audit.Log("write_allowed_file", args, false, start, renameErr.Error())
					return mcp.ErrorResult(renameErr.Error())
				}
			} else {
				d.audit.Log("write_allowed_file", args, false, start, err.Error())
				return mcp.ErrorResult(err.Error())
			}
		}
	}

	d.audit.Log("write_allowed_file", args, true, start, "")
	return mcp.TextResult(fmt.Sprintf("已写入 %d 字节：%s", size, target))
}

var _ *audit.Logger
