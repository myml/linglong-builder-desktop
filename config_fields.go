package main

// 本文件是「AI 写 linglong.yaml」的纯逻辑部分：字段目录、语义 diff 与 G1–G7 门禁。
// 文件读写与事件推送放在 ai.go 的 toolWriteFile 里，这样门禁本身不依赖磁盘、便于单测。
//
// 设计要点：
//   - 字段目录是前后端唯一契约：规范 key ↔ YAML 路径 ↔ 中文 label ↔ 前端 stateKey / 步骤；
//   - diff 以「字段目录」为单位而不是逐行文本，忽略键顺序、引号、CRLF、块标量末尾换行
//     与 command 的标量/数组写法，但严格区分「键缺失」和「键存在但为空」；
//   - 门禁返回可操作的中文 message / hint，模型据此修正后重试。

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// configField 描述 linglong.yaml 中一个参与表单往返的字段。
type configField struct {
	Key       string   // 规范 key（前端 ai:config 的 field 字段）
	Label     string   // 中文标签（返回给模型、前端工具行展示）
	StateKey  string   // 前端表单 state 键
	Step      int      // 前端步骤号（0-based）
	Path      []string // YAML 路径
	Protected bool     // 受保护字段：旧文件非空时漏写要拦截
	Script    bool     // 多行脚本：diff 摘要按行数而不是原文
}

// configFieldCatalog 是字段目录，顺序与前端表单步骤一致。
// 契约要求：字段、label、stateKey、步骤号都不可随意改动（前端按此定位）。
var configFieldCatalog = []configField{
	{Key: "package.id", Label: "包 ID", StateKey: "id", Step: 0, Path: []string{"package", "id"}},
	{Key: "package.name", Label: "包名", StateKey: "name", Step: 0, Path: []string{"package", "name"}},
	{Key: "package.version", Label: "版本", StateKey: "version", Step: 0, Path: []string{"package", "version"}},
	{Key: "package.description", Label: "描述", StateKey: "description", Step: 0, Path: []string{"package", "description"}},
	{Key: "package.kind", Label: "包类型", StateKey: "kind", Step: 0, Path: []string{"package", "kind"}},
	{Key: "base", Label: "Base", StateKey: "base", Step: 1, Path: []string{"base"}},
	{Key: "runtime", Label: "runtime", StateKey: "runtime", Step: 1, Path: []string{"runtime"}},
	{Key: "buildext.apt.build_depends", Label: "编译依赖", StateKey: "aptBuildDepends", Step: 2, Path: []string{"buildext", "apt", "build_depends"}},
	{Key: "buildext.apt.depends", Label: "运行依赖", StateKey: "aptDepends", Step: 2, Path: []string{"buildext", "apt", "depends"}},
	{Key: "sources", Label: "源码资源", StateKey: "sources", Step: 1, Path: []string{"sources"}},
	{Key: "builder_ui.script.build", Label: "构建脚本", StateKey: "buildScript", Step: 2, Path: []string{"builder_ui", "script", "build"}, Protected: true, Script: true},
	{Key: "builder_ui.script.install", Label: "安装脚本", StateKey: "installScript", Step: 2, Path: []string{"builder_ui", "script", "install"}, Protected: true, Script: true},
	{Key: "command", Label: "启动命令", StateKey: "exec", Step: 3, Path: []string{"command"}},
	{Key: "builder_ui.env_vars", Label: "环境变量", StateKey: "envVars", Step: 3, Path: []string{"builder_ui", "env_vars"}, Protected: true},
	{Key: "builder_ui.pre_exec", Label: "前置命令", StateKey: "preExec", Step: 3, Path: []string{"builder_ui", "pre_exec"}, Protected: true},
}

// builderUIAllowedKeys 是 builder_ui 段允许的键（白名单）。
var builderUIAllowedKeys = map[string]bool{
	"script":      true,
	"env_vars":    true,
	"pre_exec":    true,
	"name":        true,
	"description": true,
	"order":       true,
}

// configDiff 是一个字段的语义差异。
type configDiff struct {
	Field      configField
	Op         string // add / update / remove
	Before     string // 给模型看的摘要（缺失 / 空 / 行数 / 截断后的值）
	After      string
	BeforeText string // 归一化后的完整值，仅内部比较用
	AfterText  string
}

// yamlWriteResult 是一次 linglong.yaml 写入门禁的判定结果。
type yamlWriteResult struct {
	Status  string // ok / blocked / noop
	Gate    string // blocked 时的门禁名
	Message string // blocked: message 行；noop: 说明
	Hint    string // blocked: 可操作提示
	Content string // status=ok 时要落盘的内容（已归一化）
	Note    string // status=ok 时的补充说明
	Diffs   []configDiff
}

