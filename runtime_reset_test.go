package flowx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LerkoX/flowx/core"
)

// ResetFromNode（从指定节点开始重跑）端到端测试：
// 重置 → 允许改配置（UpdateConfig 不再报 cannot modify）→ Rerun 只重跑重置集，
// 上游输出复用不重跑。

// resetChainConfig 生成 A→B→C 三节点链，每个节点向各自 marker 文件追加一行
// （行数即执行次数）；bCmd 可注入自定义命令（用于重置后改配置）
func resetChainConfig(dir, bCmd string) string {
	if bCmd == "" {
		bCmd = "echo b >> " + filepath.Join(dir, "b.log")
	}
	return fmt.Sprintf(`
Version: "1.0"
Name: reset-chain-test
Executors:
  local:
    type: local
Graph: |
  stateDiagram-v2
    [*] --> A
    A --> B
    B --> C
    C --> [*]
Nodes:
  A:
    name: A
    executor: local
    steps:
      - name: step1
        run: echo a >> %s
  B:
    name: B
    executor: local
    steps:
      - name: step1
        run: %s
  C:
    name: C
    executor: local
    steps:
      - name: step1
        run: echo c >> %s
`, filepath.Join(dir, "a.log"), bCmd, filepath.Join(dir, "c.log"))
}

// countLines 统计文件行数（不存在返回 0）
func countLines(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return len(strings.Split(strings.TrimRight(string(data), "\n"), "\n"))
}

// 场景①：重置中间节点 → 允许改配置 → Rerun 只重跑重置集，上游不重跑
func TestRuntimeImpl_ResetFromNode_ModifyAndRerun(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rt := loadInto(t, ctx, "reset-chain-1", resetChainConfig(dir, ""))

	// 首轮全成功
	for _, id := range []string{"A", "B", "C"} {
		if s := nodeStatus(t, rt, "reset-chain-1", id); s != core.StatusSuccess {
			t.Fatalf("node %s should be SUCCESS after first run, got %q", id, s)
		}
	}

	// 重置 B：B/C 回未执行态，A 保持
	order, err := rt.ResetFromNode(ctx, "reset-chain-1", "B")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 2 || order[0] != "B" || order[1] != "C" {
		t.Fatalf("reset order = %v, want [B C]", order)
	}
	if s := nodeStatus(t, rt, "reset-chain-1", "A"); s != core.StatusSuccess {
		t.Fatalf("upstream A should stay SUCCESS, got %q", s)
	}
	for _, id := range []string{"B", "C"} {
		if s := nodeStatus(t, rt, "reset-chain-1", id); s != "" {
			t.Fatalf("node %s should be reset (empty status), got %q", id, s)
		}
	}

	// 重置后允许修改 B 的配置（未重置前会报 cannot modify node）
	newBCmd := "echo b2 >> " + filepath.Join(dir, "b.log")
	if err := rt.UpdateConfig(ctx, "reset-chain-1", resetChainConfig(dir, newBCmd)); err != nil {
		t.Fatalf("UpdateConfig after reset should be allowed, got: %v", err)
	}

	// Rerun：B/C 重跑（各 2 次执行），A 不重跑（仍 1 次）
	if err := rt.Rerun(ctx, "reset-chain-1"); err != nil {
		t.Fatalf("Rerun: %v", err)
	}
	if got := waitWorkflowDone(t, rt, "reset-chain-1"); got != core.StatusSuccess {
		t.Fatalf("workflow should be SUCCESS after rerun, got %s", got)
	}
	if n := countLines(filepath.Join(dir, "a.log")); n != 1 {
		t.Errorf("A executed %d times, want 1（上游不重跑）", n)
	}
	if n := countLines(filepath.Join(dir, "b.log")); n != 2 {
		t.Errorf("B executed %d times, want 2（被重跑）", n)
	}
	if n := countLines(filepath.Join(dir, "c.log")); n != 2 {
		t.Errorf("C executed %d times, want 2（下游连带重跑）", n)
	}
	// 改配置生效：b.log 第二行是 b2
	data, _ := os.ReadFile(filepath.Join(dir, "b.log"))
	if !strings.Contains(string(data), "b2") {
		t.Errorf("B should run with new command, b.log = %q", string(data))
	}
}

// 场景②：重置后不改配置直接 Rerun → 按原配置重跑重置集
func TestRuntimeImpl_ResetFromNode_RerunOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rt := loadInto(t, ctx, "reset-chain-2", resetChainConfig(dir, ""))

	order, err := rt.ResetFromNode(ctx, "reset-chain-2", "C")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 1 || order[0] != "C" {
		t.Fatalf("reset order = %v, want [C]", order)
	}
	if err := rt.Rerun(ctx, "reset-chain-2"); err != nil {
		t.Fatalf("Rerun: %v", err)
	}
	if got := waitWorkflowDone(t, rt, "reset-chain-2"); got != core.StatusSuccess {
		t.Fatalf("workflow should be SUCCESS, got %s", got)
	}
	if n := countLines(filepath.Join(dir, "a.log")); n != 1 {
		t.Errorf("A executed %d times, want 1", n)
	}
	if n := countLines(filepath.Join(dir, "b.log")); n != 1 {
		t.Errorf("B executed %d times, want 1（叶子重置不波及）", n)
	}
	if n := countLines(filepath.Join(dir, "c.log")); n != 2 {
		t.Errorf("C executed %d times, want 2", n)
	}
}

