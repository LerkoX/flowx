package dag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LerkoX/flowx/core"
)

// 本文件覆盖「空 steps 节点」的行为：
//   - 空 steps（节点未物化/未提供 steps）→ 显式失败，错误信息含节点 id；
//   - 正常 steps 节点不受影响 → 成功；
//   - 已被跳过的节点（SUCCESS 续跑）与占位节点（无 executor）不受影响。
//
// 背景：executeNode 此前遇到空 steps 只往控制台打一行 "no steps to execute"
// 就 return nil（success），导致「什么都没做」的节点看起来成功——不进执行
// 日志、outputs 为 null、排查成本极高（nodeRef 未被展开器展开 → steps 为空
// → 全流水线空转假成功）。

// TestEmptyStepsNodeFails 空 steps 节点必须失败，且错误信息可定位到节点。
func TestEmptyStepsNodeFails(t *testing.T) {
	ctx := context.Background()

	graph := NewDGAGraph()
	hollow := NewDGANodeWithConfig("hollow", core.StatusUnknown, "local", "", nil, nil)
	graph.AddVertex(hollow)

	workflow := NewWorkflow(ctx).(*WorkflowImpl)
	workflow.SetGraph(graph)
	workflow.SetExecutorProvider(newLocalProvider())

	pusher := &recordingPusher{}
	workflow.SetPusher(pusher)

	err := workflow.Run(ctx)
	if err == nil {
		t.Fatal("空 steps 节点必须让流水线失败，实际返回 nil（空转假成功）")
	}
	// 错误信息：可读原因 + 节点 id
	if !strings.Contains(err.Error(), `"hollow"`) {
		t.Errorf("错误信息应包含节点 id，got: %v", err)
	}
	if !strings.Contains(err.Error(), "no steps to execute") {
		t.Errorf("错误信息应说明原因（no steps to execute），got: %v", err)
	}
	// 分类错误：调用方可用 errors.Is 判别
	if !errors.Is(err, core.ErrNodeNoSteps) {
		t.Errorf("错误应可 errors.Is(core.ErrNodeNoSteps) 判别，got: %v", err)
	}

	// 节点终态必须是 FAILED（而不是 UNKNOWN 空壳），并带可读原因
	rs := hollow.GetRuntimeStatus()
	if rs == nil {
		t.Fatal("空 steps 节点应落运行时状态，实际为 nil")
	}
	if rs.Status != core.StatusFailed {
		t.Errorf("节点状态应为 %s，got: %q", core.StatusFailed, rs.Status)
	}
	if rs.EndTime == "" {
		t.Error("节点失败后应写入 EndTime")
	}
	reason, _ := rs.Custom["error"].(string)
	if !strings.Contains(reason, "no steps to execute") || !strings.Contains(reason, "hollow") {
		t.Errorf("节点 custom.error 应包含节点 id 与原因，got: %q", reason)
	}

	// 流水线状态 FAILED
	if workflow.Status() != core.StatusFailed {
		t.Errorf("流水线状态应为 %s，got: %s", core.StatusFailed, workflow.Status())
	}

	// 错误必须进执行日志流（原来只有一行控制台输出）
	var found bool
	for _, e := range pusher.errorEntries() {
		if e.Node == "hollow" && strings.Contains(e.Message, "no steps to execute") {
			found = true
		}
	}
	if !found {
		t.Errorf("错误应推送到日志流，实际 entries=%+v", pusher.errorEntries())
	}
}

// TestEmptyStepsNodeFailsAmongSiblings 并行同层中空 steps 节点失败时，
// 错误必须指向那个空节点（而不是恰好先跑的兄弟节点）。
func TestEmptyStepsNodeFailsAmongSiblings(t *testing.T) {
	ctx := context.Background()

	graph := NewDGAGraph()
	ok := NewDGANodeWithConfig("ok", core.StatusUnknown, "local", "",
		[]core.Step{{Name: "step1", Run: "echo ok"}}, nil)
	hollow := NewDGANodeWithConfig("hollow", core.StatusUnknown, "local", "", nil, nil)
	graph.AddVertex(ok)
	graph.AddVertex(hollow)

	workflow := NewWorkflow(ctx).(*WorkflowImpl)
	workflow.SetGraph(graph)
	workflow.SetExecutorProvider(newLocalProvider())

	err := workflow.Run(ctx)
	if err == nil {
		t.Fatal("同层含空 steps 节点时流水线必须失败")
	}
	if !strings.Contains(err.Error(), `"hollow"`) {
		t.Errorf("错误应指向空 steps 节点 hollow，got: %v", err)
	}
}

