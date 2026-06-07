# Workspace Browser Companion — Technical Design

## 技术栈

| 层 | 技术 |
|----|------|
| Frontend | Chrome Extension Manifest V3, React 18, TypeScript, Vite |
| Backend | Go 1.24+, Chi Router, SQLite (modernc.org/sqlite) |
| Search | SQLite FTS5 |
| Storage | SQLite (单文件), 本地文件系统 |

## 系统架构

```
┌─────────────────────────────────────────────────────┐
│ Browser                                              │
│  ├─ chrome.tabs API (onCreated/Updated/Removed/…)   │
│  ├─ chrome.windows API (onFocusChanged)              │
│  ├─ chrome.notifications API (duplicate alerts)      │
│  └─ chrome.sidePanel API (side panel open/close)     │
└────────────┬────────────────────────────────────────┘
             │ HTTP (127.0.0.1:7878)
┌────────────▼────────────────────────────────────────┐
│ Go Service                                           │
│  ├─ api/server.go      HTTP handlers (Chi router)    │
│  ├─ service/*.go       Business logic                │
│  ├─ db/migrations.go   Sequential DDL migrations     │
│  ├─ db/migrate.go      Migration runner              │
│  └─ models/models.go   Data structures               │
└────────────┬────────────────────────────────────────┘
             │
┌────────────▼────────────────────────────────────────┐
│ SQLite (workspace.db)                                │
│  ├─ workspace          + parent_id, sort_order       │
│  ├─ tab                + window_id, chrome_tab_id    │
│  ├─ tab_workspace      Junction (M:N tab↔workspace)  │
│  ├─ tab_group          Per-workspace groups          │
│  ├─ auto_group_rule    Domain → group mapping        │
│  ├─ bookmark           Per-workspace bookmarks       │
│  ├─ session            Workspace session snapshots   │
│  ├─ tab_fts / bookmark_fts  FTS5 virtual tables      │
│  └─ migrations         Applied migration tracking    │
└─────────────────────────────────────────────────────┘
```

## 数据模型

### tab_workspace Junction（核心设计）

一个 Tab 可属于多个 Workspace（M:N），通过 `tab_workspace` 表管理：

```
tab ──< tab_workspace >── workspace

tab_workspace:
  tab_id       FK → tab.id
  workspace_id FK → workspace.id
  active       Per-workspace active flag
  group_id     Per-workspace group assignment
  added_at     When the tab was linked

PRIMARY KEY (tab_id, workspace_id)
```

- **Current Workspace**：实时追踪浏览器标签，URL/标题随浏览器更新
- **其他 Workspace**：Snapshot 模式（独立行，chrome_tab_id 为负值），不受原标签 URL 变化影响

### 活跃状态管理

三层防线确保 ACTIVE 状态正确：

1. **POST /tab/sync-active-by-url** — 权威来源：deactivate all → activate matching URL
2. **PATCH /tab/sync-active** — per-tab 同步：按 chrome_tab_id 更新所有 Workspace
3. **Frontend cross-reference** — 仅用聚焦窗口的活跃标签做兜底（多窗口场景）

## 扩展架构

### Background Service Worker

```
chrome.tabs events         chrome.windows events
  │                         │
  ├─ onCreated ─────────────┤
  ├─ onUpdated ─────────────┤
  ├─ onRemoved ─────────────┤
  ├─ onActivated ───────────┤
  │                         ├─ onFocusChanged
  ▼                         ▼
  syncTab() / removeTab()   notifyTabsChanged()
  │                         │
  ▼                         ▼
  POST /api/tab             chrome.runtime.sendMessage
  PATCH /api/tab/sync-active  → frontend refreshTree()
  POST /api/tab/sync-active-by-url
```

### Side Panel UI

```
┌──────────────────────────────────┐
│ Header: Workspace name + actions │
├──────────────────────────────────┤
│ Tab Groups (auto-generated)      │
│  ├─ GitHub        [5 tabs]  ✕   │
│  ├─ Stack Overflow [3 tabs] ✕   │
│  └─ Ungrouped     [8 tabs]      │
├──────────────────────────────────┤
│ Search Results (when searching)  │
└──────────────────────────────────┘
```

### TabPicker (Add Tabs Panel)

```
┌──────────────────────────┐
│ Add Tabs              ✕  │
├──────────────────────────┤
│ Available (12)            │
│  🔹 google.com     [+]   │  ← click row = preview; click + = add
│  🔹 github.com     [+]   │
├──────────────────────────┤
│ Added (3)                 │
│  🔹 stackoverflow.com ✓  │  ← click row = jump to browser tab
│  🔹 docs.rs          ✓   │
└──────────────────────────┘
```

## 迁移系统

顺序迁移，幂等执行，事务包裹。每次迁移记录在 `migrations` 表中：

```
migrations:
  id   INTEGER PRIMARY KEY
  name TEXT NOT NULL
  applied_at TEXT DEFAULT datetime('now')
```

当前共 8 个迁移（见 `migrations.go`），覆盖从初始 Schema 到默认 Ungrouped 分组的全部 DDL。

## 安全

- 仅监听 `127.0.0.1:7878`
- CORS 仅允许 `chrome-extension://` 和 `http://localhost`
- 所有数据本地存储，零网络上传
- 无账户系统，无遥测

## 发布

- **Windows**: `workspace-service.exe`（Go 编译产物）
- **Extension**: `extension/dist/` 目录，开发者模式加载
- 无需云服务，无需账户
