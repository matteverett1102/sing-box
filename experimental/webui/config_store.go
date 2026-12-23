package webui

import (
	"bytes"
	"context"
	stdjson "encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	box "github.com/sagernet/sing-box"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/experimental/deprecated"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	sbjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
)

// NodeItem represents an outbound or endpoint entry returned to the Web UI.
type NodeItem struct {
	Tag        string         `json:"tag"`
	Type       string         `json:"type"`
	Kind       string         `json:"kind"` // "outbound" or "endpoint"
	Server     string         `json:"server,omitempty"`
	ServerPort int            `json:"server_port,omitempty"`
	IsGroup    bool           `json:"is_group"`
	IsBuiltin  bool           `json:"is_builtin"`
	Members    []string       `json:"members,omitempty"`
	Default    string         `json:"default,omitempty"`
	Raw        map[string]any `json:"raw"`
}

// SelectorInfo describes a selector outbound group.
type SelectorInfo struct {
	Tag       string   `json:"tag"`
	Outbounds []string `json:"outbounds"`
	Default   string   `json:"default"`
	Current   string   `json:"current"`
}

// ConfigStore manages reading, validating, and atomically persisting sing-box's config.json.
type ConfigStore struct {
	mu               sync.Mutex
	path             string
	preferredSelect  string
	baseCtx          context.Context
}

// NewConfigStore creates a ConfigStore bound to the given config file path.
func NewConfigStore(baseCtx context.Context, path string, preferredSelector string) *ConfigStore {
	return &ConfigStore{
		path:            path,
		preferredSelect: preferredSelector,
		baseCtx:         baseCtx,
	}
}

// Path returns the configured file path.
func (s *ConfigStore) Path() string {
	return s.path
}

// BackupPath returns the backup file path alongside config.json.
func (s *ConfigStore) BackupPath() string {
	return s.path + ".bak"
}

// ReadRaw returns the raw bytes of config.json.
func (s *ConfigStore) ReadRaw() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.ReadFile(s.path)
}

// ReadConfigMap reads config.json into a generic JSON object map.
func (s *ConfigStore) ReadConfigMap() (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readConfigMapLocked()
}

func (s *ConfigStore) readConfigMapLocked() (map[string]any, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", s.path, err)
	}
	var cfg map[string]any
	dec := stdjson.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config JSON: %w", err)
	}
	if cfg == nil {
		cfg = make(map[string]any)
	}
	return cfg, nil
}

// ValidateBytes validates raw config JSON using sing-box's own unmarshaler and box.New().
func (s *ConfigStore) ValidateBytes(data []byte) (option.Options, error) {
	ctx := s.validationContext()
	opts, err := sbjson.UnmarshalExtendedContext[option.Options](ctx, data)
	if err != nil {
		return option.Options{}, fmt.Errorf("decode sing-box config: %w", err)
	}
	checkCtx, cancel := context.WithCancel(service.ExtendContext(ctx))
	defer cancel()
	inst, err := box.New(box.Options{
		Context: checkCtx,
		Options: opts,
	})
	if err != nil {
		return option.Options{}, fmt.Errorf("validate sing-box config: %w", err)
	}
	_ = inst.Close()
	return opts, nil
}

func (s *ConfigStore) validationContext() context.Context {
	if s.baseCtx != nil {
		return service.ExtendContext(s.baseCtx)
	}
	ctx := include.Context(service.ContextWith(context.Background(), deprecated.NewStderrManager(log.StdLogger())))
	return service.ExtendContext(ctx)
}

// WriteRawValidated validates raw JSON bytes and atomically writes them to config.json (with .bak backup).
func (s *ConfigStore) WriteRawValidated(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeBytesValidatedLocked(data)
}

func (s *ConfigStore) writeConfigMapValidatedLocked(cfg map[string]any) error {
	formatted, err := stdjson.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config JSON: %w", err)
	}
	formatted = append(formatted, '\n')
	return s.writeBytesValidatedLocked(formatted)
}

func (s *ConfigStore) writeBytesValidatedLocked(data []byte) error {
	if _, err := s.ValidateBytes(data); err != nil {
		return err
	}
	// Backup existing config before overwriting.
	if existing, err := os.ReadFile(s.path); err == nil {
		_ = os.WriteFile(s.BackupPath(), existing, 0o644)
	}
	return writeFileAtomic(s.path, data, 0o644)
}

// RestoreBackup restores config.json from config.json.bak if it exists.
func (s *ConfigStore) RestoreBackup() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bak, err := os.ReadFile(s.BackupPath())
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path, bak, 0o644)
}

