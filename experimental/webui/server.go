package webui

import (
	"context"
	"crypto/subtle"
	"embed"
	stdjson "encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime"
	runtimeDebug "runtime/debug"
	"strings"
	"sync"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/common/urltest"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/experimental/deprecated"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/service"

	"github.com/go-chi/chi/v5"
)

//go:embed web/*
var webFS embed.FS

// Options configures the embedded Web GUI server and managed sing-box core.
type Options struct {
	Context       context.Context
	ConfigPath    string
	ListenAddr    string
	Secret        string
	SelectorTag   string
	NoCore        bool
	DisableColor  bool
	NetnsHoldArgs []string
}

// LogEntry is a single captured log line from the embedded sing-box core.
type LogEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

type logRing struct {
	mu      sync.RWMutex
	entries []LogEntry
	max     int
}

func newLogRing(max int) *logRing {
	return &logRing{
		entries: make([]LogEntry, 0, max),
		max:     max,
	}
}

var ansiEscapeRegexp = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func (r *logRing) WriteMessage(level log.Level, message string) {
	raw := strings.TrimRight(message, "\r\n")
	clean := ansiEscapeRegexp.ReplaceAllString(raw, "")
	entry := LogEntry{
		Timestamp: time.Now().Format("15:04:05"),
		Level:     log.FormatLevel(level),
		Message:   clean,
	}
	r.mu.Lock()
	if len(r.entries) >= r.max {
		copy(r.entries, r.entries[1:])
		r.entries[len(r.entries)-1] = entry
	} else {
		r.entries = append(r.entries, entry)
	}
	r.mu.Unlock()
	fmt.Fprintf(os.Stderr, "[%s] %s\n", entry.Level, raw)
}

func (r *logRing) List() []LogEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]LogEntry, len(r.entries))
	copy(out, r.entries)
	return out
}

func (r *logRing) Clear() {
	r.mu.Lock()
	r.entries = r.entries[:0]
	r.mu.Unlock()
}

// Server manages both the embedded sing-box instance and the HTTP Web GUI server.
type Server struct {
	opts      Options
	store     *ConfigStore
	logs      *logRing
	httpSrv   *http.Server
	router    chi.Router

	boxMu     sync.RWMutex
	instance  *box.Box
	boxCancel context.CancelFunc
	startedAt time.Time
	lastError string
}

// NewServer creates a new Web GUI Server.
func NewServer(opts Options) *Server {
	if opts.ListenAddr == "" {
		opts.ListenAddr = "0.0.0.0:9091"
	}
	s := &Server{
		opts:  opts,
		store: NewConfigStore(opts.Context, opts.ConfigPath, opts.SelectorTag),
		logs:  newLogRing(400),
	}
	s.router = s.buildRouter()
	return s
}

// Handler returns the HTTP handler (useful for testing with httptest).
func (s *Server) Handler() http.Handler {
	return s.router
}

// Start starts the managed sing-box core (unless NoCore is set) and the HTTP Web GUI server.
func (s *Server) Start() error {
	if !s.opts.NoCore {
		if err := s.StartCore(); err != nil {
			// Keep the Web UI alive even if the initial config fails to start so the user can fix it in the browser.
			s.logs.WriteMessage(log.LevelError, fmt.Sprintf("initial core start failed (Web UI still running): %v", err))
		}
	}

	ln, err := net.Listen("tcp", s.opts.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen webui on %s: %w", s.opts.ListenAddr, err)
	}
	s.httpSrv = &http.Server{
		Handler:           s.router,
		ReadHeaderTimeout: 15 * time.Second,
	}
	s.logs.WriteMessage(log.LevelInfo, fmt.Sprintf("sing-box Web GUI listening on http://%s (config: %s)", ln.Addr().String(), s.opts.ConfigPath))

	go func() {
		if err := s.httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.logs.WriteMessage(log.LevelError, fmt.Sprintf("webui HTTP server error: %v", err))
		}
	}()
	return nil
}

