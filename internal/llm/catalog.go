package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const modelSettingKey = "models"

// DefaultRouterModel は OpenCode Go で使える振り分けの既定。
// hy4-flash-free は Go の対象外になり、400 で落ちる。
const DefaultRouterModel = "deepseek-v4.1-flash"

// RetiredRouterModel は保存済み設定に残っていても使わない。
const RetiredRouterModel = "hy4-flash-free"

// Role はモデルと推論の強さを分ける単位。
type Role string

const (
	RoleReply  Role = "reply"
	RoleTools  Role = "tools"
	RoleRouter Role = "router"
)

// Slot は1役割のモデルと、指定された強さ。実際に送る値はモデル側で寄せる。
type Slot struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// SettingStore は companion_settings の読み書き。
type SettingStore interface {
	LoadSettings(ctx context.Context) (map[string]json.RawMessage, error)
	PutSetting(ctx context.Context, key string, value any) error
}

// Catalog は役割ごとのモデルと強さ。環境変数が既定で、設定があれば上書きする。
type Catalog struct {
	client *Client
	store  SettingStore

	mu         sync.RWMutex
	slots      map[Role]Slot
	ids        []string
	idsAt      time.Time
	apiEfforts map[string][]string
}

// NewCatalog は既定のモデルと役割ごとの強さで作る。client の Normalize もここへつなぐ。
func NewCatalog(client *Client, store SettingStore, model, routerModel, routerEffort, replyEffort, toolsEffort string) *Catalog {
	if strings.TrimSpace(routerModel) == "" {
		routerModel = DefaultRouterModel
	}
	c := &Catalog{
		client: client,
		store:  store,
		slots: map[Role]Slot{
			RoleRouter: {Model: routerModel, Effort: routerEffort},
			RoleReply:  {Model: model, Effort: replyEffort},
			RoleTools:  {Model: model, Effort: toolsEffort},
		},
	}
	if client != nil {
		client.Normalize = c.Normalize
	}
	return c
}

// Normalize は一覧か組み込み表で強さを寄せる。
func (c *Catalog) Normalize(model, requested string) (string, bool) {
	if c == nil {
		return requested, false
	}
	supported, known := c.supported(model)
	return AdjustEffort(requested, supported, known)
}

// Resolve は呼び出し種別ごとのモデルと、指定された強さを返す。
// 実際に送る値への寄せは Client が行う。
func (c *Catalog) Resolve(kind string) (model, effort string) {
	role := RoleReply
	switch kind {
	case "router", "window", "interject", "summary":
		role = RoleRouter
	case "tool":
		role = RoleTools
	}
	c.mu.RLock()
	slot := c.slots[role]
	c.mu.RUnlock()
	return slot.Model, slot.Effort
}

// Describe は /model show 用。表示は寄せたあとの強さ。
func (c *Catalog) Describe() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var b strings.Builder
	for _, role := range []Role{RoleReply, RoleTools, RoleRouter} {
		slot := c.slots[role]
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s: %s / %s", role, slot.Model, c.effortLabel(slot))
	}
	return b.String()
}

func (c *Catalog) effortLabel(slot Slot) string {
	if slot.Effort == "" {
		return "指定なし"
	}
	supported, known := c.supportedLocked(slot.Model)
	eff, changed := AdjustEffort(slot.Effort, supported, known)
	if eff == "" {
		eff = "指定なし"
	}
	if changed {
		return eff + "（指定 " + slot.Effort + " は非対応）"
	}
	return eff
}

// Persistent は再起動後も残る保存先があるとき。
func (c *Catalog) Persistent() bool { return c != nil && c.store != nil }

// Load は companion_settings の models を読む。無ければ既定のまま。
func (c *Catalog) Load(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	rows, err := c.store.LoadSettings(ctx)
	if err != nil {
		return err
	}
	raw, ok := rows[modelSettingKey]
	if !ok || len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var saved map[string]Slot
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, role := range []Role{RoleReply, RoleTools, RoleRouter} {
		s, ok := saved[string(role)]
		if !ok || !ValidModelID(s.Model) {
			continue
		}
		eff, ok := ParseEffort(s.Effort)
		if !ok {
			eff = c.slots[role].Effort
		}
		model := s.Model
		if role == RoleRouter && model == RetiredRouterModel {
			slog.Warn("router model retired", "model", model, "using", DefaultRouterModel)
			model = DefaultRouterModel
		}
		c.slots[role] = Slot{Model: model, Effort: eff}
	}
	return nil
}

