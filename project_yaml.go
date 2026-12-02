package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// 本文件负责「AI 写 linglong.yaml」时的两步处理：
//  1. 校验：YAML 语法 + linglong 必需字段（package.id/name/version、version、base），
//     不合法就直接报错、不落盘；
//  2. 归一化：顶层 build 由 builder_ui 合成（与前端 frontend/src/lib/generate.ts 一致），
//     避免模型手工维护两份内容导致漂移。没有 builder_ui 的旧项目保持原样。
//
// 之所以放在后端：write_file 的返回结果由后端组装，归一化后能立刻告诉模型
// 「你写的顶层 build 已被覆盖，请改 builder_ui」，形成闭环。

const (
	// 与前端 generate.ts 完全一致的拼接片段，改动时必须同步，并用 golden 测试兜住。
	buildInstallSeparator = "\n\n# ============ install ============\n\n"
	profileSeparator      = "\n\n# ============ profile ============\n\n"
	profileScript         = "mkdir $PREFIX/etc\ncp profile $PREFIX/etc/"

	// projectYAMLName 是项目清单文件名，只有写它时才校验 + 归一化。
	projectYAMLName = "linglong.yaml"
)

// isProjectYAMLPath 判断要写入的文件是不是项目清单。
func isProjectYAMLPath(p string) bool {
	return filepath.Base(strings.TrimSpace(p)) == projectYAMLName
}

// builderUIScript 是 builder_ui 段里与 build 合成相关的字段。
type builderUIScript struct {
	build    string
	install  string
	envVars  string
	preExec  string
	hasUI    bool // 存在 builder_ui 段
	hasBuild bool // 存在 build 键（用于判断是否需要删除）
}

// composeBuild 按前端规则把 builder_ui 合成顶层 build 脚本。
func composeBuild(s builderUIScript) string {
	parts := make([]string, 0, 2)
	if v := strings.TrimSpace(s.build); v != "" {
		parts = append(parts, v)
	}
	if v := strings.TrimSpace(s.install); v != "" {
		parts = append(parts, v)
	}
	build := strings.Join(parts, buildInstallSeparator)
	if strings.TrimSpace(s.envVars) != "" || strings.TrimSpace(s.preExec) != "" {
		if build != "" {
			build += profileSeparator + profileScript
		} else {
			build = strings.TrimLeft(profileSeparator, "\n") + profileScript
		}
	}
	return build
}

// parseYAML 解析为 yaml.Node（保留注释与键顺序），并拒绝多文档。
func parseYAML(content string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(strings.NewReader(content))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("文件为空")
		}
		return nil, fmt.Errorf("YAML 语法错误：%v", strings.TrimSpace(err.Error()))
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("只支持单个 YAML 文档（文件里有多个 --- 分隔的文档）")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("YAML 语法错误：%v", strings.TrimSpace(err.Error()))
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("文件内容不是合法的 YAML 文档")
	}
	return doc.Content[0], nil
}

// lookup 在映射节点中查找 key，找不到返回 nil。
func lookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// lookupKeyNode 返回 key 节点本身（用于删除键值对）。
func lookupKeyNode(m *yaml.Node, key string) (*yaml.Node, int) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], i
		}
	}
	return nil, -1
}

func setScalar(m *yaml.Node, key, value string) {
	if i := indexOfKey(m, key); i >= 0 {
		n := &yaml.Node{Kind: yaml.ScalarNode, Value: value}
		if strings.Contains(value, "\n") {
			n.Style = yaml.LiteralStyle
			n.Value = strings.TrimRight(value, "\n") + "\n"
		}
		m.Content[i+1] = n
		return
	}
	n := &yaml.Node{Kind: yaml.ScalarNode, Value: value}
	if strings.Contains(value, "\n") {
		n.Style = yaml.LiteralStyle
		n.Value = strings.TrimRight(value, "\n") + "\n"
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: key},
		n,
	)
}

