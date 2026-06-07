// Package api exposes the workspace-service HTTP API. Every handler is a
// thin adapter over the service package; the goal is that the business
// logic stays testable without a router.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"workspace-service/internal/models"
	"workspace-service/internal/service"
	"workspace-service/internal/service/urlutil"
)

// Server bundles the service-layer dependencies the handlers need.
type Server struct {
	Workspaces *service.WorkspaceService
	Tabs       *service.TabService
	TabGroups  *service.TabGroupService
	AutoGroups *service.AutoGroupRuleService
	Bookmarks  *service.BookmarkService
	Search     *service.SearchService
	Sessions   *service.SessionService
}

// Router builds the chi router with all routes mounted under /api.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(15 * time.Second))
	r.Use(corsLocal)

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", s.handleHealth)

		// workspace
		r.Get("/workspaces", s.handleListWorkspaces)
		r.Post("/workspace", s.handleCreateWorkspace)
		r.Patch("/workspace/{id}", s.handleRenameWorkspace)
		r.Delete("/workspace/{id}", s.handleDeleteWorkspace)
		r.Put("/workspace/reorder", s.handleReorderWorkspaces)

		// tab
		r.Get("/tabs", s.handleListTabs)
		r.Post("/tab", s.handleUpsertTab)
		r.Delete("/tab/{window}/{chromeTabID}", s.handleRemoveTab)
		r.Get("/tab/duplicate", s.handleFindDuplicate)
		r.Put("/tab/{id}/group", s.handleSetTabGroup)
		r.Patch("/tab/sync-active", s.handleSyncActive)
			r.Post("/tab/sync-active-by-url", s.handleSyncActiveByURL)

		// tab group
		r.Get("/tab-groups", s.handleListTabGroups)
		r.Post("/tab-group", s.handleCreateTabGroup)
		r.Patch("/tab-group/{id}", s.handleUpdateTabGroup)
		r.Delete("/tab-group/{id}", s.handleDeleteTabGroup)
		r.Put("/tab-group/reorder", s.handleReorderTabGroups)
		r.Get("/tab-group/tree", s.handleTabGroupTree)

		// bookmark
		r.Get("/bookmarks", s.handleListBookmarks)
		r.Post("/bookmark", s.handleCreateBookmark)
		r.Delete("/bookmark/{id}", s.handleDeleteBookmark)

		// search
		r.Get("/search", s.handleSearch)

		// session
		r.Get("/session/{workspaceID}", s.handleGetSession)
		r.Post("/session/save", s.handleSessionSave)
		r.Post("/session/restore", s.handleSessionRestore)
		r.Delete("/session/{workspaceID}", s.handleSessionDelete)

		// auto-group rules
		r.Get("/auto-group-rules", s.handleListAutoGroupRules)
		r.Post("/auto-group-rule", s.handleCreateAutoGroupRule)
		r.Patch("/auto-group-rule/{id}", s.handleUpdateAutoGroupRule)
		r.Delete("/auto-group-rule/{id}", s.handleDeleteAutoGroupRule)
		r.Post("/auto-group/run", s.handleAutoGroupRun)
	})
	return r
}

// ── helpers ───────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	payload = nilSliceToEmpty(payload)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("api: encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parseID(r *http.Request, key string) (int64, error) {
	raw := chi.URLParam(r, key)
	return strconv.ParseInt(raw, 10, 64)
}

func nilSliceToEmpty(v any) any {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		rv = reflect.MakeSlice(rv.Type(), 0, 0)
		return rv.Interface()
	}
	return v
}

// ── health ────────────────────────────────────────────────────────────

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "time": time.Now().UTC()})
}

// ── workspace handlers ────────────────────────────────────────────────

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	out, err := s.Workspaces.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type createWorkspaceReq struct {
	ParentID    int64  `json:"parent_id"`
	AfterID     int64  `json:"after_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	var req createWorkspaceReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	ws, err := s.Workspaces.Create(r.Context(), req.Name, req.Description, req.Icon, req.ParentID, req.AfterID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, ws)
}

func (s *Server) handleRenameWorkspace(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req createWorkspaceReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	ws, err := s.Workspaces.Rename(r.Context(), id, req.Name, req.Description, req.Icon, req.ParentID)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "workspace not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Workspaces.Delete(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "workspace not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) handleReorderWorkspaces(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []struct {
			ID        int64 `json:"id"`
			ParentID  int64 `json:"parent_id"`
			SortOrder int   `json:"sort_order"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.Workspaces.Reorder(r.Context(), req.Items); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── tab handlers ──────────────────────────────────────────────────────

func (s *Server) handleListTabs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if wsRaw := q.Get("workspace_id"); wsRaw != "" {
		wsID, err := strconv.ParseInt(wsRaw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid workspace_id")
			return
		}
		tabs, err := s.Tabs.ListByWorkspace(r.Context(), wsID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tabs)
		return
	}
	if winRaw := q.Get("window_id"); winRaw != "" {
		winID, err := strconv.ParseInt(winRaw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid window_id")
			return
		}
		tabs, err := s.Tabs.ListByWindow(r.Context(), winID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tabs)
		return
	}
	writeError(w, http.StatusBadRequest, "window_id or workspace_id is required")
}