// Set は試し呼び出しのあとで入れ替える。失敗したらメモリも保存も変えない。
func (c *Catalog) Set(ctx context.Context, role, model, effort string, changeEffort bool) error {
	if c == nil || c.client == nil {
		return fmt.Errorf("model catalog is not configured")
	}
	if !ValidModelID(model) {
		return fmt.Errorf("invalid model id")
	}
	if changeEffort {
		parsed, ok := ParseEffort(effort)
		if !ok {
			return fmt.Errorf("invalid effort")
		}
		effort = parsed
	}
	roles := []Role{Role(role)}
	if role == "all" {
		roles = []Role{RoleReply, RoleTools, RoleRouter}
	}
	for _, r := range roles {
		if r != RoleReply && r != RoleTools && r != RoleRouter {
			return fmt.Errorf("invalid role")
		}
	}
	_, _ = c.Models(ctx)

	c.mu.RLock()
	next := map[Role]Slot{}
	for k, v := range c.slots {
		next[k] = v
	}
	c.mu.RUnlock()
	for _, r := range roles {
		slot := next[r]
		slot.Model = model
		if changeEffort {
			slot.Effort = effort
		}
		next[r] = slot
	}
	seen := map[string]struct{}{}
	for _, r := range roles {
		supported, known := c.supported(next[r].Model)
		eff, _ := AdjustEffort(next[r].Effort, supported, known)
		key := next[r].Model + "\x00" + eff
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if err := c.client.Probe(ctx, next[r].Model, next[r].Effort); err != nil {
			return err
		}
	}
	if c.store != nil {
		payload := map[string]Slot{
			string(RoleReply):  next[RoleReply],
			string(RoleTools):  next[RoleTools],
			string(RoleRouter): next[RoleRouter],
		}
		if err := c.store.PutSetting(ctx, modelSettingKey, payload); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.slots = next
	c.mu.Unlock()
	return nil
}

// Models は ID の一覧。約10分キャッシュする。
func (c *Catalog) Models(ctx context.Context) ([]ModelInfo, error) {
	if c == nil || c.client == nil {
		return nil, fmt.Errorf("model catalog is not configured")
	}
	c.mu.RLock()
	fresh := c.ids != nil && time.Since(c.idsAt) < 10*time.Minute
	c.mu.RUnlock()
	if fresh {
		return c.cachedInfos(), nil
	}
	list, err := c.client.ListModels(ctx)
	if err != nil {
		if infos := c.cachedInfos(); len(infos) > 0 {
			return infos, nil
		}
		return nil, err
	}
	c.remember(list)
	return list, nil
}

func (c *Catalog) cachedInfos() []ModelInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.ids == nil {
		return nil
	}
	out := make([]ModelInfo, 0, len(c.ids))
	for _, id := range c.ids {
		info := ModelInfo{ID: id}
		if e, ok := c.apiEfforts[id]; ok {
			info.Known = true
			info.Efforts = append([]string{}, e...)
		}
		out = append(out, info)
	}
	return out
}

func (c *Catalog) remember(list []ModelInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ids = make([]string, 0, len(list))
	c.apiEfforts = map[string][]string{}
	for _, m := range list {
		c.ids = append(c.ids, m.ID)
		if m.Known {
			c.apiEfforts[m.ID] = append([]string{}, m.Efforts...)
		}
	}
	c.idsAt = time.Now()
}

func (c *Catalog) supported(model string) ([]string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.supportedLocked(model)
}

func (c *Catalog) supportedLocked(model string) ([]string, bool) {
	if c.apiEfforts != nil {
		if e, ok := c.apiEfforts[model]; ok {
			return e, true
		}
	}
	if e, ok := builtinEffort[model]; ok {
		return e, true
	}
	return nil, false
}

// ValidModelID は空白や制御文字を弾く。
func ValidModelID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > 127 {
			return false
		}
		switch r {
		case '<', '>', '"', '\\', '{', '}':
			return false
		}
	}
	return true
}
