# Security Policy

Workbench is a local MCP server and Computer-Use runtime that interacts with local files, shell tasks, browsers, and native macOS desktop applications. Because it runs directly on your host machine, it enforces explicit safety boundaries by default.

## Safety & Permission Model

1. **Least-Privilege Defaults**:
   - File access is restricted to `allowedDirectories` / `writableDirectories` unless `permissions.fullAccess` is explicitly enabled.
   - Desktop control is restricted to `desktopApplications` unless `permissions.anyApp` is explicitly enabled.
2. **macOS TCC & Code Signing**:
   - Native desktop automation requires explicit user consent in **System Settings → Privacy & Security → Accessibility** and **Screen Recording** for `Workbench Desktop.app`.
   - Running `workbench setup --create-signing-cert` creates a local code-signing certificate in your login keychain so rebuilds preserve your existing TCC grants.
3. **High-Risk Action Guard (`confirmRisky`)**:
   - Destructive or sensitive desktop targets (such as deleting, formatting, purchasing, sending, authorizing, or password/security dialogs) are blocked by default unless explicitly confirmed with `confirmRisky=true`.
4. **Physical Emergency Stop**:
   - Press `Esc` or move your mouse cursor more than `180pt` away from the automated cursor position during an action batch to immediately abort execution.
   - You can also run `workbench desktop stop` at any time to clear pending actions.
5. **Audit Logging**:
   - All operations are logged to `logFile` (JSONL) with automatic redaction of sensitive HTTP headers (`Authorization`, `Cookie`, `X-API-Key`, etc.).

## Reporting a Vulnerability

If you discover a security issue in Workbench, please report it privately via GitHub Security Advisories on the `wen-haoming/workbench` repository instead of opening a public issue.

Please include:
- A clear description of the issue and affected component (`mcp`, `desktop`, `browser`, `files`, `tasks`).
- Reproduction steps and your OS / Workbench version (`workbench version`).
- Any suggested fix if known.