// blockedYAMLResult 构造一个拦截结果。
func blockedYAMLResult(gate, message, hint string) yamlWriteResult {
	return yamlWriteResult{Status: "blocked", Gate: gate, Message: message, Hint: hint}
}

// fieldNode 按路径取 YAML 节点，并返回「整条路径是否存在」。
// 与 scalarText 不同：键存在但值为空（如 build: ""）时 present 为 true，
// 这样门禁才能区分「漏写字段」和「显式清空」。
func fieldNode(root *yaml.Node, path []string) (*yaml.Node, bool) {
	n := root
	for _, key := range path {
		if n == nil || n.Kind != yaml.MappingNode {
			return nil, false
		}
		n = lookup(n, key)
		if n == nil {
			return nil, false
		}
	}
	return n, n != nil
}

// canonicalFieldValue 把字段值归一化成一个可比较的字符串。
func canonicalFieldValue(f configField, n *yaml.Node) string {
	if n == nil {
		return ""
	}
	switch {
	case f.Key == "command":
		return canonicalCommand(n)
	case f.Key == "sources":
		return canonicalNodeValue(n)
	case f.Script:
		return normalizeScriptText(n.Value)
	default:
		if n.Kind == yaml.ScalarNode {
			return strings.TrimSpace(n.Value)
		}
		return canonicalNodeValue(n)
	}
}

// canonicalScalarText 取标量的归一化文本（package.id 等比较用）。
func canonicalScalarText(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Value)
}

// canonicalNodeValue 把任意 YAML 节点转成稳定文本：映射键排序、忽略引号风格。
func canonicalNodeValue(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind {
	case yaml.AliasNode:
		return canonicalNodeValue(n.Alias)
	case yaml.ScalarNode:
		return strings.TrimSpace(n.Value)
	case yaml.SequenceNode:
		parts := make([]string, 0, len(n.Content))
		for _, item := range n.Content {
			parts = append(parts, canonicalNodeValue(item))
		}
		return "[" + strings.Join(parts, ",") + "]"
	case yaml.MappingNode:
		pairs := make([]string, 0, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			pairs = append(pairs,
				strings.TrimSpace(n.Content[i].Value)+"="+canonicalNodeValue(n.Content[i+1]))
		}
		sort.Strings(pairs) // 映射键顺序不影响语义
		return "{" + strings.Join(pairs, ",") + "}"
	default:
		return ""
	}
}

// canonicalCommand 把 command 的两种合法写法归一化为同一串：
//
//	command: demo-app --flag
//	command: [demo-app, --flag]
//
// 前端把 exec 按空白拆成数组、反向读回时按空格拼接，因此按「空白分隔的片段」比较。
func canonicalCommand(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind {
	case yaml.ScalarNode:
		return strings.Join(strings.Fields(n.Value), " ")
	case yaml.SequenceNode:
		fields := make([]string, 0, len(n.Content))
		for _, item := range n.Content {
			if item.Kind != yaml.ScalarNode {
				return canonicalNodeValue(n)
			}
			fields = append(fields, strings.Fields(item.Value)...)
		}
		return strings.Join(fields, " ")
	default:
		return canonicalNodeValue(n)
	}
}

// normalizeScriptText 归一化脚本内容：统一换行、去掉块标量末尾的换行/空白。
// YAML 的 | 与 |- 只差末尾换行，语义相同，不应算字段改动。
func normalizeScriptText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimRight(s, " \t\n")
}

