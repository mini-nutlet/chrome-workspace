// Background service worker — Tab Monitor + Duplicate Detection + Auto-group + Single NewTab
//
// Optics implemented:
//   Opt1 — Address bar interception: when a tab navigates to an already-open URL,
//          close the new one and switch to the existing tab.
//   Opt3 — Default "Current" workspace: auto-assign tabs to a built-in workspace.
//   Opt5 — Single new-tab page: Ctrl+T reuses the existing newtab override tab.
//   Opt24 — Custom similarity rules from settings override default hash matching.
//   Opt25 — Broadcasts tab changes to extension pages for live UI updates.

const API = "http://127.0.0.1:7878/api";
const NEWTAB_URL = "chrome://newtab/";


// ── similarity rules (Opt 24) ──────────────────────────────────────────

interface SimRule {
  id: string;
  domain_pattern: string;
  rule_type: "ignore_query" | "ignore_hash" | "ignore_path_query";
  enabled: boolean;
}

let simRules: SimRule[] = [];

async function loadSimRules(): Promise<void> {
  return new Promise((resolve) => {
    chrome.storage.local.get("similarityRules", (r) => {
      simRules = (r.similarityRules as SimRule[]) || [];
      resolve();
    });
  });
}

// Listen for rule changes so the worker stays in sync.
chrome.storage.onChanged.addListener((changes) => {
  if (changes["similarityRules"]) {
    simRules = (changes["similarityRules"].newValue as SimRule[]) || [];
  }
});

/** Apply custom similarity rules to normalize a URL before duplicate check. */
function normalizeUrlWithRules(url: string): string {
  try {
    const parsed = new URL(url);
    const domain = parsed.hostname;
    for (const rule of simRules) {
      if (!rule.enabled) continue;
      if (!domain.includes(rule.domain_pattern)) continue;
      switch (rule.rule_type) {
        case "ignore_query":
          return parsed.origin + parsed.pathname;
        case "ignore_hash":
          parsed.hash = "";
          return parsed.toString();
        case "ignore_path_query":
          return parsed.origin + "/";
      }
    }
  } catch { /* not a valid URL, return as-is */ }
  return url;
}

// ── helpers ────────────────────────────────────────────────────────────

async function apiFetch<T = unknown>(path: string, init?: RequestInit): Promise<T | null> {
  try {
    const res = await fetch(`${API}${path}`, {
      headers: { "Content-Type": "application/json" },
      ...init,
    });
    if (!res.ok) return null;
    if (res.status === 204) return null;
    return res.json() as Promise<T>;
  } catch {
    return null;
  }
}

// ── Opt 25: notify frontend of tab changes ─────────────────────────────

function notifyTabsChanged(): void {
  chrome.runtime.sendMessage({ type: "tabs-changed" }).catch(() => {
    // No listeners is fine — pages may not be open.
  });
}

function isNavigable(url: string | undefined): url is string {
  if (!url) return false;
  return url.startsWith("http://") || url.startsWith("https://");
}

function isNewTab(url: string | undefined): boolean {
  if (!url) return true; // newly-created blank tab
  return url === NEWTAB_URL || url === "";
}

function isChromeUrl(url: string | undefined): boolean {
  if (!url) return false;
  return url.startsWith("chrome://") || url.startsWith("chrome-extension://");
}

async function loadCurrentWsId(): Promise<number> {
  return new Promise((resolve) => {
    chrome.storage.local.get("currentWorkspaceId", (r) => {
      resolve((r.currentWorkspaceId as number) || 0);
    });
  });
}

// Ensure we have a "Current" workspace (Opt 3). Returns its id.
async function ensureCurrentWorkspace(): Promise<number> {
  // Try to list workspaces and find "Current".
  const list = await apiFetch<{ id: number; name: string }[]>("/workspaces");
  if (list) {
    const cur = list.find((w) => w.name === "Current");
    if (cur) return cur.id;
  }
  // Create it.
  const created = await apiFetch<{ id: number }>("/workspace", {
    method: "POST",
    body: JSON.stringify({ name: "Current", description: "Auto-tracked tabs", icon: "" }),
  });
  if (created) return created.id;
  return 0;
}

// ── sync helpers ───────────────────────────────────────────────────────

