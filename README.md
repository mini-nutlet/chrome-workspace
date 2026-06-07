# Workspace Browser Companion

以 Workspace 替代传统 Tab 管理模型的浏览器辅助工具，帮助开发者快速找到标签页、避免重复打开、按任务空间管理上下文。

## 架构

```
Browser
  ↓ Chrome API (tabs, windows, notifications)
Extension (React + TypeScript + Vite, Manifest V3)
  ↓ HTTP (127.0.0.1:7878)
Go Service (Chi Router + SQLite + FTS5)
```

## 功能

| 编号 | 功能 | 说明 |
|------|------|------|
| F001 | Workspace CRUD | 创建/删除/重命名/切换 Workspace，支持嵌套树形结构 |
| F002 | 标签页搜索 | FTS5 全文搜索（标题 + URL），跨 Workspace |
| F003 | 会话保存/恢复 | 一键保存当前 Workspace 所有标签，支持恢复 |
| F004 | 重复标签检测 | 打开相同 URL 时弹窗确认：跳转已有 / 保留两个 |
| F005 | 收藏资源 | 按 Workspace 管理书签 |
| — | 自动分组 | 按域名规则自动将标签归入对应 Group |
| — | 标签页签 | 可将任意标签页签（Snapshot）到指定 Workspace，不受原标签 URL 变化影响 |
| — | 多窗口支持 | 仅聚焦窗口的活跃标签显示 ACTIVE 状态 |
| — | Current Workspace | 自动追踪所有打开的浏览器标签页 |

## 交互特性

- **Add Tabs 面板**：点击 "+" 添加标签到 Workspace；点击标签行可预览跳转（不关闭面板）；列表 2 秒自动刷新 + 后台推送
- **重复检测**：打开已存在 URL 时弹出 Chrome 通知，用户可选择「Switch to existing」或「Keep both」
- **Current Workspace**：Group 均为自动生成，不支持删除，仅支持一键关闭整个 Group
- **Ungrouped 保护**：内置 "Ungrouped" 分组不可删除，新标签默认归入此组

## 快速开始

### 前置条件

- Go 1.24+
- Node.js 20+
- npm 10+
- Chrome 浏览器

### 构建

```powershell
# 一键构建
.\build.ps1

# 只构建某一部分
.\build.ps1 -SkipExtension   # 仅 Go Service
.\build.ps1 -SkipService     # 仅 Chrome Extension
```

### 启动 Go Service

```powershell
cd service
.\workspace-service.exe
# 监听 127.0.0.1:7878，数据存储在 %APPDATA%\workspace-service\workspace.db
```

可自定义数据目录：

```powershell
$env:WORKSPACE_DATA_DIR = "D:\my-data"
.\workspace-service.exe
```

### 安装 Chrome Extension

1. 打开 `chrome://extensions/`
2. 开启「开发者模式」
3. 点击「加载已解压的扩展程序」
4. 选择 `extension/dist` 目录
5. 打开新标签页或点击工具栏图标即可看到 Workspace UI

## API

### Workspace
| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/workspaces` | 列出所有 Workspace |
| POST | `/api/workspace` | 创建 Workspace（支持 parent_id, after_id） |
| PATCH | `/api/workspace/{id}` | 更新 Workspace（名称/图标/父级） |
| DELETE | `/api/workspace/{id}` | 删除 Workspace（级联清理 junction） |
| PUT | `/api/workspace/reorder` | 拖拽排序 Workspace |

### Tab
| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/tabs?workspace_id=` | 按 Workspace 列出标签 |
| POST | `/api/tab` | 同步/添加标签（支持 snapshot 模式） |
| DELETE | `/api/tab/{window}/{chromeTabID}` | 移除标签（Current 删除 junction，其他 Workspace 标记 inactive） |
| GET | `/api/tab/duplicate?url=` | 检查重复标签 |
| PUT | `/api/tab/{id}/group` | 设置标签所属 Group |
| PATCH | `/api/tab/sync-active` | 同步标签活跃状态到所有 Workspace |
| POST | `/api/tab/sync-active-by-url` | 按 URL 批量同步活跃状态 |

