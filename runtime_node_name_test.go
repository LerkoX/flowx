package flowx

import (
	"context"
	"strings"
	"testing"
)

// TestUpdateConfig_NodeDisplayNameRename 覆盖「已执行节点改画布标题」：
// Name 只用于展示、不参与执行，nodeConfigEqual 会忽略它，因此改名不进修改集；
// UpdateConfig 必须把它单独合并进运行中配置，否则导出快照回旧名
// （2026-12-01 exec 2151 实测：续跑快照改标题无效）。
func TestUpdateConfig_NodeDisplayNameRename(t *testing.T) {
	ctx := context.Background()
	rt := NewRuntime(ctx).(*RuntimeImpl)
	// A 已是 success（已执行），B/C 未执行
	_, _ = helperSetupModifiableWorkflow(t, rt, "rename")

	renameYAML := `Version: "1.0"
Name: modify-test
Executors:
  local:
    type: local
    config: {}
Graph: |
  stateDiagram-v2
    [*] --> A
    A --> B
    B --> C
    C --> [*]
Nodes:
  A:
    name: 检查点 · 开工基线
    executor: local
    steps:
      - name: step1
        run: echo A
  B:
    name: 实施① · 改标题
    executor: local
    steps:
      - name: step1
        run: echo B
  C:
    name: 合并① · 交付
    executor: local
    steps:
      - name: step1
        run: echo C
`
	if err := rt.UpdateConfig(ctx, "rename", renameYAML); err != nil {
		t.Fatalf("UpdateConfig() 改标题应被接受（Name 不影响执行语义），got error = %v", err)
	}

	cfg := rt.workflowConfigs["rename"]
	want := map[string]string{
		"A": "检查点 · 开工基线",
		"B": "实施① · 改标题",
		"C": "合并① · 交付",
	}
	for nodeID, name := range want {
		if got := cfg.Nodes[nodeID].Name; got != name {
			t.Errorf("node %s 显示名应为 %q，got %q", nodeID, name, got)
		}
	}

	// 导出快照必须带上新标题（前端画布直接读快照的 Nodes.<id>.name）
	snapshot, err := rt.ExportConfig("rename")
	if err != nil {
		t.Fatalf("ExportConfig() error = %v", err)
	}
	for nodeID, name := range want {
		if !strings.Contains(snapshot, "name: "+name) {
			t.Errorf("导出的快照应含节点 %s 的标题 %q，snapshot=\n%s", nodeID, name, snapshot)
		}
	}
}

// TestUpdateConfig_NodeDisplayNameEmptyIgnored 空名不得清掉已有标题
// （编写态 YAML 不写 name 时，不应把快照里的标题抹成空）。
func TestUpdateConfig_NodeDisplayNameEmptyIgnored(t *testing.T) {
	ctx := context.Background()
	rt := NewRuntime(ctx).(*RuntimeImpl)
	_, _ = helperSetupModifiableWorkflow(t, rt, "rename-empty")

	noNameYAML := `Version: "1.0"
Name: modify-test
Executors:
  local:
    type: local
    config: {}
Graph: |
  stateDiagram-v2
    [*] --> A
    A --> B
    B --> C
    C --> [*]
Nodes:
  A:
    executor: local
    steps:
      - name: step1
        run: echo A
  B:
    executor: local
    steps:
      - name: step1
        run: echo B
  C:
    executor: local
    steps:
      - name: step1
        run: echo C
`
	if err := rt.UpdateConfig(ctx, "rename-empty", noNameYAML); err != nil {
		t.Fatalf("UpdateConfig() error = %v", err)
	}

	cfg := rt.workflowConfigs["rename-empty"]
	if got := cfg.Nodes["A"].Name; got != "A" {
		t.Errorf("空名不应覆盖已有标题，got %q", got)
	}
}
