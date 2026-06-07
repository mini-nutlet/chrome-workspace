# Workspace Browser Companion — Product Specification

## 1. 项目背景

现代开发者通常同时进行多个任务：BurpSuite 插件开发、IDEA 插件开发、AI 研究、技术学习、工作项目等。浏览器往往会积累数十至数百个标签页。

现有解决方案主要关注标签页分组/保存/恢复，但未解决以下核心问题：

1. 找不到已打开的标签页
2. 重复打开相同页面
3. 缺少任务上下文管理
4. 标签页与知识库脱节
5. 浏览器长期占用大量内存

因此设计 **Workspace Browser Companion**，通过 Workspace 模型替代传统 Tab 管理模型。

## 2. 产品目标

### 核心目标

- 快速找到已打开标签页（FTS5 搜索）
- 避免重复打开页面（URL Hash 检测 + 用户确认）
- 以 Workspace 管理任务上下文
- 降低浏览器内存占用
- 本地化存储全部数据

### 非目标 (V1)

云同步、AI 总结、多人协作、浏览器替代品。

## 3. 核心概念

### Workspace

Workspace 表示一个任务空间。支持嵌套树形结构（parent_id, sort_order）。

示例：
- Workspace: Burp → 包含 Burp API、Github、Payload Collection
- Workspace: IDEA Plugin → 包含 JetBrains SDK、UI DSL 文档、Issue 跟踪

### Current Workspace（Opt 3）

特殊的自动追踪 Workspace（name="Current"），始终存在，自动收集所有打开的浏览器标签页。Group 由域名规则自动生成。

### Tab Snapshot

将标签"钉"到普通 Workspace 时，创建独立快照（chrome_tab_id 为负值）。原标签导航 URL 变化不影响快照。Current Workspace 中的标签为实时追踪模式。

### Resource

统一资源对象。类型：Tab、Bookmark、History（未来）、Note（未来）。统一索引与搜索。

## 4. 用户场景

| 场景 | 描述 |
|------|------|
| 场景 1 | 打开新标签页 → 发现已打开 → 通知确认 → 跳转已有或保留两个 |
| 场景 2 | 切换工作内容 → 点击 Workspace → 自动恢复全部标签 |
| 场景 3 | 浏览器占用过高 → Archive Workspace → 保存会话 → 关闭标签 → 需要时恢复 |
| 场景 4 | 从 Add Tabs 面板预览标签 → 点击跳转确认 → 点击 "+" 添加到 Workspace |

## 5. 功能清单

### F001 Workspace 管理 ✅

- 创建/删除/重命名/切换 Workspace
- 树形嵌套（parent_id, sort_order）
- 拖拽排序
- 子 Workspace 卡片展示

### F002 标签页搜索 ✅

- FTS5 全文搜索（标题 + URL）
- 跨 Workspace 搜索
- 按 kind 分类展示（Tab / Bookmark）
- 已打开标签优先排序

### F003 会话保存/恢复 ✅

- 保存当前 Workspace 所有标签
- 一键恢复（智能去重：已打开的跳过）
- 删除会话

### F004 重复标签检测 ✅

- URL Hash 快速匹配
- 自定义相似规则（ignore_query / ignore_hash / ignore_path_query）
- Chrome Notification 弹窗确认：「Switch to existing」/「Keep both」
- 通知超时默认保留两者

### F005 收藏资源 ✅

- 按 Workspace 添加/删除书签
- 支持 tags 字段

### 自动分组 ✅

- 域名规则自动归类（如 github.com → "GitHub"）
- 支持启用/禁用规则
- Current Workspace 中 Group 自动生成，不支持手动删除（仅支持关闭全部）

### Add Tabs 面板 ✅

- 列出所有浏览器标签页
- Available 区域：点击行预览跳转，点击 "+" 添加到 Workspace（Snapshot 模式）
- Added 区域：点击行跳转到已打开的浏览器标签
- 列表动态刷新（2s 轮询 + tabs-changed 推送）
- 支持拖放到指定 Group