// TestNormalStepsNodeStillSucceeds 正常节点（有 steps）不受影响。
func TestNormalStepsNodeStillSucceeds(t *testing.T) {
	ctx := context.Background()

	graph := NewDGAGraph()
	normal := NewDGANodeWithConfig("normal", core.StatusUnknown, "local", "",
		[]core.Step{{Name: "step1", Run: "echo hello"}}, nil)
	graph.AddVertex(normal)

	workflow := NewWorkflow(ctx).(*WorkflowImpl)
	workflow.SetGraph(graph)
	workflow.SetExecutorProvider(newLocalProvider())

	if err := workflow.Run(ctx); err != nil {
		t.Fatalf("正常节点不应失败，got: %v", err)
	}
	rs := normal.GetRuntimeStatus()
	if rs == nil || rs.Status != core.StatusSuccess {
		t.Fatalf("正常节点应为 SUCCESS，got: %+v", rs)
	}
	if len(rs.Steps) != 1 || rs.Steps[0].Status != core.StatusSuccess {
		t.Errorf("步骤状态应为 SUCCESS，got: %+v", rs.Steps)
	}
	if workflow.Status() != core.StatusSuccess {
		t.Errorf("流水线状态应为 SUCCESS，got: %s", workflow.Status())
	}
}

// TestSkippedNodeWithEmptyStepsNotFailed 已成功（续跑跳过）的节点即使没有
// steps 也不能判失败——跳过走的是 shouldSkipNode 分支，与 executeNode 无关。
func TestSkippedNodeWithEmptyStepsNotFailed(t *testing.T) {
	ctx := context.Background()

	graph := NewDGAGraph()
	done := NewDGANodeWithConfig("done", core.StatusSuccess, "local", "", nil, nil)
	done.SetRuntimeStatus(&core.NodeRuntimeStatus{
		Status: core.StatusSuccess,
		Steps:  []core.StepRuntimeStatus{},
	})
	graph.AddVertex(done)

	workflow := NewWorkflow(ctx).(*WorkflowImpl)
	workflow.SetGraph(graph)
	workflow.SetExecutorProvider(newLocalProvider())

	if err := workflow.Run(ctx); err != nil {
		t.Fatalf("已成功的空 steps 节点应被跳过而非失败，got: %v", err)
	}
	if rs := done.GetRuntimeStatus(); rs == nil || rs.Status != core.StatusSuccess {
		t.Errorf("被跳过节点应保持 SUCCESS，got: %+v", rs)
	}
	if workflow.Status() != core.StatusSuccess {
		t.Errorf("流水线状态应为 SUCCESS，got: %s", workflow.Status())
	}
}

// TestPlaceholderNodeWithoutExecutorStillSkips 占位节点（图上存在但未配置
// executor）保持「跳过 = 成功」语义，但要留一条 warn 日志（不再完全静默）。
func TestPlaceholderNodeWithoutExecutorStillSkips(t *testing.T) {
	ctx := context.Background()

	graph := NewDGAGraph()
	placeholder := NewDGANodeWithConfig("placeholder", core.StatusUnknown, "", "", nil, nil)
	graph.AddVertex(placeholder)

	workflow := NewWorkflow(ctx).(*WorkflowImpl)
	workflow.SetGraph(graph)
	workflow.SetExecutorProvider(newLocalProvider())

	pusher := &recordingPusher{}
	workflow.SetPusher(pusher)

	if err := workflow.Run(ctx); err != nil {
		t.Fatalf("无 executor 的占位节点应跳过而非失败，got: %v", err)
	}
	if workflow.Status() != core.StatusSuccess {
		t.Errorf("流水线状态应为 SUCCESS，got: %s", workflow.Status())
	}

	var warned bool
	for _, e := range pusher.allEntries() {
		if e.Node == "placeholder" && e.Level == "warn" &&
			strings.Contains(e.Message, "no executor configured") {
			warned = true
		}
	}
	if !warned {
		t.Error("占位节点被跳过时应推送 warn 日志，实际没有")
	}
}