func indexOfKey(m *yaml.Node, key string) int {
	if m == nil || m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func removeKey(m *yaml.Node, key string) {
	if i := indexOfKey(m, key); i >= 0 {
		m.Content = append(m.Content[:i], m.Content[i+2:]...)
	}
}

// lineOf 返回节点所在行（1 起），用于错误提示。
func lineOf(n *yaml.Node) int {
	if n == nil || n.Line == 0 {
		return 0
	}
	return n.Line
}

func scalarText(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Value)
}

// validateLinglong 校验 linglong.yaml 的必需结构与字段类型。
// 只做「写得对不对」的检查，不做业务语义校验（那交给 ll-builder）。
func validateLinglong(root *yaml.Node) error {
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("根节点必须是映射（key: value）结构，实际是 %s", kindName(root.Kind))
	}
	if v := lookup(root, "version"); v == nil {
		return fmt.Errorf("缺少 version 字段")
	} else if v.Kind != yaml.ScalarNode || scalarText(v) == "" {
		return fmt.Errorf("version 必须是非空字符串（第 %d 行）", lineOf(v))
	}

	pkg := lookup(root, "package")
	if pkg == nil {
		return fmt.Errorf("缺少 package 段")
	}
	if pkg.Kind != yaml.MappingNode {
		return fmt.Errorf("package 必须是映射结构（第 %d 行）", lineOf(pkg))
	}
	for _, key := range []string{"id", "name", "version"} {
		v := lookup(pkg, key)
		if v == nil {
			return fmt.Errorf("缺少 package.%s", key)
		}
		if v.Kind != yaml.ScalarNode || scalarText(v) == "" {
			return fmt.Errorf("package.%s 必须是非空字符串（第 %d 行）", key, lineOf(v))
		}
	}

	if v := lookup(root, "base"); v == nil {
		return fmt.Errorf("缺少 base 字段")
	} else if v.Kind != yaml.ScalarNode || scalarText(v) == "" {
		return fmt.Errorf("base 必须是非空字符串（第 %d 行）", lineOf(v))
	}

	if v := lookup(root, "build"); v != nil && v.Kind != yaml.ScalarNode {
		return fmt.Errorf("build 必须是字符串（多行脚本用 |-）（第 %d 行）", lineOf(v))
	}

	if v := lookup(root, "command"); v != nil {
		switch v.Kind {
		case yaml.SequenceNode:
			for _, item := range v.Content {
				if item.Kind != yaml.ScalarNode {
					return fmt.Errorf("command 只能是字符串数组（第 %d 行）", lineOf(item))
				}
			}
		case yaml.ScalarNode:
		default:
			return fmt.Errorf("command 必须是字符串或字符串数组（第 %d 行）", lineOf(v))
		}
	}

	if v := lookup(root, "builder_ui"); v != nil {
		if v.Kind != yaml.MappingNode {
			return fmt.Errorf("builder_ui 必须是映射结构（第 %d 行）", lineOf(v))
		}
		if script := lookup(v, "script"); script != nil {
			if script.Kind != yaml.MappingNode {
				return fmt.Errorf("builder_ui.script 必须是映射结构（第 %d 行）", lineOf(script))
			}
			for _, key := range []string{"build", "install"} {
				if n := lookup(script, key); n != nil && n.Kind != yaml.ScalarNode {
					return fmt.Errorf("builder_ui.script.%s 必须是字符串（第 %d 行）", key, lineOf(n))
				}
			}
		}
		for _, key := range []string{"env_vars", "pre_exec"} {
			if n := lookup(v, key); n != nil && n.Kind != yaml.ScalarNode {
				return fmt.Errorf("builder_ui.%s 必须是字符串（第 %d 行）", key, lineOf(n))
			}
		}
	}
	return nil
}

func kindName(k yaml.Kind) string {
	switch k {
	case yaml.DocumentNode:
		return "文档"
	case yaml.SequenceNode:
		return "数组"
	case yaml.MappingNode:
		return "映射"
	case yaml.ScalarNode:
		return "标量"
	case yaml.AliasNode:
		return "别名"
	default:
		return "未知"
	}
}