// scriptLineCount 返回脚本行数（空脚本为 0）。
func scriptLineCount(n *yaml.Node) int {
	if n == nil {
		return 0
	}
	s := normalizeScriptText(n.Value)
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// summarizeFieldValue 生成 diff 里给模型看的字段摘要：脚本按行数，其它截断显示。
func summarizeFieldValue(f configField, n *yaml.Node, present bool) string {
	if !present {
		return "（缺失）"
	}
	if f.Script {
		if lines := scriptLineCount(n); lines > 0 {
			return fmt.Sprintf("%d 行", lines)
		}
		return "（空）"
	}
	text := canonicalFieldValue(f, n)
	text = strings.ReplaceAll(text, "\n", " ")
	if strings.TrimSpace(text) == "" {
		return "（空）"
	}
	return truncateRunes(strings.TrimSpace(text), 40)
}

// diffConfigFields 按字段目录对比旧/新 YAML 根节点，返回语义差异。
// oldRoot 为 nil 表示没有可比对的旧内容（新建文件 / 旧文件不可解析），
// 此时所有存在的字段都算 add。
func diffConfigFields(oldRoot, newRoot *yaml.Node) []configDiff {
	diffs := make([]configDiff, 0, len(configFieldCatalog))
	for _, f := range configFieldCatalog {
		oldNode, oldSet := fieldNode(oldRoot, f.Path)
		newNode, newSet := fieldNode(newRoot, f.Path)
		if !oldSet && !newSet {
			continue
		}

		var beforeText, afterText string
		if oldSet {
			beforeText = canonicalFieldValue(f, oldNode)
		}
		if newSet {
			afterText = canonicalFieldValue(f, newNode)
		}

		op := ""
		switch {
		case !oldSet && newSet:
			op = "add"
		case oldSet && !newSet:
			op = "remove"
		case beforeText != afterText:
			op = "update"
		}
		if op == "" {
			continue
		}
		diffs = append(diffs, configDiff{
			Field:      f,
			Op:         op,
			Before:     summarizeFieldValue(f, oldNode, oldSet),
			After:      summarizeFieldValue(f, newNode, newSet),
			BeforeText: beforeText,
			AfterText:  afterText,
		})
	}
	return diffs
}

// evaluateYAMLWrite 执行 G1–G7 门禁并返回写盘动作。
// oldExists=false 表示文件不存在（新建）；oldContent 为磁盘上的旧内容。
//
// 门禁顺序（与契约编号一致）：
//
//	G1 yaml_syntax → G2 required_fields → G3 unknown_key → G4 lost_field →
//	G5 derived_build（只修复，不拦截）→ G6 protected_change → G7 no_change。
//
// 文本完全相同返回 noop；旧文件不存在或无法解析时跳过 G4/G6/G7，按新建处理。
func evaluateYAMLWrite(oldExists bool, oldContent, newContent string) yamlWriteResult {
	// G1：语法必须合法，否则后续所有判断都没有意义。
	newRoot, err := parseYAML(newContent)
	if err != nil {
		return blockedYAMLResult("yaml_syntax", err.Error(),
			"请检查缩进、括号与冒号后的空格，修正后重新调用 write_file 写入完整文件。")
	}

	// G2：本工具与 ll-builder 都要求的必需字段。
	if err := validateLinglong(newRoot); err != nil {
		return blockedYAMLResult("required_fields", err.Error(),
			"linglong.yaml 至少需要 version、package.id、package.name、package.version、base；"+
				"请先 read_file 确认原内容，再补齐字段后整份写回。")
	}

	// G3：builder_ui 白名单 + 像本工具命名但不是 builder_ui 的顶层键。
	if r, blocked := unknownKeyGate(newRoot); blocked {
		return r
	}

	var oldRoot *yaml.Node
	oldUsable := false
	if oldExists {
		if root, err := parseYAML(oldContent); err == nil {
			oldRoot, oldUsable = root, true
		}
	}

	// G4：旧文件里非空的受保护字段，新内容不能「键缺失」（只能显式空串）。
	// 旧项目迁移（G4 的补充）：老项目没有 builder_ui、只有顶层 build。如果模型只补了
	// install 而漏写 script.build，normalize 会用空 build 重算，把旧脚本静默清掉；
	// 这里先把旧顶层 build 种进 builder_ui.script.build，再交给 G5 归一化。
	migratedOldBuild := false
	if oldUsable {
		if r, blocked := lostFieldGate(oldRoot, newRoot); blocked {
			return r
		}
		if seeded, ok := seedLegacyBuildIntoBuilderUI(oldRoot, newRoot); ok {
			newContent = seeded
			newRoot, err = parseYAML(newContent)
			if err != nil {
				return blockedYAMLResult("yaml_syntax", err.Error(),
					"请修正后重新调用 write_file 写入完整文件。")
			}
			migratedOldBuild = true
		}
	}

	// G5：顶层 build 一律按 builder_ui 重算；这里只修复、不拦截。
	normalized, normalizeNote, err := normalizeProjectYAML(newContent)
	if err != nil {
		// 前面已经 parse + validate 过，走到这里只可能是编码等异常，按语法门禁兜底。
		return blockedYAMLResult("yaml_syntax", err.Error(),
			"请修正后重新调用 write_file 写入完整文件。")
	}

	if migratedOldBuild {
		normalizeNote = joinNote("旧项目的顶层 build 已迁移为 builder_ui.script.build", normalizeNote)
	}

	// G6：删除整个 builder_ui 段 / 改删 package.id 属于破坏性改动。
	if oldUsable {
		if r, blocked := protectedChangeGate(oldRoot, newRoot); blocked {
			return r
		}
	}

	newNormRoot, err := parseYAML(normalized)
	if err != nil {
		return blockedYAMLResult("yaml_syntax", err.Error(),
			"请修正后重新调用 write_file 写入完整文件。")
	}
	diffs := diffConfigFields(nil, newNormRoot)
	if oldUsable {
		// 只算一次 diff：既用于返回给模型，也用于 ai:config 事件。
		diffs = diffConfigFields(oldRoot, newNormRoot)

		// 文本完全相同：不写盘、不发事件。
		if normalized == oldContent {
			return yamlWriteResult{
				Status:  "noop",
				Message: "内容与磁盘上的 linglong.yaml 完全一致，未写入。",
			}
		}

		// G7：字段没变但文本变了，基本只剩注释 / 格式改动。
		// normalizeNote 非空说明派生 build 被重算（G5 的修复），这种改动是允许的。
		if len(diffs) == 0 && normalizeNote == "" {
			return blockedYAMLResult("no_change",
				"字段内容没有任何变化，只有注释或格式变化；表单重写 linglong.yaml 时注释不会被保留。",
				"需要记录说明时，请写在对话里、builder_ui 脚本内的注释里，或项目根目录的 BUILD_NOTES.md；"+
					"确实要修改字段时，请把字段值一起写全后重新写入。")
		}
	}

	note := normalizeNote
	switch {
	case !oldExists:
		note = joinNote("新建文件", note)
	case !oldUsable:
		note = joinNote("旧文件无法解析，已按新建处理", note)
	}
	return yamlWriteResult{Status: "ok", Content: normalized, Note: note, Diffs: diffs}
}

// unknownKeyGate 是 G3：拦截 builder_ui 下白名单外的键，以及像本工具命名、
// 但不是 builder_ui 的顶层键（如 builderUI、builder-ui）。
func unknownKeyGate(root *yaml.Node) (yamlWriteResult, bool) {
	if root == nil || root.Kind != yaml.MappingNode {
		return yamlWriteResult{}, false
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i].Value
		if key == "builder_ui" || !looksLikeToolKey(key) {
			continue
		}
		return blockedYAMLResult("unknown_key",
			fmt.Sprintf("顶层键「%s」不是 linglong 的标准字段，也不是本工具的扩展字段名（应为 builder_ui）。", key),
			"本工具的表单扩展字段统一写在顶层 builder_ui 下（如 builder_ui.script.build / builder_ui.env_vars）；"+
				"请改用 builder_ui，不要自造顶层键。"), true
	}

	ui := lookup(root, "builder_ui")
	if ui == nil || ui.Kind != yaml.MappingNode {
		return yamlWriteResult{}, false
	}
	for i := 0; i+1 < len(ui.Content); i += 2 {
		key := ui.Content[i].Value
		if builderUIAllowedKeys[key] {
			continue
		}
		message := fmt.Sprintf("builder_ui 下不支持键「%s」。", key)
		hint := "builder_ui 只允许 script、env_vars、pre_exec、name、description、order。"
		if near := nearestBuilderUIKey(key); near != "" {
			hint = fmt.Sprintf("最接近的合法键是「%s」；", near) + hint
		}
		return blockedYAMLResult("unknown_key", message, hint), true
	}
	return yamlWriteResult{}, false
}

