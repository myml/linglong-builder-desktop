package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const yamlOnlyUI = `version: "1"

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
`

// 顶层 build 应该由 builder_ui 合成，且与前端 generate.ts 的拼法一致。
func TestNormalizeProjectYAMLComposesBuild(t *testing.T) {
	out, note, err := normalizeProjectYAML(yamlOnlyUI)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	want := "echo building" + buildInstallSeparator + "echo installing" +
		profileSeparator + profileScript
	root, err := parseYAML(out)
	if err != nil {
		t.Fatalf("归一化结果不是合法 YAML：%v\n%s", err, out)
	}
	got := lookup(root, "build")
	if got == nil {
		t.Fatalf("缺少 build 字段：\n%s", out)
	}
	if strings.TrimSpace(got.Value) != strings.TrimSpace(want) {
		t.Fatalf("build 内容不符合预期：\nwant: %q\n got: %q", want, got.Value)
	}
	if note == "" {
		t.Fatal("应返回改动说明")
	}
	// 其余字段保持原样。
	for _, keep := range []string{"description: 示例", "runtime: org.deepin.runtime.dtk/25.2.2", "  - demo-app", "env_vars: export FOO=bar"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("归一化后丢失了 %q：\n%s", keep, out)
		}
	}
}

// 已经一致时不应重复改写（幂等）。
func TestNormalizeProjectYAMLIdempotent(t *testing.T) {
	once, _, err := normalizeProjectYAML(yamlOnlyUI)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	twice, note, err := normalizeProjectYAML(once)
	if err != nil {
		t.Fatalf("normalize twice: %v", err)
	}
	if twice != once {
		t.Fatalf("第二次归一化又改了内容：\n--- once ---\n%s\n--- twice ---\n%s", once, twice)
	}
	if note != "" {
		t.Fatalf("幂等时不应有说明，得到 %q", note)
	}
}

// 旧项目（无 builder_ui）保持原样。
func TestNormalizeProjectYAMLLegacyUntouched(t *testing.T) {
	legacy := `version: "1"
package:
  id: cn.org.linyaps.legacy
  name: legacy
  version: 1.0.0.0
base: org.deepin.base/25.2.2
build: |-
  make
`
	out, note, err := normalizeProjectYAML(legacy)
	if err != nil {
		t.Fatalf("normalize legacy: %v", err)
	}
	if out != legacy || note != "" {
		t.Fatalf("旧项目不应被改动：note=%q\n%s", note, out)
	}
}

// 模型直接写顶层 build 时会被覆盖，并给出提示。
func TestNormalizeProjectYAMLOverridesModelBuild(t *testing.T) {
	content := strings.Replace(yamlOnlyUI, "builder_ui:", "build: |-\n  echo model-edit\n\nbuilder_ui:", 1)
	out, note, err := normalizeProjectYAML(content)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if strings.Contains(out, "echo model-edit") {
		t.Fatalf("模型写的 build 应被覆盖：\n%s", out)
	}
	if !strings.Contains(note, "已被覆盖") {
		t.Fatalf("应提示 build 被覆盖，得到 %q", note)
	}
}

// 环境变量 / 前置命令非空时要追加 profile 段；都为空时不追加。
func TestComposeBuildProfileSection(t *testing.T) {
	withEnv := composeBuild(builderUIScript{build: "make", envVars: "export A=1"})
	if !strings.Contains(withEnv, profileSeparator+profileScript) {
		t.Fatalf("缺少 profile 段：%q", withEnv)
	}
	plain := composeBuild(builderUIScript{build: "make", install: "make install"})
	if strings.Contains(plain, "profile") {
		t.Fatalf("不应有 profile 段：%q", plain)
	}
	if plain != "make"+buildInstallSeparator+"make install" {
		t.Fatalf("拼接结果异常：%q", plain)
	}
	only := composeBuild(builderUIScript{build: "make"})
	if only != "make" {
		t.Fatalf("只有 build 时不应有分隔符：%q", only)
	}
}

func TestValidateLinglongConfig(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"语法错误", "package: [\n", "YAML 语法错误"},
		{"根不是映射", "- a\n- b\n", "根节点必须是映射"},
		{"缺 version", "package:\n  id: a\n  name: b\n  version: 1.0\nbase: x\n", "缺少 version"},
		{"缺 package.id", "version: \"1\"\npackage:\n  name: b\n  version: 1.0\nbase: x\n", "缺少 package.id"},
		{"缺 base", "version: \"1\"\npackage:\n  id: a\n  name: b\n  version: 1.0\n", "缺少 base"},
		{"build 不是字符串", "version: \"1\"\npackage:\n  id: a\n  name: b\n  version: 1.0\nbase: x\nbuild:\n  - a\n", "build 必须是字符串"},
		{"command 元素不是字符串", "version: \"1\"\npackage:\n  id: a\n  name: b\n  version: 1.0\nbase: x\ncommand:\n  - {a: 1}\n", "command 只能是字符串"},
		{"多文档", "version: \"1\"\n---\nversion: \"2\"\n", "只支持单个 YAML 文档"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkProjectYAML(c.content)
			if err == nil {
				t.Fatalf("期望报错，实际通过")
			}
			if !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("错误信息 %q 不含 %q", err.Error(), c.wantErr)
			}
		})
	}
}

// write_file 写坏的 linglong.yaml 必须报错且不落盘。
func TestToolWriteFileValidatesProjectYAML(t *testing.T) {
	dir := t.TempDir()
	app := &App{}
	// 先写一份合法文件，确认后续失败不会覆盖它。
	ok := app.executeToolForAI("test-session", dir, "write_file",
		`{"path":"linglong.yaml","content":`+jsonString(yamlOnlyUI)+`}`)
	if !strings.Contains(ok, "status: ok") {
		t.Fatalf("合法文件应写入成功：%s", ok)
	}
	before, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		t.Fatalf("读文件：%v", err)
	}

	bad := app.executeToolForAI("test-session", dir, "write_file",
		`{"path":"linglong.yaml","content":`+jsonString("package: [\n")+`}`)
	if !strings.Contains(bad, "status: blocked") || !strings.Contains(bad, "gate: yaml_syntax") {
		t.Fatalf("非法 YAML 应返回语法门禁拦截：%s", bad)
	}
	after, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		t.Fatalf("读文件：%v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("校验失败时不应改动文件")
	}
}

// jsonString 把字符串编码成 JSON 字面量，方便拼 tool 参数。
func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