async function syncTab(tab: chrome.tabs.Tab): Promise<void> {
  if (!isNavigable(tab.url)) return;
  const curId = await ensureCurrentWorkspace();

  // Sync to Current workspace.
  await apiFetch("/tab", {
    method: "POST",
    body: JSON.stringify({
      window_id: tab.windowId,
      chrome_tab_id: tab.id,
      workspace_id: curId,
      title: tab.title ?? "",
      url: tab.url,
      active: tab.active || false,
    }),
  });

  // Propagate the active status to ALL workspaces that contain this tab.
  // This is a separate call so that TabPicker/add-tab (which may send
  // stale active=false) doesn't overwrite the real status via Upsert.
  await apiFetch("/tab/sync-active", {
    method: "PATCH",
    body: JSON.stringify({
      window_id: tab.windowId,
      chrome_tab_id: tab.id,
      active: tab.active || false,
    }),
  });
}

async function removeTab(windowId: number, tabId: number): Promise<void> {
  const curId = await ensureCurrentWorkspace();
  await apiFetch(`/tab/${windowId}/${tabId}?current_workspace_id=${curId}`, { method: "DELETE" });
}

// ── duplicate detection (Opt 1 + F004) ─────────────────────────────────
// When a duplicate is detected, shows a notification asking the user
// whether to switch to the existing tab or keep both. No longer auto-closes.

interface PendingDupe {
  newTabId: number;
  newWindowId: number;
  existingTabId: number;
  existingWindowId: number;
  existingUrl: string;
}
const pendingDupes = new Map<string, PendingDupe>();

async function handleDuplicateAndSwitch(tab: chrome.tabs.Tab): Promise<boolean> {
  if (!isNavigable(tab.url) || tab.id == null) return false;

  // Opt 24: Apply custom similarity rules to normalize the URL before checking.
  const normalizedUrl = normalizeUrlWithRules(tab.url!);

  const data = await apiFetch<{
    duplicate: boolean;
    tab: { chrome_tab_id: number; window_id: number; title: string } | null;
  }>(`/tab/duplicate?url=${encodeURIComponent(normalizedUrl)}`);

  if (!data || !data.duplicate || !data.tab) return false;

  // Don't match against itself.
  if (data.tab.chrome_tab_id === tab.id && data.tab.window_id === tab.windowId) {
    return false;
  }

  // Verify the "existing" tab still exists in Chrome.
  try {
    await chrome.tabs.get(data.tab.chrome_tab_id);
  } catch {
    return false; // stale DB entry
  }

  // Store pending duplicate info so the notification buttons can act on it.
  const notifId = `dup-${tab.id}-${Date.now()}`;
  pendingDupes.set(notifId, {
    newTabId: tab.id,
    newWindowId: tab.windowId ?? 0,
    existingTabId: data.tab.chrome_tab_id,
    existingWindowId: data.tab.window_id,
    existingUrl: tab.url!,
  });

  // Show notification with Switch / Keep both buttons.
  try {
    await chrome.notifications.create(notifId, {
      type: "basic",
      iconUrl: "icons/icon128.png",
      title: "Duplicate Page",
      message: `"${data.tab.title || tab.url}" is already open.\nSwitch to the existing tab?`,
      buttons: [
        { title: "Switch to existing" },
        { title: "Keep both" },
      ],
      priority: 2,
    });
  } catch {
    pendingDupes.delete(notifId);
  }

  // Always return false — the tab lives until the user decides.
  return false;
}

// ── Service health check (Opt 14) ──────────────────────────────────────

async function checkServiceHealth(): Promise<void> {
  try {
    const res = await fetch(`${API}/health`);
    const healthy = res.ok;
    chrome.storage.local.set({ serviceHealthy: healthy, serviceCheckedAt: Date.now() });
    if (healthy) {
      console.log("[workspace-bg] Service is healthy");
    }
  } catch {
    chrome.storage.local.set({ serviceHealthy: false, serviceCheckedAt: Date.now() });
    console.warn("[workspace-bg] Service is not reachable");
  }
}

// Periodic health check every 30 seconds.
setInterval(() => checkServiceHealth(), 30_000);

// ── Single new-tab enforcement (Opt 5) ─────────────────────────────────

async function enforceSingleNewTab(newTabId: number | undefined): Promise<void> {
  if (newTabId == null) return;
  try {
    const allNewTabs = await chrome.tabs.query({ url: NEWTAB_URL });
    if (allNewTabs.length <= 1) return;

    // Keep the NEWEST tab (highest id = just created), close the older ones.
    // This eliminates flicker: the user sees the new tab appear naturally,
    // and the old one closes in the background instead of the reverse.
    const sorted = allNewTabs.sort((a, b) => (b.id ?? 0) - (a.id ?? 0));
    const [keep, ...rest] = sorted;
    if (!keep) return;

    // Close older newtabs first (no visual impact since they're in background).
    for (const t of rest) {
      try { if (t.id != null) await chrome.tabs.remove(t.id); } catch { /* ok */ }
    }

    // Focus the kept (newest) tab.
    if (keep.windowId != null && keep.id != null) {
      await chrome.windows.update(keep.windowId, { focused: true });
      await chrome.tabs.update(keep.id, { active: true });
    }
  } catch { /* non-critical */ }
}