### Tab Group
| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/tab-groups?workspace_id=` | 列出 Workspace 所有分组 |
| POST | `/api/tab-group` | 创建分组 |
| PATCH | `/api/tab-group/{id}` | 更新分组（名称/颜色/折叠） |
| DELETE | `/api/tab-group/{id}` | 删除分组（Ungrouped 不可删除） |
| PUT | `/api/tab-group/reorder` | 拖拽排序分组 |
| GET | `/api/tab-group/tree?workspace_id=` | 获取分组树（含标签列表 + ungrouped_tabs） |

### Bookmark
| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/bookmarks?workspace_id=` | 列出收藏 |
| POST | `/api/bookmark` | 添加收藏 |
| DELETE | `/api/bookmark/{id}` | 删除收藏 |

### Search & Session
| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/search?q=&workspace_id=&limit=` | FTS5 统一搜索（Tab + Bookmark） |
| POST | `/api/session/save` | 保存 Workspace 会话 |
| POST | `/api/session/restore` | 恢复 Workspace 会话 |
| DELETE | `/api/session/{workspaceID}` | 删除会话 |

### Other
| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/health` | 健康检查 |
| GET | `/api/auto-group-rules` | 列出自动分组规则 |
| POST | `/api/auto-group/run` | 手动触发自动分组 |

## 数据库

SQLite，使用顺序迁移系统（`service/internal/db/migrations.go`）：

| Migration | 说明 |
|-----------|------|
| 001 | 初始 Schema（workspace, tab, bookmark, FTS, session） |
| 002 | Tab Group + Auto Group Rule 表 |
| 003 | 预置自动分组规则 |
| 004 | Workspace 添加 parent_id（树形结构） |
| 005 | Workspace 添加 sort_order |
| 006 | tab_workspace junction 表（多对多） |
| 007 | junction 表添加 per-workspace group_id |
| 008 | 为每个 Workspace 创建默认 "Ungrouped" 分组 |

## 安全

- Go Service **仅监听 127.0.0.1**，禁止公网访问
- CORS 仅允许 `localhost` 和 `chrome-extension://` 来源
- 全部数据本地存储，不上传任何用户数据

## 项目结构

```
chrome-workspace/
├── service/                     # Go Service
│   ├── cmd/workspace-service/   # 入口 (main.go)
│   └── internal/
│       ├── api/                 # HTTP 处理器 (server.go)
│       ├── db/                  # SQLite + 迁移 (db.go, migrate.go, migrations.go)
│       ├── models/              # 数据模型 (models.go)
│       └── service/             # 业务逻辑
│           ├── workspace.go     # Workspace CRUD + 树形管理
│           ├── tab.go           # Tab upsert/sync/group/junction
│           ├── tabgroup.go      # Tab Group CRUD
│           ├── autogroup.go     # 自动分组规则
│           ├── bookmark.go      # 收藏管理
│           ├── search.go        # FTS5 搜索
│           ├── session.go       # 会话保存/恢复
│           └── urlutil/         # URL 规范化 + 哈希
├── extension/                   # Chrome Extension (Manifest V3)
│   ├── src/
│   │   ├── background/          # Service Worker (Tab Monitor + 重复检测 + 自动分组)
│   │   ├── newtab/              # New Tab 页面
│   │   ├── sidepanel/           # Side Panel 页面
│   │   ├── components/          # React 组件
│   │   │   ├── MainContent.tsx  # 主内容区
│   │   │   ├── GroupedTabList.tsx # 分组标签列表
│   │   │   ├── DroppableGroup.tsx # 可拖放分组卡片
│   │   │   ├── DraggableTab.tsx # 可拖放标签行
│   │   │   ├── TabPicker.tsx    # 标签选择器（Add Tabs）
│   │   │   ├── OpenTabs.tsx     # 已打开标签
│   │   │   ├── ResultList.tsx   # 搜索结果列表
│   │   │   └── Icons.tsx        # SVG 图标
│   │   └── lib/
│   │       ├── api.ts           # API 客户端 + 浏览器辅助
│   │       ├── types.ts         # TypeScript 类型定义
│   │       ├── constants.ts     # 常量
│   │       └── context.tsx      # React Context 状态管理
│   ├── public/
│   │   ├── manifest.json
│   │   └── icons/
│   └── vite.config.ts
├── SPEC.md                      # 产品规格
├── DESIGN.md                    # 技术设计
├── build.ps1                    # 构建脚本
└── README.md
```

## License

MIT