// 场景③：工作流不存在 → 报错
func TestRuntimeImpl_ResetFromNode_WorkflowNotFound(t *testing.T) {
	ctx := context.Background()
	rt := loadInto(t, ctx, "reset-chain-3", resetChainConfig(t.TempDir(), ""))
	if _, err := rt.ResetFromNode(ctx, "no-such-wf", "A"); err == nil {
		t.Fatal("重置不存在的工作流应报错")
	}
}

// 场景④：节点不存在 → 报错
func TestRuntimeImpl_ResetFromNode_NodeNotFound(t *testing.T) {
	ctx := context.Background()
	rt := loadInto(t, ctx, "reset-chain-4", resetChainConfig(t.TempDir(), ""))
	if _, err := rt.ResetFromNode(ctx, "reset-chain-4", "ZZZ"); err == nil {
		t.Fatal("重置不存在的节点应报错")
	}
}

// 场景⑤：菱形图从支路重置 → 只波及该支路与下游汇合点
func TestRuntimeImpl_ResetFromNode_Diamond(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	config := fmt.Sprintf(`
Version: "1.0"
Name: reset-diamond-test
Executors:
  local:
    type: local
Graph: |
  stateDiagram-v2
    [*] --> A
    A --> B
    A --> C
    B --> D
    C --> D
    D --> [*]
Nodes:
  A:
    name: A
    executor: local
    steps:
      - name: step1
        run: echo a >> %[1]s/a.log
  B:
    name: B
    executor: local
    steps:
      - name: step1
        run: echo b >> %[1]s/b.log
  C:
    name: C
    executor: local
    steps:
      - name: step1
        run: echo c >> %[1]s/c.log
  D:
    name: D
    executor: local
    steps:
      - name: step1
        run: echo d >> %[1]s/d.log
`, dir)
	rt := loadInto(t, ctx, "reset-diamond-1", config)

	order, err := rt.ResetFromNode(ctx, "reset-diamond-1", "B")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	got := map[string]bool{}
	for _, id := range order {
		got[id] = true
	}
	if len(order) != 2 || !got["B"] || !got["D"] {
		t.Fatalf("reset set = %v, want {B D}", order)
	}
	if err := rt.Rerun(ctx, "reset-diamond-1"); err != nil {
		t.Fatalf("Rerun: %v", err)
	}
	if got2 := waitWorkflowDone(t, rt, "reset-diamond-1"); got2 != core.StatusSuccess {
		t.Fatalf("workflow should be SUCCESS, got %s", got2)
	}
	if n := countLines(filepath.Join(dir, "c.log")); n != 1 {
		t.Errorf("C executed %d times, want 1（另一支路不重跑）", n)
	}
	for _, id := range []string{"b", "d"} {
		if n := countLines(filepath.Join(dir, id+".log")); n != 2 {
			t.Errorf("%s executed %d times, want 2", id, n)
		}
	}
}

// 场景⑥：运行中重置 → ErrWorkflowRunning（覆盖 IsModifiable 守卫分支）
func TestRuntimeImpl_ResetFromNode_WhileRunning(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// B 节点 sleep 2s 制造运行窗口
	config := fmt.Sprintf(`
Version: "1.0"
Name: reset-running-test
Executors:
  local:
    type: local
Graph: |
  stateDiagram-v2
    [*] --> A
    A --> B
    B --> [*]
Nodes:
  A:
    name: A
    executor: local
    steps:
      - name: step1
        run: echo a >> %s/a.log
  B:
    name: B
    executor: local
    steps:
      - name: step1
        run: sleep 2
`, dir)
	rt := NewRuntime(ctx)
	if _, err := rt.RunAsync(ctx, "reset-running-1", config, nil); err != nil {
		t.Fatalf("RunAsync: %v", err)
	}

	// 轮询等 B 进入 RUNNING（保证整体处于运行态）
	wf, err := rt.Get("reset-running-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	deadline := 0
	for {
		if wf.Status() == core.StatusRunning {
			break
		}
		deadline++
		if deadline > 200 {
			t.Fatalf("workflow never entered RUNNING, status = %s", wf.Status())
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := rt.ResetFromNode(ctx, "reset-running-1", "A"); err == nil {
		t.Fatal("运行中重置应报错（ErrWorkflowRunning）")
	}
	<-wf.Done()
}
