package config

import (
	"reflect"
	"testing"
)

type testConfigWithMap struct {
	Modes map[string]string `json:"modes"`
	Exprs map[string]string `json:"exprs"`
	Name  string            `json:"name"`
}

func TestUpdateConfigFromMap_MapReplacement(t *testing.T) {
	cfg := &testConfigWithMap{
		Modes: map[string]string{
			"model-a": "tiered_expr",
			"model-b": "tiered_expr",
		},
		Exprs: map[string]string{
			"model-a": "p * 5 + c * 25",
			"model-b": "p * 10 + c * 50",
		},
		Name: "billing",
	}

	// Simulate removing model-a: new value only has model-b
	err := UpdateConfigFromMap(cfg, map[string]string{
		"modes": `{"model-b": "tiered_expr"}`,
		"exprs": `{"model-b": "p * 10 + c * 50"}`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if _, ok := cfg.Modes["model-a"]; ok {
		t.Errorf("Modes still contains model-a after it was removed from the update; got %v", cfg.Modes)
	}
	if _, ok := cfg.Exprs["model-a"]; ok {
		t.Errorf("Exprs still contains model-a after it was removed from the update; got %v", cfg.Exprs)
	}

	if cfg.Modes["model-b"] != "tiered_expr" {
		t.Errorf("Modes[model-b] = %q, want %q", cfg.Modes["model-b"], "tiered_expr")
	}
	if cfg.Exprs["model-b"] != "p * 10 + c * 50" {
		t.Errorf("Exprs[model-b] = %q, want %q", cfg.Exprs["model-b"], "p * 10 + c * 50")
	}
}

func TestUpdateConfigFromMap_EmptyMapClearsAll(t *testing.T) {
	cfg := &testConfigWithMap{
		Modes: map[string]string{
			"model-a": "tiered_expr",
		},
		Exprs: map[string]string{
			"model-a": "p * 5 + c * 25",
		},
	}

	err := UpdateConfigFromMap(cfg, map[string]string{
		"modes": `{}`,
		"exprs": `{}`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if len(cfg.Modes) != 0 {
		t.Errorf("Modes should be empty after updating with {}, got %v", cfg.Modes)
	}
	if len(cfg.Exprs) != 0 {
		t.Errorf("Exprs should be empty after updating with {}, got %v", cfg.Exprs)
	}
}

func TestUpdateConfigFromMap_ScalarFieldsUnchanged(t *testing.T) {
	cfg := &testConfigWithMap{
		Modes: map[string]string{"m": "v"},
		Name:  "old",
	}

	err := UpdateConfigFromMap(cfg, map[string]string{
		"name": "new",
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if cfg.Name != "new" {
		t.Errorf("Name = %q, want %q", cfg.Name, "new")
	}
	// modes was not in configMap, should remain unchanged
	if cfg.Modes["m"] != "v" {
		t.Errorf("Modes should be unchanged, got %v", cfg.Modes)
	}
}

type testConfigWithOmitEmptyMap struct {
	// 带 omitempty 的 map 字段：曾因 json tag 未截断 options 导致
	// LoadFromDB / UpdateOption 时以 "modes,omitempty" 匹配存储键而永远失配，
	// 配置静默失效（如 mcp_setting.group_video_*_models）。
	Modes map[string]string `json:"modes,omitempty"`
	Name  string            `json:"name,omitempty"`
}

func TestUpdateConfigFromMap_OmitEmptyTagKey(t *testing.T) {
	cfg := &testConfigWithOmitEmptyMap{
		Modes: map[string]string{"default": "dall-e-3"},
	}

	// 模拟数据库中保存的 option：key 为 "modes"（无 options 后缀）
	err := UpdateConfigFromMap(cfg, map[string]string{
		"modes": `{"monthly": "sora-2"}`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if cfg.Modes["monthly"] != "sora-2" {
		t.Errorf("Modes[monthly] = %q, want %q; omitempty tag must not break key matching, got %v", cfg.Modes["monthly"], "sora-2", cfg.Modes)
	}
	// map 更新为整体替换：新 JSON 中不存在的旧 key 应被清除
	if _, ok := cfg.Modes["default"]; ok {
		t.Errorf("Modes[default] should be removed after update, got %v", cfg.Modes)
	}
}

func TestConfigToMap_OmitEmptyTagKey(t *testing.T) {
	cfg := &testConfigWithOmitEmptyMap{
		Modes: map[string]string{"default": "dall-e-3"},
		Name:  "x",
	}

	m, err := ConfigToMap(cfg)
	if err != nil {
		t.Fatalf("ConfigToMap failed: %v", err)
	}

	if _, ok := m["modes"]; !ok {
		t.Errorf("ConfigToMap should export key %q (without options suffix), got keys %v", "modes", m)
	}
	if m["modes"] != `{"default":"dall-e-3"}` {
		t.Errorf("ConfigToMap[modes] = %q, want %q", m["modes"], `{"default":"dall-e-3"}`)
	}
	if m["name"] != "x" {
		t.Errorf("ConfigToMap[name] = %q, want %q", m["name"], "x")
	}
}

func TestUpdateConfigFromMap_OmitEmptyRoundTrip(t *testing.T) {
	// 序列化 → 反序列化回路：带 omitempty 的字段经 ConfigToMap 存库后，
	// 必须能被 UpdateConfigFromMap 以相同 key 加载回来。
	cfg := &testConfigWithOmitEmptyMap{}
	exported, err := ConfigToMap(&testConfigWithOmitEmptyMap{
		Modes: map[string]string{"default": "m"},
	})
	if err != nil {
		t.Fatalf("ConfigToMap failed: %v", err)
	}
	if err := UpdateConfigFromMap(cfg, exported); err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}
	if cfg.Modes["default"] != "m" {
		t.Errorf("round trip lost data: Modes = %v", cfg.Modes)
	}
}

func TestJsonConfigKey(t *testing.T) {
	cases := []struct {
		field reflect.StructField
		want  string
	}{
		{mustField(testConfigWithMap{}, "Modes"), "modes"},
		{mustField(testConfigWithOmitEmptyMap{}, "Modes"), "modes"},
		{mustField(testConfigWithOmitEmptyMap{}, "Name"), "name"},
	}
	for _, c := range cases {
		if got := jsonConfigKey(c.field); got != c.want {
			t.Errorf("jsonConfigKey(%s) = %q, want %q", c.field.Name, got, c.want)
		}
	}

	// json:"-" 应跳过；无 tag / 仅 options 应回退字段名
	if got := jsonConfigKey(mustField(struct {
		Skip string `json:"-"`
	}{}, "Skip")); got != "" {
		t.Errorf("jsonConfigKey(json:\"-\") = %q, want empty", got)
	}
	if got := jsonConfigKey(mustField(struct {
		NoTag string
	}{}, "NoTag")); got != "NoTag" {
		t.Errorf("jsonConfigKey(no tag) = %q, want %q", got, "NoTag")
	}
	if got := jsonConfigKey(mustField(struct {
		OptsOnly string `json:",omitempty"`
	}{}, "OptsOnly")); got != "OptsOnly" {
		t.Errorf("jsonConfigKey(json:\",omitempty\") = %q, want %q", got, "OptsOnly")
	}
}

func mustField(v interface{}, name string) reflect.StructField {
	t := reflect.TypeOf(v)
	f, ok := t.FieldByName(name)
	if !ok {
		panic("field not found: " + name)
	}
	return f
}

type testConfigWithStringSlice struct {
	AllowedPorts []string `json:"allowed_ports"`
}

func TestUpdateConfigFromMap_StringSliceAcceptsNumericArray(t *testing.T) {
	// 复现前端曾提交 allowed_ports: [80,443,8080,8443,8000] 的场景：
	// 直接反序列化到 []string 会失败，需宽松转换为字符串切片。
	cfg := &testConfigWithStringSlice{}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"allowed_ports": `[80,443,8080,8443,8000]`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	want := []string{"80", "443", "8080", "8443", "8000"}
	if !reflect.DeepEqual(cfg.AllowedPorts, want) {
		t.Fatalf("AllowedPorts = %v, want %v", cfg.AllowedPorts, want)
	}
}

func TestUpdateConfigFromMap_StringSliceAcceptsStringArray(t *testing.T) {
	cfg := &testConfigWithStringSlice{AllowedPorts: []string{"443"}}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"allowed_ports": `["80","443","8000-9000"]`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	want := []string{"80", "443", "8000-9000"}
	if !reflect.DeepEqual(cfg.AllowedPorts, want) {
		t.Fatalf("AllowedPorts = %v, want %v", cfg.AllowedPorts, want)
	}
}

func TestUpdateConfigFromMap_StringSliceKeepsValueOnUnsupportedElements(t *testing.T) {
	// 对象/数组等非标量元素无法转成字符串，应保持原值不变而不是写入非法数据。
	cfg := &testConfigWithStringSlice{AllowedPorts: []string{"443"}}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"allowed_ports": `[{"port":8000}]`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	want := []string{"443"}
	if !reflect.DeepEqual(cfg.AllowedPorts, want) {
		t.Fatalf("AllowedPorts = %v, want %v (invalid array must not overwrite)", cfg.AllowedPorts, want)
	}
}

func TestUpdateConfigFromMap_StringSliceKeepsValueOnMixedInvalidArray(t *testing.T) {
	// 混合数组首个元素可解析、后续元素非法时，原值也不能被部分覆盖。
	cfg := &testConfigWithStringSlice{AllowedPorts: []string{"443"}}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"allowed_ports": `["80",{"port":8000}]`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	want := []string{"443"}
	if !reflect.DeepEqual(cfg.AllowedPorts, want) {
		t.Fatalf("AllowedPorts = %v, want %v (invalid array must not overwrite)", cfg.AllowedPorts, want)
	}
}

func TestUpdateConfigFromMap_StringSliceEmptyArray(t *testing.T) {
	cfg := &testConfigWithStringSlice{AllowedPorts: []string{"443"}}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"allowed_ports": `[]`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if len(cfg.AllowedPorts) != 0 {
		t.Fatalf("AllowedPorts = %v, want empty", cfg.AllowedPorts)
	}
}

func TestParseStringSliceLoose(t *testing.T) {
	cases := []struct {
		raw   string
		want  []string
		valid bool
	}{
		{raw: `[80,443]`, want: []string{"80", "443"}, valid: true},
		{raw: `["80","443"]`, want: []string{"80", "443"}, valid: true},
		{raw: `[true,8000]`, want: []string{"true", "8000"}, valid: true},
		{raw: `[1.5]`, want: []string{"1.5"}, valid: true},
		{raw: `[]`, want: []string{}, valid: true},
		{raw: `[null]`, valid: false},
		{raw: `[{"port":80}]`, valid: false},
		{raw: `not-json`, valid: false},
	}
	for _, c := range cases {
		got, err := parseStringSliceLoose(c.raw)
		if c.valid {
			if err != nil {
				t.Errorf("parseStringSliceLoose(%q) unexpected error: %v", c.raw, err)
				continue
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("parseStringSliceLoose(%q) = %v, want %v", c.raw, got, c.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("parseStringSliceLoose(%q) = %v, want error", c.raw, got)
		}
	}
}

type testNestedPolicy struct {
	Enabled    bool  `json:"enabled"`
	ChannelIDs []int `json:"channel_ids"`
}

type testConfigWithStruct struct {
	Policy testNestedPolicy `json:"policy"`
}

func TestUpdateConfigFromMap_StructKeepsValueOnPartialInvalid(t *testing.T) {
	// JSON 中前一个字段合法、后一个字段类型非法时，原结构体不能被部分覆盖。
	cfg := &testConfigWithStruct{
		Policy: testNestedPolicy{Enabled: true, ChannelIDs: []int{1, 2}},
	}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"policy": `{"enabled":false,"channel_ids":["not-int"]}`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if !cfg.Policy.Enabled {
		t.Fatalf("Policy.Enabled = false, want true (invalid struct must not partially overwrite)")
	}
	if !reflect.DeepEqual(cfg.Policy.ChannelIDs, []int{1, 2}) {
		t.Fatalf("Policy.ChannelIDs = %v, want [1 2]", cfg.Policy.ChannelIDs)
	}
}

func TestUpdateConfigFromMap_StructValidJSONUpdates(t *testing.T) {
	cfg := &testConfigWithStruct{
		Policy: testNestedPolicy{Enabled: true, ChannelIDs: []int{1}},
	}
	err := UpdateConfigFromMap(cfg, map[string]string{
		"policy": `{"enabled":false,"channel_ids":[3,4]}`,
	})
	if err != nil {
		t.Fatalf("UpdateConfigFromMap failed: %v", err)
	}

	if cfg.Policy.Enabled {
		t.Fatalf("Policy.Enabled = true, want false")
	}
	if !reflect.DeepEqual(cfg.Policy.ChannelIDs, []int{3, 4}) {
		t.Fatalf("Policy.ChannelIDs = %v, want [3 4]", cfg.Policy.ChannelIDs)
	}
}
