package main

// linglong.yaml 写入门禁的测试：字段目录契约、语义 diff 归一化、G1–G7 门禁、
// 返回文本 / ai:config 数据、AIChat notice 注入与事件辅助函数。
// 风格与 project_yaml_test.go 保持一致：表驱动 + 中文注释 + t.TempDir()。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// gateBaseYAML 是一份合法的、带 builder_ui 的项目清单（顶层 build 由归一化生成）。
const gateBaseYAML = `version: "1"
package:
  id: cn.org.linyaps.demo
  name: demo
  version: 1.0.0.0
  description: 示例
  kind: app
base: org.deepin.base/25.2.2
runtime: org.deepin.runtime.dtk/25.2.2
command:
  - demo-app
builder_ui:
  script:
    build: echo building
    install: echo installing
  env_vars: export FOO=bar
  pre_exec: echo pre
`

// gateYAMLWithUI 返回只替换 builder_ui 段的合法清单，方便构造「删字段/删整段」用例。
func gateYAMLWithUI(ui string) string {
	return `version: "1"
package:
  id: cn.org.linyaps.demo
  name: demo
  version: 1.0.0.0
base: org.deepin.base/25.2.2
command:
  - demo-app
` + ui
}

// normalizedGateYAML 先跑一遍归一化，得到磁盘上「本工具写过的」内容。
func normalizedGateYAML(t *testing.T, content string) string {
	t.Helper()
	out, _, err := normalizeProjectYAML(content)
	if err != nil {
		t.Fatalf("归一化测试数据失败：%v", err)
	}
	return out
}

func mustParseGateYAML(t *testing.T, content string) *yaml.Node {
	t.Helper()
	root, err := parseYAML(content)
	if err != nil {
		t.Fatalf("解析测试 YAML 失败：%v\n%s", err, content)
	}
	return root
}

func findDiff(diffs []configDiff, key string) (configDiff, bool) {
	for _, d := range diffs {
		if d.Field.Key == key {
			return d, true
		}
	}
	return configDiff{}, false
}

// 字段目录是前后端契约：key / label / stateKey / 步骤号一个都不能少。
func TestConfigFieldCatalogContract(t *testing.T) {
	want := []struct {
		key      string
		label    string
		stateKey string
		step     int
	}{
		{"package.id", "包 ID", "id", 0},
		{"package.name", "包名", "name", 0},
		{"package.version", "版本", "version", 0},
		{"package.description", "描述", "description", 0},
		{"package.kind", "包类型", "kind", 0},
		{"base", "Base", "base", 1},
		{"runtime", "runtime", "runtime", 1},
		{"buildext.apt.build_depends", "编译依赖", "aptBuildDepends", 2},
		{"buildext.apt.depends", "运行依赖", "aptDepends", 2},
		{"sources", "源码资源", "sources", 1},
		{"builder_ui.script.build", "构建脚本", "buildScript", 2},
		{"builder_ui.script.install", "安装脚本", "installScript", 2},
		{"command", "启动命令", "exec", 3},
		{"builder_ui.env_vars", "环境变量", "envVars", 3},
		{"builder_ui.pre_exec", "前置命令", "preExec", 3},
	}
	if len(configFieldCatalog) != len(want) {
		t.Fatalf("字段目录数量 = %d，want %d", len(configFieldCatalog), len(want))
	}
	for i, w := range want {
		got := configFieldCatalog[i]
		if got.Key != w.key || got.Label != w.label || got.StateKey != w.stateKey || got.Step != w.step {
			t.Errorf("字段[%d] = {%s,%s,%s,%d}，want {%s,%s,%s,%d}",
				i, got.Key, got.Label, got.StateKey, got.Step, w.key, w.label, w.stateKey, w.step)
		}
	}

	protected := map[string]bool{}
	for _, f := range configFieldCatalog {
		if f.Protected {
			protected[f.Key] = true
		}
	}
	for _, key := range []string{
		"builder_ui.script.build", "builder_ui.script.install",
		"builder_ui.env_vars", "builder_ui.pre_exec",
	} {
		if !protected[key] {
			t.Errorf("受保护字段缺少 %s", key)
		}
	}
	if len(protected) != 4 {
		t.Errorf("受保护字段数量 = %d，want 4", len(protected))
	}
}