// readBuilderUIScript 读取 builder_ui 段中的脚本与环境变量字段。
func readBuilderUIScript(root *yaml.Node) builderUIScript {
	var s builderUIScript
	ui := lookup(root, "builder_ui")
	if ui == nil || ui.Kind != yaml.MappingNode {
		return s
	}
	s.hasUI = true
	if script := lookup(ui, "script"); script != nil && script.Kind == yaml.MappingNode {
		s.build = scalarText(lookup(script, "build"))
		s.install = scalarText(lookup(script, "install"))
	}
	s.envVars = scalarText(lookup(ui, "env_vars"))
	s.preExec = scalarText(lookup(ui, "pre_exec"))
	_, idx := lookupKeyNode(root, "build")
	s.hasBuild = idx >= 0
	return s
}

// normalizeProjectYAML 校验并按 builder_ui 重算顶层 build。
// 返回归一化后的内容、给模型看的一句说明（无改动时为空），以及错误。
func normalizeProjectYAML(content string) (string, string, error) {
	root, err := parseYAML(content)
	if err != nil {
		return "", "", err
	}
	if err := validateLinglong(root); err != nil {
		return "", "", err
	}

	ui := readBuilderUIScript(root)
	if !ui.hasUI {
		// 旧项目：没有 builder_ui，不做任何改动（表单会回退把顶层 build 当脚本）。
		return content, "", nil
	}

	composed := composeBuild(ui)
	oldBuild := ""
	if v := lookup(root, "build"); v != nil {
		oldBuild = v.Value
	}
	if strings.TrimSpace(composed) == strings.TrimSpace(oldBuild) {
		return content, "", nil
	}

	note := "顶层 build 已按 builder_ui 重新生成"
	if strings.TrimSpace(oldBuild) != "" && strings.TrimSpace(composed) != strings.TrimSpace(oldBuild) {
		// G5 要求明确告诉模型「你写的顶层 build 未生效」，避免它以为改对了。
		note = "顶层 build 已按 builder_ui 重新生成；你写的顶层 build 未生效（已被覆盖），" +
			"以后请只改 builder_ui.script.build / builder_ui.script.install"
	}
	if strings.TrimSpace(composed) == "" {
		removeKey(root, "build")
		note = "builder_ui 里没有脚本，顶层 build 已移除"
	} else {
		setScalar(root, "build", composed)
	}

	out, err := encodeYAML(root)
	if err != nil {
		return "", "", err
	}
	return out, note, nil
}

// encodeYAML 输出 YAML 文本（2 空格缩进，保留其余节点与注释）。
func encodeYAML(root *yaml.Node) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return "", fmt.Errorf("输出 YAML 失败：%v", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("输出 YAML 失败：%v", err)
	}
	return buf.String(), nil
}

// projectSummary 是项目清单里用于列表/卡片展示的最小信息。
type projectSummary struct {
	ID          string
	Description string
}

// readProjectSummary 读取项目目录下 linglong.yaml 的应用 ID 与介绍。
// 文件缺失、不可读或 YAML 不合法时返回零值而不是报错——最近项目列表
// 只是展示用途，单个坏项目不应该让整页变空。这里按节点读取标量值，
// 不做 validateLinglong 的完整校验（旧项目可能缺字段），也避免字段写成
// 数字等非字符串类型时整份摘要都读不出来。
func readProjectSummary(dir string) projectSummary {
	data, err := os.ReadFile(filepath.Join(dir, projectYAMLName))
	if err != nil {
		return projectSummary{}
	}
	root, err := parseYAML(string(data))
	if err != nil {
		return projectSummary{}
	}
	pkg := lookup(root, "package")
	return projectSummary{
		ID:          scalarText(lookup(pkg, "id")),
		Description: scalarText(lookup(pkg, "description")),
	}
}

// checkProjectYAML 校验 linglong.yaml 内容（供 AI 写文件前的快速检查使用）。
func checkProjectYAML(content string) error {
	root, err := parseYAML(content)
	if err != nil {
		return err
	}
	return validateLinglong(root)
}