func (s *Server) handleUpsertTab(w http.ResponseWriter, r *http.Request) {
	var t models.Tab
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if t.URL == "" {
		writeError(w, http.StatusBadRequest, "url is required")
		return
	}
	// Remember the requested workspace_id for auto-grouping.
	// The tab row's workspace_id may differ (e.g., tab was first synced to Current).
	reqWorkspaceID := t.WorkspaceID
	reqGroupID := t.GroupID

	out, err := s.Tabs.Upsert(r.Context(), t)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Auto-group after upsert if the tab is ungrouped and belongs to a workspace.
	// Use the REQUEST's workspace_id, not the tab row's, so auto-grouping
	// creates groups in the correct workspace.
	if reqGroupID == 0 && reqWorkspaceID > 0 && s.AutoGroups != nil {
		out.WorkspaceID = reqWorkspaceID
		s.AutoGroups.AutoGroupTab(r.Context(), out)
		// Re-read to pick up the new group_id.
		if updated, err := s.Tabs.Get(r.Context(), out.ID); err == nil {
			out = updated
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRemoveTab(w http.ResponseWriter, r *http.Request) {
	win, err1 := strconv.ParseInt(chi.URLParam(r, "window"), 10, 64)
	ctab, err2 := strconv.ParseInt(chi.URLParam(r, "chromeTabID"), 10, 64)
	if err1 != nil || err2 != nil {
		writeError(w, http.StatusBadRequest, "invalid ids")
		return
	}
	// Current workspace ID from query param — tabs are only removed from
	// Current; other workspaces keep the tab but mark it inactive.
	curWsID, _ := strconv.ParseInt(r.URL.Query().Get("current_workspace_id"), 10, 64)
	if err := s.Tabs.Remove(r.Context(), win, ctab, curWsID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) handleFindDuplicate(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("url")
	if raw == "" {
		writeError(w, http.StatusBadRequest, "url is required")
		return
	}
	hash := urlutil.Hash(raw)
	tab, ok, err := s.Tabs.FindDuplicate(r.Context(), hash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"duplicate": ok, "tab": tab})
}

func (s *Server) handleSetTabGroup(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		GroupID     int64 `json:"group_id"`
		WorkspaceID int64 `json:"workspace_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.Tabs.SetGroup(r.Context(), id, req.WorkspaceID, req.GroupID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncActive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WindowID    int64 `json:"window_id"`
		ChromeTabID int64 `json:"chrome_tab_id"`
		Active      bool  `json:"active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	tabID, err := s.Tabs.FindByChromeTab(r.Context(), req.WindowID, req.ChromeTabID)
	if err != nil || tabID == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	s.Tabs.SyncActiveToAllWorkspaces(r.Context(), tabID, req.Active)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncActiveByURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if req.URL == "" {
		writeError(w, http.StatusBadRequest, "url is required")
		return
	}
	if err := s.Tabs.SyncActiveByURL(r.Context(), req.URL); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── tab group handlers ────────────────────────────────────────────────

func (s *Server) handleListTabGroups(w http.ResponseWriter, r *http.Request) {
	wsID, _ := strconv.ParseInt(r.URL.Query().Get("workspace_id"), 10, 64)
	if wsID == 0 {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return
	}
	out, err := s.TabGroups.List(r.Context(), wsID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateTabGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID int64  `json:"workspace_id"`
		Name        string `json:"name"`
		Color       string `json:"color"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	out, err := s.TabGroups.Create(r.Context(), req.WorkspaceID, req.Name, req.Color)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleUpdateTabGroup(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Name      string `json:"name"`
		Color     string `json:"color"`
		Collapsed *bool  `json:"collapsed"`
		SortOrder *int   `json:"sort_order"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	out, err := s.TabGroups.Update(r.Context(), id, req.Name, req.Color, req.Collapsed, req.SortOrder)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "tab group not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteTabGroup(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.TabGroups.Delete(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "tab group not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) handleReorderTabGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID int64   `json:"workspace_id"`
		OrderedIDs  []int64 `json:"ordered_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.TabGroups.Reorder(r.Context(), req.WorkspaceID, req.OrderedIDs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTabGroupTree(w http.ResponseWriter, r *http.Request) {
	wsID, _ := strconv.ParseInt(r.URL.Query().Get("workspace_id"), 10, 64)
	if wsID == 0 {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return
	}
	// Groups with their per-workspace tab membership.
	groups, err := s.TabGroups.ListWithTabs(r.Context(), wsID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// All tabs linked to this workspace (with per-workspace group_id from junction).
	allTabs, err := s.Tabs.ListByWorkspace(r.Context(), wsID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Build a set of group IDs that belong to this workspace for fast lookup.
	groupIDs := make(map[int64]bool, len(groups))
	for _, g := range groups {
		groupIDs[g.ID] = true
	}
	// Separate tabs: those in a valid group for this workspace vs ungrouped.
	// A tab whose group_id points to a group in a DIFFERENT workspace
	// (e.g., auto-grouped in Current) is treated as ungrouped here.
	var ungroupedTabs []models.Tab
	for _, t := range allTabs {
		if t.GroupID == 0 || !groupIDs[t.GroupID] {
			ungroupedTabs = append(ungroupedTabs, t)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"groups":         groups,
		"ungrouped_tabs": ungroupedTabs,
	})
}

// ── bookmark handlers ─────────────────────────────────────────────────

func (s *Server) handleListBookmarks(w http.ResponseWriter, r *http.Request) {
	wsID, _ := strconv.ParseInt(r.URL.Query().Get("workspace_id"), 10, 64)
	bks, err := s.Bookmarks.List(r.Context(), wsID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, bks)
}

func (s *Server) handleCreateBookmark(w http.ResponseWriter, r *http.Request) {
	var b models.Bookmark
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	out, err := s.Bookmarks.Create(r.Context(), b)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Bookmarks.Delete(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "bookmark not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// ── search handler ────────────────────────────────────────────────────

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	wsID, _ := strconv.ParseInt(r.URL.Query().Get("workspace_id"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := s.Search.Search(r.Context(), q, wsID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ── session handlers ──────────────────────────────────────────────────

type sessionSaveReq struct {
	WorkspaceID int64        `json:"workspace_id"`
	Tabs        []models.Tab `json:"tabs"`
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "workspaceID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	sess, err := s.Sessions.Load(r.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			// Return empty session instead of 404 so callers can distinguish
			// "endpoint not found" from "no saved session yet".
			writeJSON(w, http.StatusOK, service.Session{WorkspaceID: id, Tabs: []models.Tab{}})
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleSessionSave(w http.ResponseWriter, r *http.Request) {
	var req sessionSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	sess, err := s.Sessions.Save(r.Context(), req.WorkspaceID, req.Tabs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleSessionRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID int64 `json:"workspace_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	sess, err := s.Sessions.Load(r.Context(), req.WorkspaceID)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			// Return empty session instead of 404 — the caller can check
			// tabs.length to determine whether a session was saved.
			writeJSON(w, http.StatusOK, service.Session{WorkspaceID: req.WorkspaceID, Tabs: []models.Tab{}})
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "workspaceID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Sessions.Delete(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// ── auto-group rule handlers ──────────────────────────────────────────

func (s *Server) handleListAutoGroupRules(w http.ResponseWriter, r *http.Request) {
	out, err := s.AutoGroups.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateAutoGroupRule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DomainPattern string `json:"domain_pattern"`
		GroupName     string `json:"group_name"`
		Enabled       bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	out, err := s.AutoGroups.Create(r.Context(), req.DomainPattern, req.GroupName, req.Enabled)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleUpdateAutoGroupRule(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		DomainPattern string `json:"domain_pattern"`
		GroupName     string `json:"group_name"`
		Enabled       *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	out, err := s.AutoGroups.Update(r.Context(), id, req.DomainPattern, req.GroupName, req.Enabled)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteAutoGroupRule(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.AutoGroups.Delete(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeError(w, http.StatusNotFound, "rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) handleAutoGroupRun(w http.ResponseWriter, r *http.Request) {
	count, err := s.AutoGroups.AutoGroupAllUngrouped(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grouped_count": count})
}

// ── middleware ─────────────────────────────────────────────────────────

func corsLocal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && !isLocalOrigin(origin) {
			http.Error(w, "forbidden: non-local origin", http.StatusForbidden)
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalOrigin(origin string) bool {
	switch origin {
	case "http://127.0.0.1:7878", "http://localhost:7878",
		"http://127.0.0.1", "http://localhost":
		return true
	}
	if len(origin) >= 19 && origin[:19] == "chrome-extension://" {
		return true
	}
	return false
}

var _ = context.Background