// looksLikeToolKey 判断顶层键名是否像本工具的命名（builder / ui 字样）。
// 不能直接用子串 "ui"：真正的 linglong 字段 build、buildext 里也包含 ui，
// 因此只认 builder 片段或 ui 作为独立词段（ui、build_ui、ui_config 等）。
func looksLikeToolKey(key string) bool {
	k := normalizeKeyName(key)
	if strings.Contains(k, "builder") {
		return true
	}
	return k == "ui" ||
		(strings.HasPrefix(k, "ui") && len(k) > 2) ||
		(strings.HasSuffix(k, "ui") && len(k) > 2)
}

// nearestBuilderUIKey 返回白名单里与 key 最接近的键（忽略大小写与下划线），
// 距离超过 2 时返回空串（避免给出离谱建议）。
func nearestBuilderUIKey(key string) string {
	target := normalizeKeyName(key)
	allowed := []string{"script", "env_vars", "pre_exec", "name", "description", "order"}
	best, bestDist := "", -1
	for _, candidate := range allowed {
		d := editDistance(target, normalizeKeyName(candidate))
		if bestDist < 0 || d < bestDist {
			best, bestDist = candidate, d
		}
	}
	if bestDist >= 0 && bestDist <= 2 {
		return best
	}
	return ""
}

// normalizeKeyName 去掉大小写与下划线差异：envVars / env_vars / ENV-VARS → envvars。
func normalizeKeyName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, "-", "")
	return s
}