// ListNodes returns all outbounds, endpoints, and selector groups from config.json.
func (s *ConfigStore) ListNodes() ([]NodeItem, []SelectorInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.readConfigMapLocked()
	if err != nil {
		return nil, nil, err
	}
	return extractNodesAndSelectors(cfg), extractSelectors(cfg), nil
}

// UpsertNode adds or updates an outbound or endpoint in config.json.
// If originalTag is empty, it inserts a new node (failing if tag already exists).
// If originalTag is non-empty, it updates that node (and updates group references if renamed).
// If addToSelector is true and the node is a proxy node, it is added to the target selector group.
func (s *ConfigStore) UpsertNode(originalTag string, node map[string]any, addToSelector bool, targetSelector string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tag, _ := node["tag"].(string)
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return fmt.Errorf("node tag is required")
	}
	node["tag"] = tag

	nodeType, _ := node["type"].(string)
	nodeType = strings.TrimSpace(nodeType)
	if nodeType == "" {
		return fmt.Errorf("node type is required")
	}
	node["type"] = nodeType

	cfg, err := s.readConfigMapLocked()
	if err != nil {
		return err
	}

	outbounds := getSliceOfMaps(cfg, "outbounds")
	endpoints := getSliceOfMaps(cfg, "endpoints")

	// Check tag uniqueness across both outbounds and endpoints.
	if originalTag == "" || originalTag != tag {
		if findIndexByTag(outbounds, tag) >= 0 || findIndexByTag(endpoints, tag) >= 0 {
			return fmt.Errorf("a node with tag %q already exists", tag)
		}
	}

	isEndpoint := IsEndpointType(nodeType)
	if originalTag != "" {
		// Remove existing entry from whichever list it lived in.
		if idx := findIndexByTag(outbounds, originalTag); idx >= 0 {
			if !isEndpoint {
				outbounds[idx] = node
			} else {
				outbounds = append(outbounds[:idx], outbounds[idx+1:]...)
				endpoints = append(endpoints, node)
			}
		} else if idx := findIndexByTag(endpoints, originalTag); idx >= 0 {
			if isEndpoint {
				endpoints[idx] = node
			} else {
				endpoints = append(endpoints[:idx], endpoints[idx+1:]...)
				outbounds = append(outbounds, node)
			}
		} else {
			return fmt.Errorf("node %q not found", originalTag)
		}
		if originalTag != tag {
			renameTagInGroups(outbounds, originalTag, tag)
			renameTagInRoute(cfg, originalTag, tag)
		}
	} else {
		if isEndpoint {
			endpoints = append(endpoints, node)
		} else {
			outbounds = append(outbounds, node)
		}
	}

	// Automatically include new proxy nodes in the selector group if requested.
	if addToSelector && !isGroupOrBuiltin(nodeType) {
		selIdx := s.findSelectorIndex(outbounds, targetSelector)
		if selIdx >= 0 {
			addTagToGroup(outbounds[selIdx], tag)
		}
	}

	cfg["outbounds"] = sliceToAny(outbounds)
	if len(endpoints) > 0 {
		cfg["endpoints"] = sliceToAny(endpoints)
	} else {
		delete(cfg, "endpoints")
	}

	return s.writeConfigMapValidatedLocked(cfg)
}

// BatchAddNodes adds multiple nodes at once, deduplicating tags if needed.
func (s *ConfigStore) BatchAddNodes(nodes []map[string]any, addToSelector bool, targetSelector string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(nodes) == 0 {
		return nil, fmt.Errorf("no nodes provided")
	}

	cfg, err := s.readConfigMapLocked()
	if err != nil {
		return nil, err
	}

	outbounds := getSliceOfMaps(cfg, "outbounds")
	endpoints := getSliceOfMaps(cfg, "endpoints")

	existingTags := make(map[string]bool)
	for _, ob := range outbounds {
		if t, _ := ob["tag"].(string); t != "" {
			existingTags[t] = true
		}
	}
	for _, ep := range endpoints {
		if t, _ := ep["tag"].(string); t != "" {
			existingTags[t] = true
		}
	}

	selIdx := s.findSelectorIndex(outbounds, targetSelector)
	var addedTags []string

	for _, node := range nodes {
		nodeType, _ := node["type"].(string)
		nodeType = strings.TrimSpace(nodeType)
		if nodeType == "" {
			continue
		}
		baseTag, _ := node["tag"].(string)
		baseTag = strings.TrimSpace(baseTag)
		if baseTag == "" {
			baseTag = nodeType + "-node"
		}
		tag := baseTag
		for suffix := 2; existingTags[tag]; suffix++ {
			tag = fmt.Sprintf("%s-%d", baseTag, suffix)
		}
		existingTags[tag] = true
		node["tag"] = tag

		if IsEndpointType(nodeType) {
			endpoints = append(endpoints, node)
		} else {
			outbounds = append(outbounds, node)
		}
		if addToSelector && selIdx >= 0 && !isGroupOrBuiltin(nodeType) {
			addTagToGroup(outbounds[selIdx], tag)
		}
		addedTags = append(addedTags, tag)
	}

	if len(addedTags) == 0 {
		return nil, fmt.Errorf("no valid nodes to import")
	}

	cfg["outbounds"] = sliceToAny(outbounds)
	if len(endpoints) > 0 {
		cfg["endpoints"] = sliceToAny(endpoints)
	}

	if err := s.writeConfigMapValidatedLocked(cfg); err != nil {
		return nil, err
	}
	return addedTags, nil
}