// 语义 diff 必须忽略键顺序、引号、CRLF、块标量末尾换行、command 标量/数组写法，
// 但真实的脚本/源码变化要能识别出来。
func TestDiffConfigFieldsNormalization(t *testing.T) {
	crlfOld := "version: \"1\"\npackage:\n  id: a\n  name: b\n  version: 1.0\nbase: x\n"
	cases := []struct {
		name       string
		oldContent string
		newContent string
		wantFields []string
		wantOps    []string
	}{
		{
			name: "键顺序与引号风格不同",
			oldContent: `version: "1"
package:
  id: a
  name: b
  version: "1.0"
base: 'x'
command:
  - demo-app
  - --flag
`,
			newContent: `base: x
command: demo-app --flag
version: 1
package:
  version: 1.0
  name: b
  id: a
`,
		},
		{
			name:       "CRLF 与注释不同",
			oldContent: crlfOld,
			newContent: strings.ReplaceAll(crlfOld, "\n", "\r\n") + "# 只是注释\r\n",
		},
		{
			name: "块标量末尾换行不同",
			oldContent: `builder_ui:
  script:
    build: |
      echo one
      echo two
`,
			newContent: `builder_ui:
  script:
    build: |-
      echo one
      echo two
`,
		},
		{
			name:       "command 标量与数组等价",
			oldContent: "command: demo-app --flag\n",
			newContent: "command:\n  - demo-app\n  - --flag\n",
		},
		{
			name: "脚本内容变化（按行数摘要）",
			oldContent: `builder_ui:
  script:
    build: |
      echo one
`,
			newContent: `builder_ui:
  script:
    build: |
      echo one
      echo two
`,
			wantFields: []string{"builder_ui.script.build"},
			wantOps:    []string{"update"},
		},
		{
			name: "源码资源变化",
			oldContent: `sources:
  - kind: git
    url: https://example.com/a.git
`,
			newContent: `sources:
  - kind: git
    url: https://example.com/b.git
`,
			wantFields: []string{"sources"},
			wantOps:    []string{"update"},
		},
		{
			name:       "只有注释变化",
			oldContent: "version: \"1\"\npackage:\n  id: a\n",
			newContent: "# 说明\nversion: \"1\"\npackage:\n  id: a\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diffs := diffConfigFields(
				mustParseGateYAML(t, c.oldContent),
				mustParseGateYAML(t, c.newContent),
			)
			if len(diffs) != len(c.wantOps) {
				t.Fatalf("diff 数量 = %d（%+v），want %d", len(diffs), diffs, len(c.wantOps))
			}
			for i, wantOp := range c.wantOps {
				if diffs[i].Field.Key != c.wantFields[i] || diffs[i].Op != wantOp {
					t.Errorf("diff[%d] = %s/%s，want %s/%s",
						i, diffs[i].Field.Key, diffs[i].Op, c.wantFields[i], wantOp)
				}
			}
		})
	}

	// 脚本变动的摘要必须是行数，而不是脚本原文。
	diffs := diffConfigFields(
		mustParseGateYAML(t, "builder_ui:\n  script:\n    build: |\n      echo one\n"),
		mustParseGateYAML(t, "builder_ui:\n  script:\n    build: |\n      echo one\n      echo two\n"),
	)
	if len(diffs) != 1 || diffs[0].Before != "1 行" || diffs[0].After != "2 行" {
		t.Fatalf("脚本 diff 摘要 = %+v，want 1 行 → 2 行", diffs)
	}
}

// diff 必须区分「键缺失」与「键存在但为空」：前者是 add/remove，后者是 update。
func TestDiffConfigFieldsMissingVsEmpty(t *testing.T) {
	oldContent := "builder_ui:\n  script:\n    build: echo x\n"
	newContent := oldContent + "  env_vars: \"\"\n"

	diffs := diffConfigFields(
		mustParseGateYAML(t, oldContent),
		mustParseGateYAML(t, newContent),
	)
	if len(diffs) != 1 || diffs[0].Op != "add" || diffs[0].Field.Key != "builder_ui.env_vars" {
		t.Fatalf("键从缺失到空串应为 add，实际 %+v", diffs)
	}
	if diffs[0].Before != "（缺失）" || diffs[0].After != "（空）" {
		t.Fatalf("空值摘要 = %q → %q", diffs[0].Before, diffs[0].After)
	}

	reverse := diffConfigFields(
		mustParseGateYAML(t, newContent),
		mustParseGateYAML(t, oldContent),
	)
	if len(reverse) != 1 || reverse[0].Op != "remove" {
		t.Fatalf("键从空串到缺失应为 remove，实际 %+v", reverse)
	}
	if reverse[0].Before != "（空）" || reverse[0].After != "（缺失）" {
		t.Fatalf("反向空值摘要 = %q → %q", reverse[0].Before, reverse[0].After)
	}
}

