#!/bin/bash
set -euo pipefail

# 验证 Go Peekaboo worker 的 TextEdit 定位、单步编辑、快照一次性校验与回读。
runtime="${TETHER_RUNTIME:-$HOME/.local/share/tether}"
tether_bin="${TETHER_BIN:-$runtime/tether}"
config_path="${TETHER_CONFIG_PATH:-$runtime/config.json}"
test_doc="${1:-$HOME/Documents/Gemini Local/tether-textedit-verify.txt}"
marker="Tether-OK-$(date +%H%M%S)"

if [[ ! -x "$tether_bin" ]]; then
  echo "未找到 $tether_bin，请先运行 ./scripts/install.sh --desktop" >&2
  exit 1
fi

mkdir -p "$(dirname "$test_doc")"
printf 'Initial line\n' > "$test_doc"

echo "1. 检查授权应用列表..."
apps="$("$tether_bin" --config "$config_path" exec '{"operation":"desktop_apps"}')"
echo "$apps"
echo "$apps" | grep -q 'com.apple.TextEdit' || { echo "com.apple.TextEdit 不在 desktopApplications 中" >&2; exit 1; }

echo "2. 打开 TextEdit 测试文档：$test_doc"
/usr/bin/open -a TextEdit "$test_doc"
sleep 1.2

echo "3. 读取 TextEdit 窗口控件与快照..."
inspect1="$("$tether_bin" --config "$config_path" exec '{"operation":"desktop_inspect","app":"com.apple.TextEdit"}')"
snapshot_id="$(printf '%s\n' "$inspect1" | sed -n 's/^Snapshot ID: \(ps1_[a-f0-9]\{32\}\)$/\1/p' | head -n1)"
text_elem="$(printf '%s\n' "$inspect1" | grep -iE 'AXTextArea|text area|text_area' | grep -oE 'elem_[0-9]+' | head -n1 || true)"

if [[ -z "$snapshot_id" ]]; then
  echo "未能从 desktop_inspect 提取 Snapshot ID：" >&2
  echo "$inspect1" >&2
  exit 1
fi
echo "Snapshot ID: $snapshot_id, text_elem: ${text_elem:-<focused>}"

echo "4. 执行单步编辑（写入标记：$marker）..."
if [[ -n "$text_elem" ]]; then
  action_json="$(printf '{"operation":"desktop_action","app":"com.apple.TextEdit","snapshot":"%s","action":"type","element":"%s","text":"%s"}' "$snapshot_id" "$text_elem" "$marker")"
else
  action_json="$(printf '{"operation":"desktop_action","app":"com.apple.TextEdit","snapshot":"%s","action":"type","text":"%s"}' "$snapshot_id" "$marker")"
fi
"$tether_bin" --config "$config_path" exec "$action_json"

echo "5. 验证同一快照不可重复使用（应被拒绝）..."
if "$tether_bin" --config "$config_path" exec "$action_json" >/dev/null 2>&1; then
  echo "错误：已消费的快照被重复接受！" >&2
  exit 1
else
  echo "通过：重复使用同一快照已被正确拒绝。"
fi

echo "6. 重新观察窗口并核对回读内容..."
inspect2="$("$tether_bin" --config "$config_path" exec '{"operation":"desktop_inspect","app":"com.apple.TextEdit"}')"
if printf '%s\n' "$inspect2" | grep -q "$marker"; then
  echo "通过：重新 inspect 成功读回编辑内容 ($marker)。"
else
  echo "警告：重新 inspect 输出中未直接匹配到 $marker，请人工核对输出：" >&2
  printf '%s\n' "$inspect2" | head -n 40 >&2
  exit 1
fi