// DeleteNode removes an outbound or endpoint by tag and cleans up group references.
func (s *ConfigStore) DeleteNode(tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.readConfigMapLocked()
	if err != nil {
		return err
	}

	outbounds := getSliceOfMaps(cfg, "outbounds")
	endpoints := getSliceOfMaps(cfg, "endpoints")

	removed := false
	if idx := findIndexByTag(outbounds, tag); idx >= 0 {
		outbounds = append(outbounds[:idx], outbounds[idx+1:]...)
		removed = true
	} else if idx := findIndexByTag(endpoints, tag); idx >= 0 {
		endpoints = append(endpoints[:idx], endpoints[idx+1:]...)
		removed = true
	}
	if !removed {
		return fmt.Errorf("node %q not found", tag)
	}

	removeTagFromGroups(outbounds, tag)

	cfg["outbounds"] = sliceToAny(outbounds)
	if len(endpoints) > 0 {
		cfg["endpoints"] = sliceToAny(endpoints)
	} else {
		delete(cfg, "endpoints")
	}

	return s.writeConfigMapValidatedLocked(cfg)
}

// SetSelectorDefault persists the selected node in config.json for the given selector group.
// If selectorTag is empty, it picks the primary selector. Returns the resolved selector tag.
func (s *ConfigStore) SetSelectorDefault(selectorTag string, targetTag string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.readConfigMapLocked()
	if err != nil {
		return "", err
	}

	outbounds := getSliceOfMaps(cfg, "outbounds")
	selIdx := s.findSelectorIndex(outbounds, selectorTag)
	if selIdx < 0 {
		return "", fmt.Errorf("no selector outbound found in config")
	}

	sel := outbounds[selIdx]
	resolvedSelectorTag, _ := sel["tag"].(string)
	members := toStringSlice(sel["outbounds"])
	if !slices.Contains(members, targetTag) {
		members = append(members, targetTag)
		sel["outbounds"] = stringSliceToAny(members)
	}
	sel["default"] = targetTag
	outbounds[selIdx] = sel
	cfg["outbounds"] = sliceToAny(outbounds)

	if err := s.writeConfigMapValidatedLocked(cfg); err != nil {
		return "", err
	}
	return resolvedSelectorTag, nil
}

// PrimarySelectorTag returns the tag of the primary selector group in config.json, or "".
func (s *ConfigStore) PrimarySelectorTag() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.readConfigMapLocked()
	if err != nil {
		return ""
	}
	outbounds := getSliceOfMaps(cfg, "outbounds")
	idx := s.findSelectorIndex(outbounds, "")
	if idx < 0 {
		return ""
	}
	tag, _ := outbounds[idx]["tag"].(string)
	return tag
}

func (s *ConfigStore) findSelectorIndex(outbounds []map[string]any, requested string) int {
	want := strings.TrimSpace(requested)
	if want == "" {
		want = strings.TrimSpace(s.preferredSelect)
	}
	if want != "" {
		for i, ob := range outbounds {
			if ob["type"] == C.TypeSelector && ob["tag"] == want {
				return i
			}
		}
	}
	for i, ob := range outbounds {
		if ob["type"] == C.TypeSelector {
			return i
		}
	}
	return -1
}

func extractNodesAndSelectors(cfg map[string]any) []NodeItem {
	var items []NodeItem
	for _, ob := range getSliceOfMaps(cfg, "outbounds") {
		items = append(items, mapToNodeItem(ob, "outbound"))
	}
	for _, ep := range getSliceOfMaps(cfg, "endpoints") {
		items = append(items, mapToNodeItem(ep, "endpoint"))
	}
	return items
}