// G1–G7 的各拦截分支：gate 名、message/hint 内容、被拦截时不返回待写内容。
func TestEvaluateYAMLWriteBlockedGates(t *testing.T) {
	oldNorm := normalizedGateYAML(t, gateBaseYAML)
	missingBase := strings.Replace(oldNorm, "base: org.deepin.base/25.2.2\n", "", 1)
	unknownEnvVars := strings.Replace(oldNorm, "env_vars:", "envVars:", 1)
	changedID := strings.Replace(oldNorm, "id: cn.org.linyaps.demo", "id: cn.org.other", 1)

	cases := []struct {
		name        string
		oldExists   bool
		oldContent  string
		newContent  string
		wantGate    string
		wantMessage string
		wantHint    string
	}{
		{
			name:        "G1 语法错误",
			newContent:  "package: [\n",
			wantGate:    "yaml_syntax",
			wantMessage: "YAML 语法错误",
		},
		{
			name:        "G2 缺少必需字段",
			oldExists:   true,
			oldContent:  oldNorm,
			newContent:  missingBase,
			wantGate:    "required_fields",
			wantMessage: "缺少 base",
		},
		{
			name:        "G3 builder_ui 未知键并给建议",
			oldExists:   true,
			oldContent:  oldNorm,
			newContent:  unknownEnvVars,
			wantGate:    "unknown_key",
			wantMessage: "envVars",
			wantHint:    "env_vars",
		},
		{
			name:       "G3 顶层自造 builder 键",
			oldExists:  true,
			oldContent: oldNorm,
			newContent: "builderUI:\n  script: {}\n" + oldNorm,
			wantGate:   "unknown_key",
			wantHint:   "builder_ui",
		},
		{
			name:        "G4 漏写构建脚本",
			oldExists:   true,
			oldContent:  oldNorm,
			newContent:  gateYAMLWithUI("builder_ui:\n  script:\n    install: echo installing\n"),
			wantGate:    "lost_field",
			wantMessage: "构建脚本",
			wantHint:    "显式写成空串",
		},
		{
			name:        "G6 修改 package.id",
			oldExists:   true,
			oldContent:  oldNorm,
			newContent:  changedID,
			wantGate:    "protected_change",
			wantMessage: "package.id",
		},
		{
			name:        "G6 删除整个 builder_ui",
			oldExists:   true,
			oldContent:  oldNorm,
			newContent:  gateYAMLWithUI(""),
			wantGate:    "protected_change",
			wantMessage: "builder_ui",
		},
		{
			name:        "G7 只改注释",
			oldExists:   true,
			oldContent:  oldNorm,
			newContent:  "# 只加一行注释\n" + oldNorm,
			wantGate:    "no_change",
			wantMessage: "注释",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := evaluateYAMLWrite(c.oldExists, c.oldContent, c.newContent)
			if res.Status != "blocked" {
				t.Fatalf("status = %q，want blocked（res=%+v）", res.Status, res)
			}
			if res.Gate != c.wantGate {
				t.Fatalf("gate = %q，want %q", res.Gate, c.wantGate)
			}
			if !strings.Contains(res.Message, c.wantMessage) {
				t.Errorf("message %q 不含 %q", res.Message, c.wantMessage)
			}
			if c.wantHint != "" && !strings.Contains(res.Hint, c.wantHint) {
				t.Errorf("hint %q 不含 %q", res.Hint, c.wantHint)
			}
			if res.Content != "" || len(res.Diffs) != 0 {
				t.Errorf("拦截时不应返回待写内容/diff：%+v", res)
			}
		})
	}
}