// Close shuts down the HTTP server and stops the managed sing-box core.
func (s *Server) Close() error {
	if s.httpSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.httpSrv.Shutdown(ctx)
		cancel()
	}
	s.StopCore()
	return nil
}

// StartCore loads config.json and starts a fresh in-process sing-box instance.
func (s *Server) StartCore() error {
	s.boxMu.Lock()
	defer s.boxMu.Unlock()
	return s.startCoreLocked()
}

// StopCore stops the currently running in-process sing-box instance.
func (s *Server) StopCore() {
	s.boxMu.Lock()
	defer s.boxMu.Unlock()
	s.stopCoreLocked()
}

// ReloadCore reloads the in-process sing-box instance from config.json.
// If the new config fails to start, it automatically restores config.json.bak and restarts the previous config.
func (s *Server) ReloadCore() error {
	if s.opts.NoCore {
		return nil
	}
	s.boxMu.Lock()
	defer s.boxMu.Unlock()

	hadInstance := s.instance != nil
	s.stopCoreLocked()
	if err := s.startCoreLocked(); err != nil {
		if hadInstance {
			s.logs.WriteMessage(log.LevelError, fmt.Sprintf("reload failed (%v); rolling back to previous config", err))
			if rbErr := s.store.RestoreBackup(); rbErr == nil {
				_ = s.startCoreLocked()
			}
		}
		return err
	}
	return nil
}

func (s *Server) startCoreLocked() error {
	raw, err := s.store.ReadRaw()
	if err != nil {
		s.lastError = err.Error()
		return err
	}
	opts, err := s.store.ValidateBytes(raw)
	if err != nil {
		s.lastError = err.Error()
		return err
	}
	if s.opts.DisableColor {
		if opts.Log == nil {
			opts.Log = &option.LogOptions{}
		}
		opts.Log.DisableColor = true
	}

	baseCtx := s.store.validationContext()
	ctx, cancel := context.WithCancel(deprecated.ContextWithCollector(service.ExtendContext(baseCtx)))

	instance, err := box.New(box.Options{
		Context:                    ctx,
		Options:                    opts,
		PlatformLogWriter:          s.logs,
		NetworkNamespaceHolderArgs: s.opts.NetnsHoldArgs,
	})
	if err != nil {
		cancel()
		s.lastError = err.Error()
		return fmt.Errorf("create sing-box instance: %w", err)
	}
	if err := instance.Start(); err != nil {
		_ = instance.Close()
		cancel()
		s.lastError = err.Error()
		return fmt.Errorf("start sing-box instance: %w", err)
	}

	s.instance = instance
	s.boxCancel = cancel
	s.startedAt = time.Now()
	s.lastError = ""
	runtimeDebug.FreeOSMemory()
	return nil
}

func (s *Server) stopCoreLocked() {
	if s.boxCancel != nil {
		s.boxCancel()
		s.boxCancel = nil
	}
	if s.instance != nil {
		_ = s.instance.Close()
		s.instance = nil
	}
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()

	r.Route("/api", func(api chi.Router) {
		api.Use(s.authMiddleware)

		api.Get("/status", s.handleStatus)
		api.Get("/protocols", s.handleProtocols)
		api.Get("/nodes", s.handleListNodes)
		api.Post("/nodes", s.handleAddNode)
		api.Put("/nodes/{tag}", s.handleUpdateNode)
		api.Delete("/nodes/{tag}", s.handleDeleteNode)

		api.Post("/switch", s.handleSwitchNode)
		api.Post("/test", s.handleTestLatency)

		api.Post("/import/links", s.handleImportLinks)
		api.Post("/import/subscription", s.handleImportSubscription)

		api.Get("/config", s.handleGetConfig)
		api.Put("/config", s.handlePutConfig)
		api.Post("/config/validate", s.handleValidateConfig)

		api.Post("/core/reload", s.handleReloadCore)
		api.Post("/core/restart", s.handleReloadCore)
		api.Get("/logs", s.handleGetLogs)
		api.Delete("/logs", s.handleClearLogs)
	})

	// Serve embedded frontend static files.
	staticFS, err := fs.Sub(webFS, "web")
	if err == nil {
		fileServer := http.FileServer(http.FS(staticFS))
		r.Handle("/*", fileServer)
	}
	return r
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.opts.Secret == "" {
			next.ServeHTTP(w, r)
			return
		}
		// Allow Bearer token, X-API-Secret header, or HTTP Basic Auth password.
		provided := ""
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			provided = strings.TrimPrefix(auth, "Bearer ")
		} else if hdr := r.Header.Get("X-API-Secret"); hdr != "" {
			provided = hdr
		} else if _, pass, ok := r.BasicAuth(); ok {
			provided = pass
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.opts.Secret)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "unauthorized",
				"auth_required": true,
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.boxMu.RLock()
	running := s.instance != nil
	startedAt := s.startedAt
	lastErr := s.lastError
	s.boxMu.RUnlock()

	var uptimeSec int64
	if running && !startedAt.IsZero() {
		uptimeSec = int64(time.Since(startedAt).Seconds())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":       C.Version,
		"go_version":    runtime.Version(),
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"config_path":   s.opts.ConfigPath,
		"listen":        s.opts.ListenAddr,
		"core_running":  running,
		"no_core":       s.opts.NoCore,
		"uptime_sec":    uptimeSec,
		"last_error":    lastErr,
		"auth_enabled":  s.opts.Secret != "",
	})
}