// ── Side panel setup (Opt 2) ───────────────────────────────────────────

function setupSidePanel(): void {
  // Clicking the action icon opens the side panel.
  chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(() => {});

  // Disable side panel on chrome:// pages (the API doesn't support it there).
  async function checkSidePanelEligibility(tabId: number | undefined) {
    if (tabId == null) return;
    try {
      const tab = await chrome.tabs.get(tabId);
      const disabled = isChromeUrl(tab.url) || isNewTab(tab.url);
      await chrome.sidePanel.setOptions({
        tabId,
        enabled: !disabled,
      });
    } catch { /* tab may not exist */ }
  }

  chrome.tabs.onActivated.addListener(({ tabId }) => checkSidePanelEligibility(tabId));
  chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
    if (changeInfo.status === "loading" && tab.active) {
      checkSidePanelEligibility(tabId);
    }
  });

  // Initial check for the active tab.
  chrome.tabs.query({ active: true, currentWindow: true }, (tabs) => {
    if (tabs[0]?.id != null) checkSidePanelEligibility(tabs[0].id);
  });
}

// ── event listeners ────────────────────────────────────────────────────

// Opt 5: Single new-tab enforcement
chrome.tabs.onCreated.addListener((tab) => {
  // If this is a new-tab page, enforce singleton.
  if (isNewTab(tab.pendingUrl) || isNewTab(tab.url)) {
    enforceSingleNewTab(tab.id);
    return;
  }

  // Opt 1: Check for duplicates on tab creation.
  if (isNavigable(tab.url)) {
    (async () => {
      const switched = await handleDuplicateAndSwitch(tab);
      if (!switched) {
        await syncTab(tab);
        notifyTabsChanged(); // Opt 25
      }
    })();
  }
});

// Opt 1 + Opt 32: Tab URL changed → sync + notify frontend.
chrome.tabs.onUpdated.addListener(async (tabId, changeInfo, tab) => {
  // Single new-tab enforcement: if a blank tab loads the newtab override.
  if (changeInfo.url && isNewTab(changeInfo.url)) {
    enforceSingleNewTab(tabId);
    return;
  }

  // Opt 1: URL changed → check for duplicates + sync immediately.
  if (changeInfo.url && isNavigable(changeInfo.url)) {
    const switched = await handleDuplicateAndSwitch(tab);
    if (switched) return;

    // Opt 32: User typed a URL in a newtab page → open in a fresh tab.
    if (isNewTab(tab.url) || tab.url === "" || tab.url === NEWTAB_URL) {
      try { await chrome.tabs.remove(tabId!); } catch { /* ok */ }
      await chrome.tabs.create({ url: changeInfo.url });
      return;
    }

    // Sync the URL change immediately (don't wait for "complete").
    if (tab) {
      await syncTab({ ...tab, url: changeInfo.url });
      notifyTabsChanged();
    }
  }

  // Title update or page complete — sync again with full info.
  if ((changeInfo.title || tab?.status === "complete") && isNavigable(tab?.url)) {
    await syncTab(tab!);
    notifyTabsChanged();
  }
});

// Tab closed — remove from backend and notify frontend.
chrome.tabs.onRemoved.addListener(async (tabId, { windowId }) => {
  await removeTab(windowId, tabId);
  notifyTabsChanged();
});

// Tab activated — sync and notify (await sync so backend data is current before frontend refreshes).
chrome.tabs.onActivated.addListener(async (activeInfo) => {
  try {
    const tab = await chrome.tabs.get(activeInfo.tabId);
    await syncTab(tab);
    // Also sync active by URL so ALL workspaces with matching tabs update.
    if (isNavigable(tab.url)) {
      await apiFetch("/tab/sync-active-by-url", {
        method: "POST",
        body: JSON.stringify({ url: tab.url }),
      });
    }
    notifyTabsChanged();
  } catch { /* tab may have closed */ }
});

// Tab detached (dragged out of a window) — notify frontend so it refreshes
// the old window's active tab state.
chrome.tabs.onDetached.addListener((_tabId, _detachInfo) => {
  // The old window's active tab will change; notify frontend to refresh.
  // Also sync the detached tab's former window state.
  notifyTabsChanged();
});

// Tab attached (dropped into a new/existing window) — sync and notify.
chrome.tabs.onAttached.addListener(async (tabId, _attachInfo) => {
  try {
    const tab = await chrome.tabs.get(tabId);
    await syncTab(tab);
    notifyTabsChanged();
  } catch { /* tab may have closed */ }
});