// 放行分支：新建、显式空串清空、旧项目首次加 builder_ui、G5 修复派生 build、
// 旧文件不可解析、noop。
func TestEvaluateYAMLWriteSuccess(t *testing.T) {
	oldNorm := normalizedGateYAML(t, gateBaseYAML)
	legacy := `version: "1"
package:
  id: cn.org.linyaps.legacy
  name: legacy
  version: 1.0.0.0
base: org.deepin.base/25.2.2
build: make
`
	legacyWithUI := legacy + "\nbuilder_ui:\n  script:\n    build: make\n"
	// 旧项目种子场景：老项目只有顶层 build，没有 builder_ui，package.id 与新内容一致。
	legacySeed := `version: "1"
package:
  id: cn.org.linyaps.demo
  name: demo
  version: 1.0.0.0
base: org.deepin.base/25.2.2
build: echo old-build
`
	installOnly := gateYAMLWithUI("builder_ui:\n  script:\n    install: echo installing\n")
	explicitClearBuild := gateYAMLWithUI("builder_ui:\n  script:\n    build: \"\"\n    install: echo installing\n")
	wrongBuild := strings.Replace(gateBaseYAML, "builder_ui:", "build: echo wrong\nbuilder_ui:", 1)
	clearEnv := strings.Replace(oldNorm, "env_vars: export FOO=bar", "env_vars: \"\"", 1)

	cases := []struct {
		name       string
		oldExists  bool
		oldContent string
		newContent string
		wantNote   string
		check      func(t *testing.T, res yamlWriteResult)
	}{
		{
			name:       "新建文件",
			newContent: gateBaseYAML,
			wantNote:   "新建",
			check: func(t *testing.T, res yamlWriteResult) {
				if len(res.Diffs) == 0 {
					t.Error("新建文件应把已有字段记为 add")
				}
			},
		},
		{
			name:       "显式空串清空环境变量",
			oldExists:  true,
			oldContent: oldNorm,
			newContent: clearEnv,
			check: func(t *testing.T, res yamlWriteResult) {
				d, ok := findDiff(res.Diffs, "builder_ui.env_vars")
				if !ok || d.Op != "update" || d.After != "（空）" {
					t.Fatalf("env_vars diff = %+v，want update → （空）", d)
				}
				if !strings.Contains(res.Content, `env_vars: ""`) {
					t.Errorf("落盘内容应保留显式空串：\n%s", res.Content)
				}
			},
		},
		{
			name:       "旧项目首次加 builder_ui",
			oldExists:  true,
			oldContent: legacy,
			newContent: legacyWithUI,
			check: func(t *testing.T, res yamlWriteResult) {
				if _, ok := findDiff(res.Diffs, "builder_ui.script.build"); !ok {
					t.Fatalf("应识别出新增 builder_ui.script.build：%+v", res.Diffs)
				}
			},
		},
		{
			name:       "旧项目只补 install 时迁移旧顶层 build",
			oldExists:  true,
			oldContent: legacySeed,
			newContent: installOnly,
			wantNote:   "已迁移",
			check: func(t *testing.T, res yamlWriteResult) {
				if !strings.Contains(res.Content, "echo old-build") {
					t.Fatalf("旧顶层 build 不应被静默清掉：\n%s", res.Content)
				}
				if !strings.Contains(res.Content, "echo installing") {
					t.Errorf("新写的 install 脚本应保留：\n%s", res.Content)
				}
				if _, ok := findDiff(res.Diffs, "builder_ui.script.build"); !ok {
					t.Errorf("迁移出的 script.build 应出现在 diff 中：%+v", res.Diffs)
				}
			},
		},
		{
			name:       "旧项目显式空串清空 build 时不迁移",
			oldExists:  true,
			oldContent: legacySeed,
			newContent: explicitClearBuild,
			check: func(t *testing.T, res yamlWriteResult) {
				if strings.Contains(res.Content, "echo old-build") {
					t.Errorf("显式空串表示主动清空，不应再迁移旧 build：\n%s", res.Content)
				}
				if strings.Contains(res.Note, "已迁移") {
					t.Errorf("主动清空时不应提示迁移：%q", res.Note)
				}
			},
		},
		{
			name:       "G5 重算派生 build",
			oldExists:  true,
			oldContent: wrongBuild,
			newContent: wrongBuild,
			wantNote:   "未生效",
			check: func(t *testing.T, res yamlWriteResult) {
				if strings.Contains(res.Content, "echo wrong") {
					t.Errorf("错误的顶层 build 应被重算覆盖：\n%s", res.Content)
				}
				if !strings.Contains(res.Content, "echo building") {
					t.Errorf("重算后的 build 应来自 builder_ui：\n%s", res.Content)
				}
				if len(res.Diffs) != 0 {
					t.Errorf("只有派生 build 变化时不应有表单字段 diff：%+v", res.Diffs)
				}
			},
		},
		{
			name:       "旧文件无法解析按新建处理",
			oldExists:  true,
			oldContent: "package: [\n",
			newContent: gateBaseYAML,
			wantNote:   "无法解析",
			check: func(t *testing.T, res yamlWriteResult) {
				if _, err := parseYAML(res.Content); err != nil {
					t.Errorf("落盘内容应可解析：%v", err)
				}
			},
		},
		{
			name:       "文本完全相同为 noop",
			oldExists:  true,
			oldContent: oldNorm,
			newContent: oldNorm,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := evaluateYAMLWrite(c.oldExists, c.oldContent, c.newContent)
			if c.wantNote == "" && c.name == "文本完全相同为 noop" {
				if res.Status != "noop" || res.Content != "" {
					t.Fatalf("status = %q，want noop（res=%+v）", res.Status, res)
				}
				return
			}
			if res.Status != "ok" {
				t.Fatalf("status = %q，want ok（res=%+v）", res.Status, res)
			}
			if c.wantNote != "" && !strings.Contains(res.Note, c.wantNote) {
				t.Errorf("note %q 不含 %q", res.Note, c.wantNote)
			}
			if res.Content == "" {
				t.Error("status=ok 时应返回归一化后的待写内容")
			}
			if c.check != nil {
				c.check(t, res)
			}
		})
	}
}

