// Shared type definitions that mirror the Go service models.

export interface Workspace {
  id: number;
  parent_id: number;
  sort_order: number;
  name: string;
  description: string;
  icon: string;
  created_at: string;
  updated_at: string;
}

export interface Tab {
  id: number;
  window_id: number;
  chrome_tab_id: number;
  workspace_id: number;
  group_id: number;
  title: string;
  url: string;
  url_hash: string;
  active: boolean;
  is_open?: boolean; // computed: is this tab currently open in the browser
  created_at: string;
  updated_at: string;
}

export interface Bookmark {
  id: number;
  workspace_id: number;
  title: string;
  url: string;
  url_hash: string;
  tags: string;
  created_at: string;
  updated_at: string;
}

export interface TabGroup {
  id: number;
  workspace_id: number;
  name: string;
  color: string;
  collapsed: boolean;
  sort_order: number;
  created_at: string;
  updated_at: string;
}

export interface TabGroupWithTabs extends TabGroup {
  tabs: Tab[];
}

export interface AutoGroupRule {
  id: number;
  domain_pattern: string;
  group_name: string;
  enabled: boolean;
  sort_order: number;
  created_at: string;
  updated_at: string;
}

export interface TabGroupTree {
  groups: TabGroupWithTabs[];
  ungrouped_tabs: Tab[];
}

export interface SearchResult {
  kind: "tab" | "bookmark" | "history";
  id: number;
  title: string;
  url: string;
  workspace_id: number;
  group_id?: number;
  active?: boolean;
  rank: number;
}

export interface Session {
  workspace_id: number;
  tabs: Tab[];
  saved_at: string;
}

export interface DuplicateCheck {
  duplicate: boolean;
  tab: Tab | null;
}

export type SimRuleType = "ignore_query" | "ignore_hash" | "ignore_path_query";

export interface SimilarityRule {
  id: string;
  domain_pattern: string;
  rule_type: SimRuleType;
  enabled: boolean;
}