// Window focus changed — notify frontend to refresh active tab state.
chrome.windows.onFocusChanged.addListener(async (windowId) => {
  if (windowId === chrome.windows.WINDOW_ID_NONE) return;
  notifyTabsChanged();
});

// ── duplicate notification: button click handler ────────────────────

function resolveDupe(notifId: string, switchToExisting: boolean) {
  const info = pendingDupes.get(notifId);
  if (!info) return;
  pendingDupes.delete(notifId);

  if (switchToExisting) {
    // Close the new (duplicate) tab and switch to the existing tab.
    chrome.tabs.remove(info.newTabId).catch(() => {});
    chrome.windows.update(info.existingWindowId, { focused: true }).catch(() => {});
    chrome.tabs.update(info.existingTabId, { active: true }).catch(() => {});
  }
  // If "Keep both", just leave both tabs open — the new tab was already synced.
}

chrome.notifications?.onButtonClicked?.addListener?.((notifId, btnIdx) => {
  if (!notifId.startsWith("dup-")) return;
  resolveDupe(notifId, btnIdx === 0); // 0 = Switch, 1 = Keep both
});

// Notification body click → same as "Switch to existing".
chrome.notifications?.onClicked?.addListener?.((notifId) => {
  if (!notifId.startsWith("dup-")) return;
  resolveDupe(notifId, true);
});

// Notification closed (timeout / dismiss) → keep both by default.
chrome.notifications?.onClosed?.addListener?.((notifId) => {
  if (!notifId.startsWith("dup-")) return;
  pendingDupes.delete(notifId); // keep both
});

// ── Quick search shortcut (Opt 28) ────────────────────────────────────

chrome.commands.onCommand.addListener(async (command) => {
  if (command === "quick-search") {
    // Open the side panel if not already open.
    try {
      const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
      if (tab?.id && !isChromeUrl(tab.url)) {
        await chrome.sidePanel.open({ tabId: tab.id });
      }
    } catch { /* side panel may already be open */ }

    // Tell the frontend to focus the search input.
    chrome.runtime.sendMessage({ type: "focus-search" }).catch(() => {});
  }
});

// ── keep-alive ─────────────────────────────────────────────────────────

chrome.alarms.create("keepalive", { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === "keepalive") { /* no-op wake-up */ }
});

// ── startup ────────────────────────────────────────────────────────────

// Sync all open browser tabs to the Current workspace on startup.
// Retries up to 10 times with 2s delay if the service isn't ready yet.
async function syncAllOpenTabs(workspaceId: number): Promise<void> {
  for (let attempt = 0; attempt < 10; attempt++) {
    try {
      // Check service health first.
      const health = await apiFetch<{ status: string }>("/health");
      if (!health || health.status !== "ok") {
        await new Promise((r) => setTimeout(r, 2000));
        continue;
      }

      const tabs = await chrome.tabs.query({});
      let count = 0;
      for (const tab of tabs) {
        if (!isNavigable(tab.url)) continue;
        await apiFetch("/tab", {
          method: "POST",
          body: JSON.stringify({
            window_id: tab.windowId,
            chrome_tab_id: tab.id,
            workspace_id: workspaceId,
            title: tab.title ?? "",
            url: tab.url,
            active: tab.active,
          }),
        });
        count++;
      }
      console.log(`[workspace-bg] Synced ${count} tabs to Current workspace`);
      notifyTabsChanged();
      return;
    } catch {
      // Service not ready — retry after delay.
      await new Promise((r) => setTimeout(r, 2000));
    }
  }
  console.warn("[workspace-bg] Failed to sync open tabs after retries");
}

async function onStartupOrInstall() {
  // Opt 24: Load custom similarity rules.
  await loadSimRules();

  // Opt 3: Ensure "Current" workspace exists and is the default.
  const curId = await ensureCurrentWorkspace();
  if (curId > 0) {
    // If no workspace is currently selected, default to Current.
    const stored = await loadCurrentWsId();
    if (stored <= 0) {
      chrome.storage.local.set({ currentWorkspaceId: curId });
          }
    // Populate Current workspace with all open tabs on startup.
    await syncAllOpenTabs(curId);
  }

  // Opt 2: Side panel on action click.
  setupSidePanel();
}

chrome.runtime.onInstalled.addListener((details) => {
  if (details.reason === "install") {
    chrome.runtime.openOptionsPage();
  }
  onStartupOrInstall();
});

chrome.runtime.onStartup.addListener(() => {
  onStartupOrInstall();
});

// Also run immediately (service worker may have been restarted).
onStartupOrInstall();

console.log("[workspace-bg] service worker started");
