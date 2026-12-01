//go:build darwin

package tools

import (
	"fmt"
	"strings"

	"tether/internal/desktop"
)

type inspectDiffChange struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	BeforeName  string `json:"beforeName,omitempty"`
	AfterName   string `json:"afterName,omitempty"`
	BeforeValue string `json:"beforeValue,omitempty"`
	AfterValue  string `json:"afterValue,omitempty"`
}

type inspectDiff struct {
	TitleChanged   *map[string]string    `json:"titleChanged,omitempty"`
	Added          []desktop.ElementInfo `json:"added,omitempty"`
	Removed        []desktop.ElementInfo `json:"removed,omitempty"`
	Changed        []inspectDiffChange   `json:"changed,omitempty"`
	UnchangedCount int                   `json:"unchangedCount"`
}

func computeInspectDiff(before *desktopSnapshot, after *desktop.InspectResult) *inspectDiff {
	if before == nil || after == nil {
		return nil
	}
	d := &inspectDiff{}
	if before.Title != after.Title {
		m := map[string]string{"before": before.Title, "after": after.Title}
		d.TitleChanged = &m
	}
	afterMap := make(map[string]desktop.ElementInfo, len(after.Elements))
	for _, e := range after.Elements {
		afterMap[e.ID] = e
	}
	for _, cur := range after.Elements {
		prev, existed := before.Elements[cur.ID]
		if !existed {
			d.Added = append(d.Added, cur)
			continue
		}
		if prev.Name != cur.Name || prev.Value != cur.Value || prev.Role != cur.Role {
			d.Changed = append(d.Changed, inspectDiffChange{
				ID:          cur.ID,
				Role:        cur.Role,
				BeforeName:  prev.Name,
				AfterName:   cur.Name,
				BeforeValue: prev.Value,
				AfterValue:  cur.Value,
			})
		} else {
			d.UnchangedCount++
		}
	}
	for _, prev := range before.RawElements {
		if _, stillThere := afterMap[prev.ID]; !stillThere {
			d.Removed = append(d.Removed, desktop.ElementInfo{
				ID:    prev.ID,
				Role:  prev.Role,
				Name:  prev.Name,
				Value: prev.Value,
			})
		}
	}
	return d
}

func diffInspect(before *desktopSnapshot, after *desktop.InspectResult) (string, string) {
	if after == nil {
		return "unconfirmed", "未能回读窗口控件树"
	}
	var changes []string
	if before.Title != after.Title {
		changes = append(changes, fmt.Sprintf("窗口标题变化: %q -> %q", before.Title, after.Title))
	}
	afterMap := make(map[string]desktop.ElementInfo, len(after.Elements))
	for _, e := range after.Elements {
		afterMap[e.ID] = e
	}
	if len(before.RawElements) != len(after.Elements) {
		changes = append(changes, fmt.Sprintf("控件数量变化: %d -> %d", len(before.RawElements), len(after.Elements)))
	}
	for _, prev := range before.RawElements {
		cur, ok := afterMap[prev.ID]
		if !ok {
			continue
		}
		if prev.Value != cur.Value {
			changes = append(changes, fmt.Sprintf("%s(%s) 值变化: %q -> %q", prev.ID, prev.Name, prev.Value, cur.Value))
		} else if prev.Name != cur.Name {
			changes = append(changes, fmt.Sprintf("%s 名称变化: %q -> %q", prev.ID, prev.Name, cur.Name))
		}
		if len(changes) >= 5 {
			break
		}
	}
	if len(changes) > 0 {
		return "observed_change", strings.Join(changes, "; ")
	}
	return "event_sent", "已发送操作事件，未检测到控件树值变化"
}