// editDistance 计算两个字符串（按 rune）的 Levenshtein 距离。
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = minInt(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func minInt(vals ...int) int {
	m := vals[0]
	for _, v := range vals[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

// lostFieldGate 是 G4：旧文件里非空的 builder_ui 受保护字段，在新内容里不能
// 「键缺失」——要清空必须显式写空串。整个 builder_ui 段被删的情况留给 G6。
func lostFieldGate(oldRoot, newRoot *yaml.Node) (yamlWriteResult, bool) {
	if lookup(newRoot, "builder_ui") == nil {
		return yamlWriteResult{}, false
	}
	for _, f := range configFieldCatalog {
		if !f.Protected {
			continue
		}
		oldNode, oldSet := fieldNode(oldRoot, f.Path)
		if !oldSet || canonicalFieldValue(f, oldNode) == "" {
			continue
		}
		if _, newSet := fieldNode(newRoot, f.Path); !newSet {
			return blockedYAMLResult("lost_field",
				fmt.Sprintf("旧文件中的「%s」（%s）在新内容里缺失了。", f.Label, f.Key),
				fmt.Sprintf("若要清空请显式写成空串，例如 %s: \"\"；未修改的字段请原样保留，不要漏写。", f.Key)), true
		}
	}
	return yamlWriteResult{}, false
}

// seedLegacyBuildIntoBuilderUI 处理旧项目迁移：旧文件没有 builder_ui、只有顶层 build，
// 而新内容新增了 builder_ui 却漏写 script.build（键缺失，不是显式空串）时，把旧顶层
// build 原样种进 builder_ui.script.build，避免 G5 归一化把旧脚本静默清掉。
//
// 返回种植后的完整 YAML；不需要/无法种植时返回 ok=false。用 yaml.Node 局部 set，
// 不动新内容的其它节点与注释。
func seedLegacyBuildIntoBuilderUI(oldRoot, newRoot *yaml.Node) (string, bool) {
	if lookup(oldRoot, "builder_ui") != nil {
		return "", false
	}
	oldBuild := lookup(oldRoot, "build")
	if oldBuild == nil || oldBuild.Kind != yaml.ScalarNode || strings.TrimSpace(oldBuild.Value) == "" {
		return "", false
	}
	ui := lookup(newRoot, "builder_ui")
	if ui == nil || ui.Kind != yaml.MappingNode {
		return "", false
	}
	// 新内容显式写了 script.build（包括空串）都视为模型主动决定，不再种植。
	if _, exists := fieldNode(newRoot, []string{"builder_ui", "script", "build"}); exists {
		return "", false
	}

	script := lookup(ui, "script")
	if script == nil {
		script = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		ui.Content = append(ui.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "script"},
			script,
		)
	} else if script.Kind != yaml.MappingNode {
		// G2 已经拦截过非映射的 script，这里只是兜底。
		return "", false
	}
	setScalar(script, "build", oldBuild.Value)

	out, err := encodeYAML(newRoot)
	if err != nil {
		return "", false
	}
	return out, true
}

// protectedChangeGate 是 G6：禁止删除整个 builder_ui 段，禁止修改/删除 package.id。
func protectedChangeGate(oldRoot, newRoot *yaml.Node) (yamlWriteResult, bool) {
	if lookup(oldRoot, "builder_ui") != nil && lookup(newRoot, "builder_ui") == nil {
		return blockedYAMLResult("protected_change",
			"不能删除整个 builder_ui 段：旧文件里存在该段，新内容里缺失了。",
			"builder_ui 是表单中构建脚本、安装脚本、环境变量、前置命令的数据源；"+
				"要清空某个字段请显式写成空串，不要把整个 builder_ui 段删掉。"), true
	}

	oldID := lookup(lookup(oldRoot, "package"), "id")
	if oldID == nil {
		return yamlWriteResult{}, false
	}
	newID := lookup(lookup(newRoot, "package"), "id")
	if newID == nil {
		return blockedYAMLResult("protected_change",
			"不能删除 package.id（包 ID）。",
			"package.id 是应用的唯一标识；如需换包请新建项目，不要在原项目上改。"), true
	}
	before, after := canonicalScalarText(oldID), canonicalScalarText(newID)
	if before != after {
		return blockedYAMLResult("protected_change",
			fmt.Sprintf("不能修改 package.id（包 ID）：%s → %s。", before, after),
			"package.id 是应用的唯一标识，改动后会被当成另一个包；如需换包请新建项目。"), true
	}
	return yamlWriteResult{}, false
}

// joinNote 用「；」拼接非空说明片段。
func joinNote(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "；")
}