### 多窗口支持 ✅

- 仅聚焦窗口的活跃标签显示 ACTIVE 状态
- 跨窗口切换时正确同步活跃状态

### Ungrouped 保护 ✅

- 内置 "Ungrouped" 分组不可删除
- 新标签默认归入 Ungrouped
- Ungrouped 分组缺失时自动重建

## 6. UI 布局

### Side Panel

```
┌───────────────────────────┐
│ [Workspace Name]  ⚙ ⚡ 🌙 │  ← Header
├───────────────────────────┤
│ Groups                      │
│  ┌─ GitHub ───── [5] ✕ ─┐ │
│  │  🔹 repo page  ACTIVE │ │
│  │  🔹 PR page           │ │
│  └───────────────────────┘ │
│  ┌─ Ungrouped ─── [8] ──┐ │
│  │  🔹 google.com        │ │
│  └───────────────────────┘ │
│  ┌─ Stack Overflow [3] ─┐ │
│  │  ...                  │ │
│  └───────────────────────┘ │
├───────────────────────────┤
│ Ungrouped tabs (fallback)  │  ← 仅在 Ungrouped 组缺失时显示
└───────────────────────────┘
```

### Add Tabs Panel (右侧弹出)

```
┌──────────────────────────┐
│ Add Tabs              ✕  │
├──────────────────────────┤
│ Available (12)            │
│  🔹 example.com     [+]  │
│  🔹 docs.rs         [+]  │
├──────────────────────────┤
│ Added (3)                 │
│  🔹 github.com       ✓   │
│  🔹 stackoverflow    ✓   │
└──────────────────────────┘
```

## 7. 数据模型

### Workspace
| 字段 | 类型 | 说明 |
|------|------|------|
| id | INTEGER | 主键 |
| parent_id | INTEGER | 父 Workspace ID（0 = 根级） |
| sort_order | INTEGER | 排序 |
| name | TEXT | 名称 |
| description | TEXT | 描述 |
| icon | TEXT | 图标 emoji / 字符 |

### Tab（共享行 + Junction）
| 字段 | 类型 | 说明 |
|------|------|------|
| id | INTEGER | 主键 |
| window_id | INTEGER | Chrome 窗口 ID |
| chrome_tab_id | INTEGER | Chrome 标签 ID（Snapshot 为负值） |
| title | TEXT | 标题 |
| url | TEXT | URL |
| url_hash | TEXT | URL 规范化哈希 |
| active | INTEGER | 活跃状态 |

### tab_workspace（Junction, M:N）
| 字段 | 类型 | 说明 |
|------|------|------|
| tab_id | INTEGER | FK → tab.id |
| workspace_id | INTEGER | FK → workspace.id |
| active | INTEGER | Per-workspace 活跃状态 |
| group_id | INTEGER | Per-workspace 分组 ID |
| added_at | TEXT | 添加时间 |

### TabGroup
| 字段 | 类型 | 说明 |
|------|------|------|
| id | INTEGER | 主键 |
| workspace_id | INTEGER | 所属 Workspace |
| name | TEXT | 分组名 |
| color | TEXT | 分组颜色 |
| collapsed | INTEGER | 折叠状态 |
| sort_order | INTEGER | 排序 |

## 8. 性能目标

| 指标 | 目标 |
|------|------|
| 启动时间 | < 300ms |
| 搜索响应 | < 50ms |
| SQLite 数据量 | 100,000 条记录 |
| Go Service 内存 | < 50MB |
| Extension 内存 | < 30MB |

## 9. V2 规划

- AI 标签归类
- AI Workspace 推荐
- Obsidian / Github / BurpSuite / IDEA 集成
- 全局搜索
- 标签页历史时间线

## 10. V3 规划

Workspace OS — 统一管理浏览器标签页、Obsidian、Github、本地项目、AI 对话，形成开发者个人工作台。