func (s *Server) handleProtocols(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"protocols": SupportedProtocols(),
	})
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, selectors, err := s.store.ListNodes()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	// Overlay live selector state from the running sing-box instance.
	s.boxMu.RLock()
	inst := s.instance
	s.boxMu.RUnlock()

	if inst != nil {
		for i := range selectors {
			if ob, ok := inst.Outbound().Outbound(selectors[i].Tag); ok {
				if sel, ok := ob.(*group.Selector); ok {
					if selected := sel.Selected(""); selected != nil {
						selectors[i].Current = selected.Tag()
					}
				}
			}
		}
	}

	primarySel := s.store.PrimarySelectorTag()
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes":            nodes,
		"selectors":        selectors,
		"primary_selector": primarySel,
	})
}

type nodeMutationRequest struct {
	Node          map[string]any `json:"node"`
	AddToSelector *bool          `json:"add_to_selector,omitempty"`
	Selector      string         `json:"selector,omitempty"`
}

func (s *Server) handleAddNode(w http.ResponseWriter, r *http.Request) {
	var req nodeMutationRequest
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if req.Node == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing node object"})
		return
	}
	addToSel := true
	if req.AddToSelector != nil {
		addToSel = *req.AddToSelector
	}
	if err := s.store.UpsertNode("", req.Node, addToSel, req.Selector); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "saved, but core reload failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"status": "ok",
		"tag":    req.Node["tag"],
	})
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	originalTag := chi.URLParam(r, "tag")
	var req nodeMutationRequest
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if req.Node == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing node object"})
		return
	}
	addToSel := false
	if req.AddToSelector != nil {
		addToSel = *req.AddToSelector
	}
	if err := s.store.UpsertNode(originalTag, req.Node, addToSel, req.Selector); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "updated, but core reload failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"tag":    req.Node["tag"],
	})
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	tag := chi.URLParam(r, "tag")
	if err := s.store.DeleteNode(tag); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "deleted, but core reload failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleSwitchNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Selector string `json:"selector"`
		Tag      string `json:"tag"`
	}
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Tag) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "tag is required"})
		return
	}

	resolvedSelector, err := s.store.SetSelectorDefault(req.Selector, req.Tag)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	// Switch live in-memory without restarting if the node is already loaded in the selector.
	switchedLive := false
	s.boxMu.RLock()
	inst := s.instance
	s.boxMu.RUnlock()

	if inst != nil {
		if ob, ok := inst.Outbound().Outbound(resolvedSelector); ok {
			if sel, ok := ob.(*group.Selector); ok {
				switchedLive = sel.SelectOutbound(req.Tag)
			}
		}
	}

	if !switchedLive && !s.opts.NoCore {
		if err := s.ReloadCore(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "saved selection, but reload failed: " + err.Error()})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"selector":      resolvedSelector,
		"selected":      req.Tag,
		"switched_live": switchedLive,
	})
}

