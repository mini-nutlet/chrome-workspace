// Thin HTTP client for the local workspace-service running on 127.0.0.1:7878.
import type {
  Workspace,
  Tab,
  Bookmark,
  TabGroup,
  TabGroupTree,
  AutoGroupRule,
  SearchResult,
  Session,
  DuplicateCheck,
} from "./types";

const BASE = "http://127.0.0.1:7878/api";

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    headers: { "Content-Type": "application/json" },
    ...init,
  });
  if (!res.ok) {
    const body = await res.text();
    throw new Error(`API ${res.status}: ${body}`);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

// ── Workspace ──────────────────────────────────────────────────────────

export function listWorkspaces(): Promise<Workspace[]> {
  return request("/workspaces");
}

export function createWorkspace(
  name: string,
  description = "",
  icon = "",
  parentId = 0,
  afterId = 0,
): Promise<Workspace> {
  return request("/workspace", {
    method: "POST",
    body: JSON.stringify({ name, description, icon, parent_id: parentId, after_id: afterId }),
  });
}

export function renameWorkspace(
  id: number,
  name: string,
  description?: string,
  icon?: string,
): Promise<Workspace> {
  return request(`/workspace/${id}`, {
    method: "PATCH",
    body: JSON.stringify({ name, description, icon }),
  });
}

export function deleteWorkspace(id: number): Promise<void> {
  return request(`/workspace/${id}`, { method: "DELETE" });
}

export function reorderWorkspaces(
  items: { id: number; parent_id: number; sort_order: number }[],
): Promise<void> {
  return request("/workspace/reorder", {
    method: "PUT",
    body: JSON.stringify({ items }),
  });
}

// ── Tab ────────────────────────────────────────────────────────────────

export function listTabs(workspaceId: number): Promise<Tab[]> {
  return request(`/tabs?workspace_id=${workspaceId}`);
}

export function upsertTab(tab: Partial<Tab> & { url: string }): Promise<Tab> {
  return request("/tab", {
    method: "POST",
    body: JSON.stringify(tab),
  });
}

export function removeTab(windowId: number, chromeTabId: number, currentWorkspaceId?: number): Promise<void> {
  const qs = currentWorkspaceId ? `?current_workspace_id=${currentWorkspaceId}` : "";
  return request(`/tab/${windowId}/${chromeTabId}${qs}`, { method: "DELETE" });
}

export function findDuplicate(url: string): Promise<DuplicateCheck> {
  return request(`/tab/duplicate?url=${encodeURIComponent(url)}`);
}

/** Sync the active status by URL: deactivates all tabs, then activates
 *  only the tab(s) whose URL hash matches. This is authoritative — it
 *  should be called after any user-initiated tab switch so the backend
 *  doesn't serve stale active status before the background worker fires. */
export function syncActiveByUrl(url: string): Promise<void> {
  return request("/tab/sync-active-by-url", {
    method: "POST",
    body: JSON.stringify({ url }),
  });
}

export function setTabGroup(tabId: number, groupId: number, workspaceId: number): Promise<void> {
  return request(`/tab/${tabId}/group`, {
    method: "PUT",
    body: JSON.stringify({ group_id: groupId, workspace_id: workspaceId }),
  });
}

// ── Tab Group ──────────────────────────────────────────────────────────

export function listTabGroups(workspaceId: number): Promise<TabGroup[]> {
  return request(`/tab-groups?workspace_id=${workspaceId}`);
}

export function createTabGroup(
  workspaceId: number,
  name: string,
  color = "",
): Promise<TabGroup> {
  return request("/tab-group", {
    method: "POST",
    body: JSON.stringify({ workspace_id: workspaceId, name, color }),
  });
}

export function updateTabGroup(
  id: number,
  updates: Partial<Pick<TabGroup, "name" | "color" | "collapsed" | "sort_order">>,
): Promise<TabGroup> {
  return request(`/tab-group/${id}`, {
    method: "PATCH",
    body: JSON.stringify(updates),
  });
}

export function deleteTabGroup(id: number): Promise<void> {
  return request(`/tab-group/${id}`, { method: "DELETE" });
}

export function reorderTabGroups(
  workspaceId: number,
  orderedIds: number[],
): Promise<void> {
  return request("/tab-group/reorder", {
    method: "PUT",
    body: JSON.stringify({ workspace_id: workspaceId, ordered_ids: orderedIds }),
  });
}

export function getTabGroupTree(workspaceId: number): Promise<TabGroupTree> {
  return request(`/tab-group/tree?workspace_id=${workspaceId}`);
}

// ── Bookmark ───────────────────────────────────────────────────────────

export function listBookmarks(workspaceId = 0): Promise<Bookmark[]> {
  return request(`/bookmarks${workspaceId ? `?workspace_id=${workspaceId}` : ""}`);
}

export function createBookmark(
  bookmark: Partial<Bookmark> & { url: string },
): Promise<Bookmark> {
  return request("/bookmark", {
    method: "POST",
    body: JSON.stringify(bookmark),
  });
}

export function deleteBookmark(id: number): Promise<void> {
  return request(`/bookmark/${id}`, { method: "DELETE" });
}

// ── Search ─────────────────────────────────────────────────────────────

export function search(
  query: string,
  workspaceId = 0,
  limit = 30,
): Promise<SearchResult[]> {
  const params = new URLSearchParams({ q: query, limit: String(limit) });
  if (workspaceId) params.set("workspace_id", String(workspaceId));
  return request(`/search?${params}`);
}

// ── Session ────────────────────────────────────────────────────────────

export function saveSession(
  workspaceId: number,
  tabs: Tab[],
): Promise<Session> {
  return request("/session/save", {
    method: "POST",
    body: JSON.stringify({ workspace_id: workspaceId, tabs }),
  });
}

export function restoreSession(workspaceId: number): Promise<Session> {
  return request("/session/restore", {
    method: "POST",
    body: JSON.stringify({ workspace_id: workspaceId }),
  });
}

export function deleteSession(workspaceId: number): Promise<void> {
  return request(`/session/${workspaceId}`, { method: "DELETE" });
}

// ── Auto Group Rules ───────────────────────────────────────────────────

export function listAutoGroupRules(): Promise<AutoGroupRule[]> {
  return request("/auto-group-rules");
}

export function createAutoGroupRule(
  domainPattern: string,
  groupName: string,
  enabled = true,
): Promise<AutoGroupRule> {
  return request("/auto-group-rule", {
    method: "POST",
    body: JSON.stringify({ domain_pattern: domainPattern, group_name: groupName, enabled }),
  });
}

export function updateAutoGroupRule(
  id: number,
  updates: Partial<Pick<AutoGroupRule, "domain_pattern" | "group_name">> & { enabled?: boolean },
): Promise<AutoGroupRule> {
  return request(`/auto-group-rule/${id}`, {
    method: "PATCH",
    body: JSON.stringify(updates),
  });
}

export function deleteAutoGroupRule(id: number): Promise<void> {
  return request(`/auto-group-rule/${id}`, { method: "DELETE" });
}

export function runAutoGroup(): Promise<{ grouped_count: number }> {
  return request("/auto-group/run", { method: "POST" });
}

// ── Browser helpers ────────────────────────────────────────────────────

/** Normalize a URL for comparison: strip www., hash, and trailing slash. */
export function normalizeUrl(u: string): string {
  try {
    const p = new URL(u);
    p.hash = "";
    p.hostname = p.hostname.replace(/^www\./, "");
    if (p.pathname.endsWith("/") && p.pathname.length > 1) {
      p.pathname = p.pathname.slice(0, -1);
    }
    return p.toString();
  } catch { return u; }
}

/**
 * Close the browser tab whose URL matches the given URL.
 * Uses URL matching (not chrome_tab_id) so it works even when the stored
 * chrome_tab_id is stale (tab was closed and reopened in a new session).
 * Returns true if a matching tab was found and closed.
 */
export async function closeBrowserTabByUrl(url: string): Promise<boolean> {
  const allTabs = await chrome.tabs.query({});
  const target = normalizeUrl(url);
  const match = allTabs.find((t) => t.url && normalizeUrl(t.url) === target);
  if (match && match.id != null) {
    await chrome.tabs.remove(match.id);
    return true;
  }
  return false;
}