// 端到端：toolWriteFile 写 linglong.yaml 时的返回文本、落盘内容、拦截不改文件、
// noop 不重复写，以及 toolSummary 的摘要文案。
func TestToolWriteFileLinglongGateAndSummary(t *testing.T) {
	dir := t.TempDir()
	app := &App{}

	first := app.executeToolForAI("s", dir, "write_file",
		`{"path":"linglong.yaml","content":`+jsonString(gateBaseYAML)+`}`)
	if !strings.HasPrefix(first, "status: ok") {
		t.Fatalf("首次写入应成功：%s", first)
	}
	if !strings.Contains(first, "版本（package.version）") {
		t.Errorf("changed 行应带 label 与规范 key：%s", first)
	}

	sum := toolSummary("write_file", `{"path":"linglong.yaml"}`, first)
	// 摘要只返回「文件（字段…）」：前端工具行会自行补上「写入文件 · 」前缀。
	if !strings.HasPrefix(sum, "linglong.yaml（") || !strings.Contains(sum, "版本") {
		t.Fatalf("toolSummary = %q，want linglong.yaml（…版本…）", sum)
	}

	data, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		t.Fatalf("读文件：%v", err)
	}
	written := string(data)
	root := mustParseGateYAML(t, written)
	if lookup(root, "build") == nil {
		t.Fatalf("落盘内容应包含按 builder_ui 生成的顶层 build：\n%s", written)
	}

	// 原样再写一次：noop，不重复改文件。
	again := app.executeToolForAI("s", dir, "write_file",
		`{"path":"linglong.yaml","content":`+jsonString(written)+`}`)
	if !strings.Contains(again, "status: noop") {
		t.Fatalf("相同内容应为 noop：%s", again)
	}
	afterNoop, _ := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if string(afterNoop) != written {
		t.Fatal("noop 不应改动文件")
	}

	// 漏写受保护的 script.build：拦截且文件保持原样。
	missingBuild := strings.Replace(written, "    build: echo building\n", "", 1)
	blocked := app.executeToolForAI("s", dir, "write_file",
		`{"path":"linglong.yaml","content":`+jsonString(missingBuild)+`}`)
	if !strings.Contains(blocked, "status: blocked") || !strings.Contains(blocked, "gate: lost_field") {
		t.Fatalf("漏写构建脚本应被 lost_field 拦截：%s", blocked)
	}
	afterBlocked, _ := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if string(afterBlocked) != written {
		t.Fatal("拦截时不应改动文件")
	}
	blockedSummary := toolSummary("write_file", `{"path":"linglong.yaml"}`, blocked)
	if !strings.Contains(blockedSummary, "门禁拦截：lost_field") {
		t.Fatalf("拦截摘要 = %q", blockedSummary)
	}

	// 普通文件仍保持原来的「已写入」返回文本。
	plain := app.executeToolForAI("s", dir, "write_file",
		`{"path":"build.sh","content":"#!/bin/bash\necho hi"}`)
	if !strings.Contains(plain, "已写入 build.sh") {
		t.Fatalf("普通文件写入文本 = %q", plain)
	}
}

