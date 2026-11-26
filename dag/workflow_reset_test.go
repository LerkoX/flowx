package dag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LerkoX/flowx/core"
)

// ResetFromNode（从指定节点开始重跑）单元测试：
// 遍历正确性（链/菱形/叶子/根/条件边/回边排除）、错误路径、
// metadata 清理、整体状态派生、快照只读。

// resetTestNode 构造一个带单步骤的测试节点
func resetTestNode(id string) Node {
	return NewDGANodeWithConfig(id, core.StatusUnknown, "local", "", []core.Step{
		{Name: "step1", Run: "echo " + id},
	}, nil)
}

// markNodeStatus 把节点标记为指定终态（模拟已执行）
func markNodeStatus(n Node, status string) {
	n.SetRuntimeStatus(&core.NodeRuntimeStatus{Status: status})
}

// newResetWorkflow 用给定图构建 WorkflowImpl（可注入 metadata）
func newResetWorkflow(graph Graph) *WorkflowImpl {
	wf := NewWorkflow(context.Background()).(*WorkflowImpl)
	wf.SetGraph(graph)
	if wf.metadata == nil {
		wf.metadata = Metadata{}
	}
	return wf
}

// buildGraphFromEdges 便捷建图：节点列表 + 边列表（"A->B" 无条件，"A->B|expr" 条件）
func buildGraphFromEdges(t *testing.T, nodeIDs []string, edges ...string) Graph {
	t.Helper()
	graph := NewDGAGraph()
	nodes := map[string]Node{}
	for _, id := range nodeIDs {
		n := resetTestNode(id)
		nodes[id] = n
		graph.AddVertex(n)
	}
	for _, spec := range edges {
		src, dst, expr := splitEdgeSpec(spec)
		var edge Edge
		if expr != "" {
			edge = NewConditionalEdge(nodes[src], nodes[dst], expr)
		} else {
			edge = NewDGAEdge(nodes[src], nodes[dst])
		}
		if err := graph.AddEdge(edge); err != nil {
			t.Fatalf("AddEdge %s: %v", spec, err)
		}
	}
	return graph
}

// splitEdgeSpec 解析 "A->B" 或 "A->B|expr"
func splitEdgeSpec(spec string) (string, string, string) {
	expr := ""
	if i := strings.Index(spec, "|"); i >= 0 {
		expr = spec[i+1:]
		spec = spec[:i]
	}
	parts := strings.SplitN(spec, "->", 2)
	if len(parts) != 2 {
		return "", "", ""
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), expr
}

func nodeIDsOf(t *testing.T, g Graph, ids ...string) []Node {
	t.Helper()
	out := make([]Node, 0, len(ids))
	for _, id := range ids {
		n, ok := g.GetNode(id)
		if !ok {
			t.Fatalf("node %s not in graph", id)
		}
		out = append(out, n)
	}
	return out
}

func statusOf(g Graph, id string) string {
	n, _ := g.GetNode(id)
	if rs := n.GetRuntimeStatus(); rs != nil {
		return rs.Status
	}
	return ""
}