func extractSelectors(cfg map[string]any) []SelectorInfo {
	var selectors []SelectorInfo
	for _, ob := range getSliceOfMaps(cfg, "outbounds") {
		if ob["type"] != C.TypeSelector {
			continue
		}
		tag, _ := ob["tag"].(string)
		def, _ := ob["default"].(string)
		members := toStringSlice(ob["outbounds"])
		if def == "" && len(members) > 0 {
			def = members[0]
		}
		selectors = append(selectors, SelectorInfo{
			Tag:       tag,
			Outbounds: members,
			Default:   def,
			Current:   def,
		})
	}
	return selectors
}

func mapToNodeItem(m map[string]any, kind string) NodeItem {
	tag, _ := m["tag"].(string)
	nodeType, _ := m["type"].(string)
	server, _ := m["server"].(string)
	port := jsonIntVal(m["server_port"])
	if server == "" {
		// For WireGuard endpoints, extract the first peer's address/port for display.
		if peers, ok := m["peers"].([]any); ok && len(peers) > 0 {
			if p0, ok := peers[0].(map[string]any); ok {
				server, _ = p0["address"].(string)
				port = jsonIntVal(p0["port"])
			}
		}
	}
	item := NodeItem{
		Tag:        tag,
		Type:       nodeType,
		Kind:       kind,
		Server:     server,
		ServerPort: port,
		IsGroup:    nodeType == C.TypeSelector || nodeType == C.TypeURLTest,
		IsBuiltin:  nodeType == C.TypeDirect || nodeType == C.TypeBlock || nodeType == C.TypeDNS,
		Raw:        m,
	}
	if item.IsGroup {
		item.Members = toStringSlice(m["outbounds"])
		item.Default, _ = m["default"].(string)
	}
	return item
}

func isGroupOrBuiltin(nodeType string) bool {
	switch nodeType {
	case C.TypeSelector, C.TypeURLTest, C.TypeDirect, C.TypeBlock, C.TypeDNS:
		return true
	default:
		return false
	}
}

func getSliceOfMaps(cfg map[string]any, key string) []map[string]any {
	raw, ok := cfg[key].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func sliceToAny(items []map[string]any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

func findIndexByTag(items []map[string]any, tag string) int {
	for i, item := range items {
		if t, _ := item["tag"].(string); t == tag {
			return i
		}
	}
	return -1
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if sArr, ok := v.([]string); ok {
			return append([]string(nil), sArr...)
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func stringSliceToAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func addTagToGroup(group map[string]any, tag string) {
	members := toStringSlice(group["outbounds"])
	if !slices.Contains(members, tag) {
		members = append(members, tag)
		group["outbounds"] = stringSliceToAny(members)
	}
}

func renameTagInGroups(outbounds []map[string]any, oldTag, newTag string) {
	for _, ob := range outbounds {
		t, _ := ob["type"].(string)
		if t != C.TypeSelector && t != C.TypeURLTest {
			continue
		}
		members := toStringSlice(ob["outbounds"])
		changed := false
		for i, m := range members {
			if m == oldTag {
				members[i] = newTag
				changed = true
			}
		}
		if changed {
			ob["outbounds"] = stringSliceToAny(members)
		}
		if def, _ := ob["default"].(string); def == oldTag {
			ob["default"] = newTag
		}
	}
}

func renameTagInRoute(cfg map[string]any, oldTag, newTag string) {
	route, ok := cfg["route"].(map[string]any)
	if !ok {
		return
	}
	if final, _ := route["final"].(string); final == oldTag {
		route["final"] = newTag
	}
}

func removeTagFromGroups(outbounds []map[string]any, tag string) {
	for _, ob := range outbounds {
		t, _ := ob["type"].(string)
		if t != C.TypeSelector && t != C.TypeURLTest {
			continue
		}
		members := toStringSlice(ob["outbounds"])
		filtered := make([]string, 0, len(members))
		for _, m := range members {
			if m != tag {
				filtered = append(filtered, m)
			}
		}
		ob["outbounds"] = stringSliceToAny(filtered)
		if def, _ := ob["default"].(string); def == tag {
			if len(filtered) > 0 {
				ob["default"] = filtered[0]
			} else {
				delete(ob, "default")
			}
		}
	}
}

func jsonIntVal(v any) int {
	switch x := v.(type) {
	case stdjson.Number:
		n, _ := x.Int64()
		return int(n)
	case float64:
		return int(x)
	case int:
		return x
	default:
		return 0
	}
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".sing-box-config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