// 旧项目迁移端到端：磁盘上只有顶层 build，AI 只补 builder_ui.script.install 时，
// 旧 build 必须被种进 script.build 并保留在重算后的顶层 build 里。
func TestToolWriteFileMigratesLegacyBuild(t *testing.T) {
	dir := t.TempDir()
	legacy := `version: "1"
package:
  id: cn.org.linyaps.demo
  name: demo
  version: 1.0.0.0
base: org.deepin.base/25.2.2
build: echo old-build
`
	if err := os.WriteFile(filepath.Join(dir, "linglong.yaml"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	newContent := "# 迁移时注释保留\n" + gateYAMLWithUI("builder_ui:\n  script:\n    install: echo installing\n")
	out := app.executeToolForAI("s", dir, "write_file",
		`{"path":"linglong.yaml","content":`+jsonString(newContent)+`}`)
	if !strings.HasPrefix(out, "status: ok") {
		t.Fatalf("迁移写入应成功：%s", out)
	}
	if !strings.Contains(out, "旧项目的顶层 build 已迁移为 builder_ui.script.build") {
		t.Fatalf("返回 note 应提示迁移：%s", out)
	}

	data, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		t.Fatalf("读文件：%v", err)
	}
	if !strings.Contains(string(data), "迁移时注释保留") {
		t.Errorf("迁移后应保留新内容里的注释：\n%s", string(data))
	}
	root := mustParseGateYAML(t, string(data))
	build := lookup(root, "build")
	if build == nil || !strings.Contains(build.Value, "echo old-build") {
		t.Fatalf("迁移后顶层 build 应包含旧脚本：\n%s", string(data))
	}
	script := lookup(lookup(root, "builder_ui"), "script")
	if got := canonicalScalarText(lookup(script, "build")); got != "echo old-build" {
		t.Fatalf("builder_ui.script.build = %q，want echo old-build", got)
	}
}

// ai:config 复用 diff 结果：字段/标签/步骤/stateKey/op 原样映射。
func TestConfigChangesFromDiff(t *testing.T) {
	diffs := []configDiff{
		{
			Field: configField{Key: "package.version", Label: "版本", Step: 0, StateKey: "version"},
			Op:    "update",
		},
		{
			Field: configField{Key: "builder_ui.script.build", Label: "构建脚本", Step: 2, StateKey: "buildScript"},
			Op:    "add",
		},
	}
	changes := configChanges(diffs)
	if len(changes) != 2 {
		t.Fatalf("changes = %+v", changes)
	}
	if changes[0].Field != "package.version" || changes[0].Label != "版本" ||
		changes[0].Step != 0 || changes[0].StateKey != "version" || changes[0].Op != "update" {
		t.Errorf("changes[0] = %+v", changes[0])
	}
	if changes[1].Field != "builder_ui.script.build" || changes[1].Step != 2 || changes[1].Op != "add" {
		t.Errorf("changes[1] = %+v", changes[1])
	}
}

// 拦截 / 成功 / noop 的返回文本必须符合契约字段，前端才不用解析自然语言。
func TestFormatYAMLWriteResult(t *testing.T) {
	ok := formatYAMLWriteResult(yamlWriteResult{
		Status: "ok",
		Diffs: []configDiff{{
			Field:  configField{Key: "package.version", Label: "版本"},
			Op:     "update",
			Before: "1.0.0.0",
			After:  "1.0.0.1",
		}},
		Note: "测试说明",
	})
	for _, want := range []string{"status: ok", "changed:", "- 版本（package.version）：1.0.0.0 → 1.0.0.1", "note: 测试说明"} {
		if !strings.Contains(ok, want) {
			t.Errorf("ok 返回缺 %q：\n%s", want, ok)
		}
	}

	blocked := formatYAMLWriteResult(blockedYAMLResult("lost_field", "漏写了构建脚本", "请显式写空串"))
	for _, want := range []string{"status: blocked", "gate: lost_field", "message: 漏写了构建脚本", "hint: 请显式写空串"} {
		if !strings.Contains(blocked, want) {
			t.Errorf("blocked 返回缺 %q：\n%s", want, blocked)
		}
	}

	noop := formatYAMLWriteResult(yamlWriteResult{Status: "noop", Message: "没有变化"})
	if !strings.Contains(noop, "status: noop") || !strings.Contains(noop, "message: 没有变化") {
		t.Errorf("noop 返回异常：%s", noop)
	}
}

// AIChat 的 notice 必须插在系统上下文之后、history 之前，且不进入可见历史。
func TestChatMessagesNoticeInjection(t *testing.T) {
	history := []AIChatMessage{
		{Role: "user", Content: "第一问"},
		{Role: "assistant", Content: "第一答"},
		{Role: "user", Content: "第二问"},
	}
	messages, err := chatMessages("系统上下文", "已自动保存当前表单", history)
	if err != nil {
		t.Fatalf("chatMessages: %v", err)
	}
	if len(messages) != 5 {
		t.Fatalf("消息数量 = %d，want 5：%+v", len(messages), messages)
	}
	wantRoles := []string{"system", "system", "user", "assistant", "user"}
	for i, want := range wantRoles {
		if messages[i].Role != want {
			t.Errorf("messages[%d].Role = %q，want %q", i, messages[i].Role, want)
		}
	}
	if messages[0].Content != "系统上下文" {
		t.Errorf("messages[0] = %q", messages[0].Content)
	}
	if messages[1].Content != "已自动保存当前表单" {
		t.Errorf("notice 内容 = %q", messages[1].Content)
	}
	if messages[2].Content != "第一问" {
		t.Errorf("history 起点被移动：%q", messages[2].Content)
	}

	// notice 为空（或只有空白）时不插入 system 通知。
	plain, err := chatMessages("系统上下文", "  ", []AIChatMessage{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("chatMessages(no notice): %v", err)
	}
	if len(plain) != 2 || plain[0].Role != "system" || plain[1].Role != "user" {
		t.Fatalf("无 notice 时消息 = %+v", plain)
	}

	// 历史最后一条不是用户消息：与 AIChat 原来的错误语义一致。
	if _, err := chatMessages("系统上下文", "", []AIChatMessage{{Role: "assistant", Content: "hi"}}); err == nil ||
		!strings.Contains(err.Error(), "最后一条") {
		t.Fatalf("期望「最后一条」错误，实际 %v", err)
	}

	// 历史里只有空内容用户消息：没有可发送内容。
	if _, err := chatMessages("系统上下文", "", []AIChatMessage{{Role: "user", Content: " "}}); err == nil ||
		!strings.Contains(err.Error(), "没有可发送") {
		t.Fatalf("期望「没有可发送」错误，实际 %v", err)
	}
}

// 测试用 &App{}（a.app == nil）时事件辅助函数不能 panic；事件 message 截到 120 字。
func TestGateEventHelpersWithoutApp(t *testing.T) {
	app := &App{}
	app.emitAIConfig("s", []aiConfigChange{{Field: "base", Label: "Base", Step: 1, StateKey: "base", Op: "update"}})
	app.emitAIGate("s", "lost_field", strings.Repeat("长", 200))

	got := truncateRunes(strings.Repeat("长", 200), 120)
	if n := len([]rune(got)); n != 120 {
		t.Fatalf("截断后长度 = %d，want 120", n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("截断后应以省略号结尾：%q", got)
	}
	if short := truncateRunes("短消息", 120); short != "短消息" {
		t.Fatalf("未超长时不应改动：%q", short)
	}
}