// 场景①：线性链 A→B→C，从 B 重置 → B/C 未执行态，A 保持 SUCCESS
func TestWorkflowImpl_ResetFromNode_LinearChain(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C")
	for _, id := range []string{"A", "B", "C"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("B")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 2 || order[0] != "B" || order[1] != "C" {
		t.Fatalf("reset order = %v, want [B C]", order)
	}
	if s := statusOf(g, "A"); s != core.StatusSuccess {
		t.Errorf("upstream A status = %q, want SUCCESS（保持复用）", s)
	}
	for _, id := range []string{"B", "C"} {
		if s := statusOf(g, id); s != "" {
			t.Errorf("node %s status = %q, want 空（未执行态）", id, s)
		}
	}
	if wf.Status() != core.StatusStopped {
		t.Errorf("workflow status = %q, want STOPPED（有未终结节点）", wf.Status())
	}
}

// 场景②：菱形 A→B, A→C, B→D, C→D，从 B 重置 → {B,D}，C 保持 SUCCESS
func TestWorkflowImpl_ResetFromNode_Diamond(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C", "D"}, "A->B", "A->C", "B->D", "C->D")
	for _, id := range []string{"A", "B", "C", "D"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("B")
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
	if s := statusOf(g, "C"); s != core.StatusSuccess {
		t.Errorf("支路 C status = %q, want SUCCESS（不受影响）", s)
	}
	if s := statusOf(g, "D"); s != "" {
		t.Errorf("下游汇合点 D status = %q, want 空", s)
	}
}

// 场景③：从叶子重置 → 仅自身
func TestWorkflowImpl_ResetFromNode_Leaf(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C")
	for _, id := range []string{"A", "B", "C"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("C")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 1 || order[0] != "C" {
		t.Fatalf("reset order = %v, want [C]", order)
	}
	if s := statusOf(g, "A"); s != core.StatusSuccess {
		t.Errorf("A status = %q, want SUCCESS", s)
	}
	if s := statusOf(g, "B"); s != core.StatusSuccess {
		t.Errorf("B status = %q, want SUCCESS", s)
	}
}

// 场景④：从根重置 → 全部节点
func TestWorkflowImpl_ResetFromNode_Root(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C")
	for _, id := range []string{"A", "B", "C"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("A")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 3 {
		t.Fatalf("reset order = %v, want 3 nodes", order)
	}
	for _, id := range []string{"A", "B", "C"} {
		if s := statusOf(g, id); s != "" {
			t.Errorf("node %s status = %q, want 空", id, s)
		}
	}
}

// 场景⑤：节点不存在 → 报错
func TestWorkflowImpl_ResetFromNode_NotFound(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A"})
	wf := newResetWorkflow(g)
	if _, err := wf.ResetFromNode("ZZZ"); err == nil {
		t.Fatal("重置不存在的节点应报错")
	}
}

// 场景⑥：运行中拒绝重置
func TestWorkflowImpl_ResetFromNode_Running(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B"}, "A->B")
	wf := newResetWorkflow(g)
	wf.status = core.StatusRunning
	if _, err := wf.ResetFromNode("A"); !errors.Is(err, core.ErrWorkflowRunning) {
		t.Fatalf("运行中重置应返回 ErrWorkflowRunning，got %v", err)
	}
}

// 场景⑦：无图（未构建）→ 报错
func TestWorkflowImpl_ResetFromNode_NoGraph(t *testing.T) {
	wf := NewWorkflow(context.Background()).(*WorkflowImpl)
	if _, err := wf.ResetFromNode("A"); err == nil {
		t.Fatal("无图工作流重置应报错")
	}
}

// 场景⑧：metadata 历史提取同步清理（上游保留）
func TestWorkflowImpl_ResetFromNode_ClearsMetadata(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C")
	for _, id := range []string{"A", "B", "C"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)
	wf.metadata["A.out"] = core.FieldItem{Value: "va"}
	wf.metadata["B.out"] = core.FieldItem{Value: "vb"}
	wf.metadata["C.out"] = core.FieldItem{Value: "vc"}
	wf.metadata["other"] = core.FieldItem{Value: "keep"}

	if _, err := wf.ResetFromNode("B"); err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if _, ok := wf.metadata["A.out"]; !ok {
		t.Error("上游 A.out 应保留")
	}
	if _, ok := wf.metadata["other"]; !ok {
		t.Error("无关节 metadata 应保留")
	}
	for _, k := range []string{"B.out", "C.out"} {
		if _, ok := wf.metadata[k]; ok {
			t.Errorf("被重置节点的 metadata %s 应清除", k)
		}
	}
}

// 场景⑨：条件边（非回边）同样跟随遍历
func TestWorkflowImpl_ResetFromNode_ConditionalEdgeFollowed(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C|{{ A.x }}")
	for _, id := range []string{"A", "B", "C"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("B")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 2 {
		t.Fatalf("条件边下游应被跟随，reset = %v", order)
	}
}

// 场景⑩：循环回边不计入下游——从循环尾重置不波及循环体
func TestWorkflowImpl_ResetFromNode_BackEdgeExcluded(t *testing.T) {
	// 循环图：A->B->C 正向，C->A 条件回边（引擎接受为 backEdge）
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C", "C->A|{{ C.x }}")
	for _, id := range []string{"A", "B", "C"} {
		n, _ := g.GetNode(id)
		markNodeStatus(n, core.StatusSuccess)
	}
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("C")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 1 || order[0] != "C" {
		t.Fatalf("回边方向不应遍历，reset = %v, want [C]", order)
	}
	for _, id := range []string{"A", "B"} {
		if s := statusOf(g, id); s != core.StatusSuccess {
			t.Errorf("循环体 %s status = %q, want SUCCESS（不被误重置）", id, s)
		}
	}
}

// 场景⑪：FAILED 节点也可被重置（重置不限于 SUCCESS 节点）
func TestWorkflowImpl_ResetFromNode_FailedNode(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "C"}, "A->B", "B->C")
	na, _ := g.GetNode("A")
	markNodeStatus(na, core.StatusSuccess)
	nb, _ := g.GetNode("B")
	markNodeStatus(nb, core.StatusFailed)
	// C 未运行（无状态）
	wf := newResetWorkflow(g)

	order, err := wf.ResetFromNode("B")
	if err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if len(order) != 2 {
		t.Fatalf("reset = %v, want [B C]", order)
	}
	if s := statusOf(g, "B"); s != "" {
		t.Errorf("FAILED 节点 B 重置后 status = %q, want 空", s)
	}
}

// 场景⑫：整体状态派生——存在其它 FAILED 节点时重置后整体为 FAILED
func TestWorkflowImpl_ResetFromNode_StatusDerivedFailed(t *testing.T) {
	g := buildGraphFromEdges(t, []string{"A", "B", "X"}, "A->B")
	na, _ := g.GetNode("A")
	markNodeStatus(na, core.StatusSuccess)
	nb, _ := g.GetNode("B")
	markNodeStatus(nb, core.StatusSuccess)
	nx, _ := g.GetNode("X")
	markNodeStatus(nx, core.StatusFailed)
	wf := newResetWorkflow(g)
	wf.status = core.StatusFailed // 模拟执行收尾态

	if _, err := wf.ResetFromNode("B"); err != nil {
		t.Fatalf("ResetFromNode: %v", err)
	}
	if wf.Status() != core.StatusFailed {
		t.Errorf("有 FAILED 节点时整体 status = %q, want FAILED", wf.Status())
	}
}

// 场景⑬：快照（只读视图）拒绝重置
func TestWorkflowSnapshot_ResetFromNode_ReadOnly(t *testing.T) {
	wf := NewWorkflow(context.Background()).(*WorkflowImpl)
	snap := newWorkflowSnapshot(wf)
	if _, err := snap.ResetFromNode("A"); !errors.Is(err, errReadOnly) {
		t.Fatalf("快照重置应返回 errReadOnly，got %v", err)
	}
}