func (s *Server) handleTestLatency(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tags []string `json:"tags"`
		URL  string   `json:"url"`
	}
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if req.URL == "" {
		req.URL = "https://www.gstatic.com/generate_204"
	}

	s.boxMu.RLock()
	inst := s.instance
	s.boxMu.RUnlock()

	if inst == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "sing-box core is not running"})
		return
	}

	tags := req.Tags
	if len(tags) == 0 {
		for _, ob := range inst.Outbound().Outbounds() {
			t := ob.Type()
			if !isGroupOrBuiltin(t) {
				tags = append(tags, ob.Tag())
			}
		}
	}

	type testResult struct {
		Delay uint16 `json:"delay_ms"`
		Error string `json:"error,omitempty"`
	}
	results := make(map[string]testResult, len(tags))
	var resMu sync.Mutex
	var wg sync.WaitGroup

	sem := make(chan struct{}, 8)
	for _, tag := range tags {
		tag := tag
		ob, ok := inst.Outbound().Outbound(tag)
		if !ok {
			resMu.Lock()
			results[tag] = testResult{Error: "outbound not found"}
			resMu.Unlock()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			testCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			delay, err := urltest.URLTest(testCtx, req.URL, ob)
			resMu.Lock()
			if err != nil {
				results[tag] = testResult{Error: err.Error()}
			} else {
				results[tag] = testResult{Delay: delay}
			}
			resMu.Unlock()
		}()
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"url":     req.URL,
	})
}

func (s *Server) handleImportLinks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input         string `json:"input"`
		Save          bool   `json:"save"`
		AddToSelector *bool  `json:"add_to_selector,omitempty"`
		Selector      string `json:"selector,omitempty"`
	}
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	nodes, warnings := ParseLinks(req.Input)
	if len(nodes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":    "no valid links found",
			"warnings": warnings,
		})
		return
	}
	if !req.Save {
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes":    nodes,
			"warnings": warnings,
		})
		return
	}
	addToSel := true
	if req.AddToSelector != nil {
		addToSel = *req.AddToSelector
	}
	addedTags, err := s.store.BatchAddNodes(nodes, addToSel, req.Selector)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "warnings": warnings})
		return
	}
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":    "imported, but core reload failed: " + err.Error(),
			"added":    addedTags,
			"warnings": warnings,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"added":    addedTags,
		"warnings": warnings,
	})
}

func (s *Server) handleImportSubscription(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL           string `json:"url"`
		Save          bool   `json:"save"`
		AddToSelector *bool  `json:"add_to_selector,omitempty"`
		Selector      string `json:"selector,omitempty"`
	}
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	nodes, warnings, err := FetchSubscription(r.Context(), req.URL)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "warnings": warnings})
		return
	}
	if !req.Save {
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes":    nodes,
			"warnings": warnings,
		})
		return
	}
	addToSel := true
	if req.AddToSelector != nil {
		addToSel = *req.AddToSelector
	}
	addedTags, err := s.store.BatchAddNodes(nodes, addToSel, req.Selector)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "warnings": warnings})
		return
	}
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":    "imported, but core reload failed: " + err.Error(),
			"added":    addedTags,
			"warnings": warnings,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"added":    addedTags,
		"warnings": warnings,
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	raw, err := s.store.ReadRaw()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    s.opts.ConfigPath,
		"content": string(raw),
	})
}

func (s *Server) handleValidateConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if _, err := s.store.ValidateBytes([]byte(req.Content)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": true})
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := stdjson.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if err := s.store.WriteRawValidated([]byte(req.Content)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "saved, but core reload failed (rolled back): " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleReloadCore(w http.ResponseWriter, r *http.Request) {
	if err := s.ReloadCore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"logs": s.logs.List(),
	})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	s.logs.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = stdjson.NewEncoder(w).Encode(payload)
}
